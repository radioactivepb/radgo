package plist

import (
	"encoding/binary"
	"testing"
	"time"
)

// NSDate.distantFuture is in the year 4001, more than a time.Duration from
// the 2001 epoch.
func TestBinaryFarDates(t *testing.T) {
	for _, want := range []time.Time{
		time.Date(4001, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(1, 12, 30, 0, 0, 0, 0, time.UTC), // distantPast
		time.Date(2026, 12, 8, 1, 2, 3, 500000000, time.UTC),
	} {
		b, err := Marshal(want, Binary)
		if err != nil {
			t.Fatal(err)
		}
		var got time.Time
		if _, err := Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if !got.Equal(want) {
			t.Errorf("date %v came back as %v", want, got)
		}
	}
}

// An array may name one large data object any number of times; each
// reference would be another copy.
func TestBinaryRepeatedBlob(t *testing.T) {
	const blob, refs = 100 << 10, 20000 // 2 GB if every reference were copied
	b := []byte("bplist00")
	off1 := len(b)
	b = append(b, 0x4F, 0x12)
	b = binary.BigEndian.AppendUint32(b, blob)
	b = append(b, make([]byte, blob)...)
	off0 := len(b)
	b = append(b, 0xAF, 0x12)
	b = binary.BigEndian.AppendUint32(b, refs)
	for i := 0; i < refs; i++ {
		b = append(b, 1)
	}
	table := len(b)
	b = binary.BigEndian.AppendUint32(b, uint32(off0))
	b = binary.BigEndian.AppendUint32(b, uint32(off1))
	b = append(b, 0, 0, 0, 0, 0, 0, 4, 1) // offset size 4, ref size 1
	b = binary.BigEndian.AppendUint64(b, 2)
	b = binary.BigEndian.AppendUint64(b, 0)
	b = binary.BigEndian.AppendUint64(b, uint64(table))
	var v any
	if _, err := Unmarshal(b, &v); err == nil {
		t.Fatalf("a %d byte file expanded to %d references of a %d byte blob", len(b), refs, blob)
	}
	// A few references are fine.
	small := append([]byte{}, b[:off0]...)
	small = append(small, 0xA3, 1, 1, 1)
	table = len(small)
	small = binary.BigEndian.AppendUint32(small, uint32(off0))
	small = binary.BigEndian.AppendUint32(small, uint32(off1))
	small = append(small, 0, 0, 0, 0, 0, 0, 4, 1)
	small = binary.BigEndian.AppendUint64(small, 2)
	small = binary.BigEndian.AppendUint64(small, 0)
	small = binary.BigEndian.AppendUint64(small, uint64(table))
	if _, err := Unmarshal(small, &v); err != nil {
		t.Fatalf("three references: %v", err)
	}
	if a, ok := v.([]any); !ok || len(a) != 3 {
		t.Fatalf("three references decoded as %T", v)
	}
}

type selfNode struct {
	Name string
	Next *selfNode
}

// A value that contains itself used to overflow the stack, which is a
// fatal error no recover can catch.
func TestMarshalCycle(t *testing.T) {
	m := map[string]any{}
	m["a"] = m
	m["b"] = m // two ways round: depth alone would cost 2^512 steps
	n := &selfNode{Name: "x"}
	n.Next = n
	s := []any{nil}
	s[0] = s
	for name, v := range map[string]any{"map": m, "pointer": n, "slice": s} {
		for _, f := range []Format{XML, Binary} {
			if _, err := Marshal(v, f); err == nil {
				t.Errorf("%s as %v: no error", name, f)
			}
		}
	}
	// Shared, not cyclic: fine.
	shared := []any{"x"}
	if _, err := Marshal(map[string]any{"a": shared, "b": shared, "c": shared[:1]}, Binary); err != nil {
		t.Errorf("shared values: %v", err)
	}
	// Everything the decoders accept must encode again.
	var deep any = "leaf"
	for i := 0; i < maxDepth-1; i++ {
		deep = []any{deep}
	}
	b, err := Marshal(deep, XML)
	if err != nil {
		t.Fatalf("deepest decodable nesting: %v", err)
	}
	var back any
	if _, err := Unmarshal(b, &back); err != nil {
		t.Fatalf("round trip: %v", err)
	}
}

// Integers are decimal (or 0x hex), as in CoreFoundation: "010" is ten.
func TestXMLIntegerSyntax(t *testing.T) {
	for in, want := range map[string]any{
		"010": int64(10), "-010": int64(-10), "+5": int64(5), "0": int64(0),
		"0x10": int64(16), "-0x10": int64(-16), " 42\n": int64(42),
		"18446744073709551615": uint64(1<<64 - 1), "+18446744073709551615": uint64(1<<64 - 1),
		"- 5": int64(-5), "+ 5": int64(5), "-\n0x10": int64(-16), "-18446744073709551615": nil,
		"0x-5": nil, "--5": nil, "1_000": nil, "0b11": nil, "0o7": nil, "": nil, "0x": nil, "1e3": nil,
	} {
		var v any
		_, err := Unmarshal([]byte("<plist><integer>"+in+"</integer></plist>"), &v)
		if want == nil {
			if err == nil {
				t.Errorf("%q accepted as %v", in, v)
			}
			continue
		}
		if err != nil || v != want {
			t.Errorf("%q = %v, %v; want %v", in, v, err, want)
		}
	}
}

// Binary dates go far beyond four-digit years; the XML writer used to
// write "15169-04-12T19:02:24Z", which its own reader rejects.
func TestXMLDateOutOfRange(t *testing.T) {
	for _, d := range []time.Time{
		time.Date(15169, 4, 12, 19, 2, 24, 0, time.UTC),
		time.Date(-5, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		if b, err := Marshal(d, XML); err == nil {
			var back time.Time
			if _, err := Unmarshal(b, &back); err != nil {
				t.Errorf("%v written as %s, which does not read back: %v", d, b, err)
			}
		}
	}
	for _, d := range []time.Time{
		time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
		time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		b, err := Marshal(d, XML)
		if err != nil {
			t.Errorf("%v: %v", d, err)
			continue
		}
		var back time.Time
		if _, err := Unmarshal(b, &back); err != nil || !back.Equal(d) {
			t.Errorf("%v came back as %v, %v", d, back, err)
		}
	}
}

// The decoder's object and byte budgets are multiples of the input
// size; on 32-bit systems 64*len wrapped around for inputs over 32 MB
// and a valid 40 MB list was refused as having "too many objects".
func TestBinaryLargeInput(t *testing.T) {
	if testing.Short() {
		t.Skip("40 MB")
	}
	blob := make([]byte, 40<<20)
	b, err := Marshal(map[string]any{"k": blob}, Binary)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string][]byte
	if _, err := Unmarshal(b, &back); err != nil || len(back["k"]) != len(blob) {
		t.Fatalf("40 MB data: %d bytes, %v", len(back["k"]), err)
	}
}

// A Marshaler that returns a new pointer to itself each time has no
// repeated address for the cycle check to see (the values are kept
// alive so that the allocator cannot reuse an address).
type fresh struct{ n int }

var freshKeep []*fresh

func (*fresh) MarshalPlist() (any, error) {
	f := &fresh{n: len(freshKeep)}
	freshKeep = append(freshKeep, f)
	return f, nil
}

func TestMarshalFreshMarshaler(t *testing.T) {
	freshKeep = nil
	if _, err := Marshal(&fresh{}, XML); err == nil {
		t.Fatal("no error")
	}
}
