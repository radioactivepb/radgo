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
