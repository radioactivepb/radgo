package uuid

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// setClock makes NewV7 read f and forgets the last version 7 time, until
// the test ends.
func setClock(t *testing.T, f func() time.Time) {
	t.Helper()
	old := now
	now = f
	resetV7()
	t.Cleanup(func() { now = old; resetV7() })
}

func resetV7() {
	v7.mu.Lock()
	v7.last = 0
	v7.mu.Unlock()
}

func variantOK(u UUID) bool { return u[8]&0xc0 == 0x80 }

// TestNewV5Vectors checks NewV5 against RFC 9562 Appendix A.4 and against
// Python 3.13's uuid.uuid5 (CPython is the reference implementation;
// the values were produced with python3 -c 'import uuid; print(uuid.uuid5(...))').
func TestNewV5Vectors(t *testing.T) {
	for _, tc := range []struct {
		ns   UUID
		name string
		want string
	}{
		{NamespaceDNS(), "www.example.com", "2ed6657d-e927-568b-95e1-2665a8aea6a2"}, // RFC 9562 A.4
		{NamespaceURL(), "https://example.com/notes/1", "45bf87c2-fc40-52fe-9190-8d7522f6b2a3"},
		{NamespaceOID(), "1.3.6.1", "1447fa61-5277-5fef-a9b3-fbc6e44f4af3"},
		{NamespaceX500(), "cn=John Doe", "6b28d549-d26e-5bfc-ae5e-9a39af63dc3f"},
		{NamespaceDNS(), "", "4ebd0208-8328-5d69-8c44-ec50939c0967"},
		{NamespaceDNS(), "bücher.example", "849d4d8f-6c8e-59fa-9721-89ccba396bf9"},
	} {
		got := NewV5(tc.ns, []byte(tc.name))
		if got.String() != tc.want {
			t.Errorf("NewV5(%v, %q) = %v, want %s", tc.ns, tc.name, got, tc.want)
		}
		if got.Version() != 5 || !variantOK(got) {
			t.Errorf("NewV5(%q): version %d, byte 8 %#x", tc.name, got.Version(), got[8])
		}
		if _, ok := got.Time(); ok {
			t.Errorf("NewV5(%q).Time() ok", tc.name)
		}
	}
}

func TestNewV4(t *testing.T) {
	seen := map[UUID]bool{}
	for range 1000 {
		u := NewV4()
		if u.Version() != 4 || !variantOK(u) {
			t.Fatalf("%v: version %d, byte 8 %#x", u, u.Version(), u[8])
		}
		if seen[u] {
			t.Fatalf("duplicate %v", u)
		}
		seen[u] = true
	}
}

// TestNewV7RFCExample builds the RFC 9562 Appendix A.6 example's time
// field: 2022-02-22 19:22:22 UTC gives 017f22e2-79b0-7xxx.
func TestNewV7RFCExample(t *testing.T) {
	at := time.Date(2022, 2, 22, 19, 22, 22, 0, time.UTC)
	setClock(t, func() time.Time { return at })
	u := NewV7()
	if got, want := u.String()[:15], "017f22e2-79b0-7"; got != want {
		t.Fatalf("NewV7 = %v, want prefix %s", u, want)
	}
	if !variantOK(u) {
		t.Errorf("byte 8 %#x", u[8])
	}
	if tm, ok := u.Time(); !ok || !tm.Equal(at) || tm.Location() != time.UTC {
		t.Errorf("Time() = %v, %v, want %v", tm, ok, at)
	}
	ex := MustParse("017F22E2-79B0-7CC3-98C4-DC0C0C07398F") // the RFC's example
	if tm, ok := ex.Time(); !ok || !tm.Equal(at) {
		t.Errorf("RFC example Time() = %v, %v", tm, ok)
	}
	if ex.Version() != 7 {
		t.Errorf("RFC example version %d", ex.Version())
	}
}

func TestNewV7SubMillisecond(t *testing.T) {
	at := time.Date(2026, 12, 18, 0, 0, 0, 500_000, time.UTC) // half a millisecond
	setClock(t, func() time.Time { return at })
	u := NewV7()
	if frac := int(u[6]&0x0f)<<8 | int(u[7]); frac != 2048 {
		t.Errorf("sub-millisecond field %d, want 2048", frac)
	}
}

func TestNewV7Monotonic(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := at
	setClock(t, func() time.Time { mu.Lock(); defer mu.Unlock(); return clock })

	// A clock that does not move: 10000 UUIDs is more than the 4096
	// steps in a millisecond, so the time field runs ahead.
	prev := NewV7()
	for range 10000 {
		u := NewV7()
		if prev.Compare(u) >= 0 {
			t.Fatalf("not increasing: %v then %v", prev, u)
		}
		if u.Version() != 7 || !variantOK(u) {
			t.Fatalf("%v: bad version or variant", u)
		}
		prev = u
	}
	if tm, _ := prev.Time(); tm.Sub(at) != 2*time.Millisecond { // 10000 steps of 1/4096 ms after the first
		t.Errorf("after 10001 calls Time() = %v, want %v", tm, at.Add(2*time.Millisecond))
	}

	// The clock set back an hour: still increasing.
	mu.Lock()
	clock = at.Add(-time.Hour)
	mu.Unlock()
	u := NewV7()
	if prev.Compare(u) >= 0 {
		t.Fatalf("clock set back: %v then %v", prev, u)
	}
	// The clock moving forward again is used as is.
	mu.Lock()
	clock = at.Add(time.Hour)
	mu.Unlock()
	if tm, _ := NewV7().Time(); !tm.Equal(at.Add(time.Hour)) {
		t.Errorf("Time() = %v, want %v", tm, at.Add(time.Hour))
	}
}

func TestNewV7Concurrent(t *testing.T) {
	const workers, each = 8, 2000
	out := make([][]UUID, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range each {
				out[w] = append(out[w], NewV7())
			}
		}()
	}
	wg.Wait()
	seen := map[UUID]bool{}
	for _, us := range out {
		for i, u := range us {
			if seen[u] {
				t.Fatalf("duplicate %v", u)
			}
			seen[u] = true
			if i > 0 && us[i-1].Compare(u) >= 0 {
				t.Fatalf("not increasing within a goroutine: %v then %v", us[i-1], u)
			}
		}
	}
}

func TestNewV7RealClock(t *testing.T) {
	before := time.Now().Truncate(time.Millisecond)
	u := NewV7()
	after := time.Now()
	tm, ok := u.Time()
	if !ok || tm.Before(before) || tm.After(after.Add(time.Second)) {
		t.Errorf("Time() = %v, %v; called between %v and %v", tm, ok, before, after)
	}
}

func TestNewV7Before1970(t *testing.T) {
	setClock(t, func() time.Time { return time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC) })
	u := NewV7()
	if tm, ok := u.Time(); !ok || tm.UnixMilli() != 0 {
		t.Errorf("Time() = %v, %v, want 1970-01-01", tm, ok)
	}
}

func TestParseForms(t *testing.T) {
	want := MustParse("919108f7-52d1-4320-9bac-f847db4148a8") // RFC 9562 A.3
	for _, s := range []string{
		"919108f7-52d1-4320-9bac-f847db4148a8",
		"919108F7-52D1-4320-9BAC-F847DB4148A8",
		"urn:uuid:919108f7-52d1-4320-9bac-f847db4148a8",
		"URN:UUID:919108f7-52d1-4320-9bac-f847db4148a8",
		"{919108f7-52d1-4320-9bac-f847db4148a8}",
		"919108f752d143209bacf847db4148a8",
	} {
		u, err := Parse(s)
		if err != nil || u != want {
			t.Errorf("Parse(%q) = %v, %v", s, u, err)
		}
	}
	if want.Version() != 4 || !variantOK(want) {
		t.Errorf("RFC v4 example: version %d", want.Version())
	}
	if got := want.String(); got != "919108f7-52d1-4320-9bac-f847db4148a8" {
		t.Errorf("String() = %q", got)
	}
	if got := want.URN(); got != "urn:uuid:919108f7-52d1-4320-9bac-f847db4148a8" {
		t.Errorf("URN() = %q", got)
	}
}

func TestParseInvalid(t *testing.T) {
	for _, s := range []string{
		"",
		"919108f7-52d1-4320-9bac-f847db4148a",    // short
		"919108f7-52d1-4320-9bac-f847db4148a8a",  // long
		"919108f7-52d1-4320-9bac-f847db4148ag",   // not hex
		"919108f7052d1-4320-9bac-f847db4148a8",   // hyphen missing
		"919108f-752d1-4320-9bac-f847db4148a8",   // hyphen moved
		"+19108f7-52d1-4320-9bac-f847db4148a8",   // sign
		" 919108f7-52d1-4320-9bac-f847db4148a8",  // space
		"(919108f7-52d1-4320-9bac-f847db4148a8)", // wrong brackets
		"{919108f7-52d1-4320-9bac-f847db4148a8",
		"urn:uuie:919108f7-52d1-4320-9bac-f847db4148a8",
		"urn:uuid:{919108f7-52d1-4320-9bac-f847db41}",
		"urn:uuid:919108f752d143209bacf847db4148a8",
		"{919108f752d143209bacf847db4148a8}",
		"919108f752d143209bacf847db4148a-",
		"919108f7-52d1-4320-9bac-f847db4148a8\x00",
		strings.Repeat("a", 1<<20),
	} {
		u, err := Parse(s)
		if err == nil || !errors.Is(err, ErrInvalid) || u != Nil() {
			t.Errorf("Parse(%.50q) = %v, %v; want ErrInvalid", s, u, err)
			continue
		}
		if !strings.HasPrefix(err.Error(), "uuid: ") || len(err.Error()) > 200 {
			t.Errorf("Parse(%.50q) error %.300q", s, err)
		}
	}
}

func TestMustParsePanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("no panic")
		} else if err, ok := r.(error); !ok || !errors.Is(err, ErrInvalid) {
			t.Errorf("panic value %v", r)
		}
	}()
	MustParse("nope")
}

// Nil and Max are functions, as in the standard library's uuid package,
// so that no program can change them for another. This does not compile
// while they are variables.
var _, _ func() UUID = Nil, Max

func TestNilMaxVersion(t *testing.T) {
	if Nil().String() != "00000000-0000-0000-0000-000000000000" || Nil().Version() != 0 {
		t.Errorf("Nil = %v, version %d", Nil(), Nil().Version())
	}
	if Max().String() != "ffffffff-ffff-ffff-ffff-ffffffffffff" || Max().Version() != 15 {
		t.Errorf("Max = %v, version %d", Max(), Max().Version())
	}
	if _, ok := Nil().Time(); ok {
		t.Error("Nil.Time ok")
	}
	if _, ok := Max().Time(); ok {
		t.Error("Max.Time ok")
	}
	// Version 7 bits without the RFC variant: no time.
	u := MustParse("017f22e2-79b0-7cc3-c8c4-dc0c0c07398f")
	if _, ok := u.Time(); ok {
		t.Error("Time ok for a non-RFC variant")
	}
	if Nil().Compare(Max()) != -1 || Max().Compare(Nil()) != 1 || Max().Compare(Max()) != 0 {
		t.Error("Compare")
	}
	for _, ns := range []UUID{NamespaceDNS(), NamespaceURL(), NamespaceOID(), NamespaceX500()} {
		if ns.Version() != 1 || !variantOK(ns) {
			t.Errorf("namespace %v", ns)
		}
	}
}

func TestMarshal(t *testing.T) {
	u := NewV4()
	text, err := u.MarshalText()
	if err != nil || string(text) != u.String() {
		t.Fatalf("MarshalText = %q, %v", text, err)
	}
	app, _ := u.AppendText([]byte("id="))
	if string(app) != "id="+u.String() {
		t.Errorf("AppendText = %q", app)
	}
	var back UUID
	if err := back.UnmarshalText(text); err != nil || back != u {
		t.Errorf("UnmarshalText = %v, %v", back, err)
	}
	bin, err := u.MarshalBinary()
	if err != nil || len(bin) != 16 || UUID(bin) != u {
		t.Fatalf("MarshalBinary = %x, %v", bin, err)
	}
	if app, _ := u.AppendBinary([]byte{1}); len(app) != 17 || UUID(app[1:]) != u {
		t.Errorf("AppendBinary = %x", app)
	}
	back = Nil()
	if err := back.UnmarshalBinary(bin); err != nil || back != u {
		t.Errorf("UnmarshalBinary = %v, %v", back, err)
	}
	// Errors leave the value alone.
	if err := back.UnmarshalBinary(bin[:15]); !errors.Is(err, ErrInvalid) || back != u {
		t.Errorf("UnmarshalBinary(15 bytes) = %v, value %v", err, back)
	}
	if err := back.UnmarshalText([]byte("x")); !errors.Is(err, ErrInvalid) || back != u {
		t.Errorf("UnmarshalText(x) = %v, value %v", err, back)
	}
}

func TestJSON(t *testing.T) {
	type note struct {
		ID   UUID
		Tags map[UUID]string
	}
	n := note{ID: NewV7(), Tags: map[UUID]string{NamespaceDNS(): "dns"}}
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"ID":"` + n.ID.String() + `","Tags":{"6ba7b810-9dad-11d1-80b4-00c04fd430c8":"dns"}}`
	if string(b) != want {
		t.Errorf("json = %s\nwant   %s", b, want)
	}
	var back note
	if err := json.Unmarshal(b, &back); err != nil || back.ID != n.ID || back.Tags[NamespaceDNS()] != "dns" {
		t.Errorf("round trip = %+v, %v", back, err)
	}
	if err := json.Unmarshal([]byte(`{"ID":"bad"}`), &back); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad id: %v", err)
	}
}

func TestSortV7(t *testing.T) {
	var us []UUID
	for range 100 {
		us = append(us, NewV7())
	}
	if !slices.IsSortedFunc(us, UUID.Compare) {
		t.Error("NewV7 results not sorted")
	}
}

func TestAllocs(t *testing.T) {
	u := NewV4()
	s := u.String()
	if n := testing.AllocsPerRun(100, func() { _, _ = Parse(s) }); n != 0 {
		t.Errorf("Parse allocates %v times", n)
	}
	var buf [64]byte
	if n := testing.AllocsPerRun(100, func() { _, _ = u.AppendText(buf[:0]) }); n != 0 {
		t.Errorf("AppendText allocates %v times", n)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"919108f7-52d1-4320-9bac-f847db4148a8",
		"urn:uuid:919108f7-52d1-4320-9bac-f847db4148a8",
		"{919108f7-52d1-4320-9bac-f847db4148a8}",
		"919108f752d143209bacf847db4148a8",
		"", "{}", "urn:uuid:",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		u, err := Parse(s)
		if err != nil {
			if !errors.Is(err, ErrInvalid) || u != Nil() {
				t.Fatalf("Parse(%q) = %v, %v", s, u, err)
			}
			return
		}
		c := u.String()
		if len(c) != 36 {
			t.Fatalf("String() = %q", c)
		}
		if v, err := Parse(c); err != nil || v != u {
			t.Fatalf("Parse(String()) = %v, %v", v, err)
		}
		if v, err := Parse(u.URN()); err != nil || v != u {
			t.Fatalf("Parse(URN()) = %v, %v", v, err)
		}
		// The input names the same hex digits as the canonical form.
		hex := strings.ToLower(s)
		hex = strings.TrimPrefix(hex, "urn:uuid:")
		hex = strings.Trim(hex, "{}")
		if strings.ReplaceAll(hex, "-", "") != strings.ReplaceAll(c, "-", "") {
			t.Fatalf("Parse(%q) = %s", s, c)
		}
	})
}

func TestNamespaces(t *testing.T) {
	for _, c := range []struct {
		ns   func() UUID
		want string
	}{
		{NamespaceDNS, "6ba7b810-9dad-11d1-80b4-00c04fd430c8"},
		{NamespaceURL, "6ba7b811-9dad-11d1-80b4-00c04fd430c8"},
		{NamespaceOID, "6ba7b812-9dad-11d1-80b4-00c04fd430c8"},
		{NamespaceX500, "6ba7b814-9dad-11d1-80b4-00c04fd430c8"},
	} {
		if got := c.ns().String(); got != c.want {
			t.Errorf("namespace = %s, want %s", got, c.want)
		}
	}
}
