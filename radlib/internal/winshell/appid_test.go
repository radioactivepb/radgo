package winshell

import (
	"strings"
	"testing"
	"unsafe"
)

func TestValidAppID(t *testing.T) {
	for id, want := range map[string]bool{
		"org.example.Player": true, "a": true, "A-b_c.9": true, strings.Repeat("x", 128): true,
		"": false, ".": false, "..": false, "a b": false, `a\b`: false, "a/b": false, "é": false,
		"a\x00": false, strings.Repeat("x", 129): false,
	} {
		if got := ValidAppID(id); got != want {
			t.Errorf("ValidAppID(%q) = %v", id, got)
		}
	}
}

// The layouts Windows expects, on 32 and 64 bit.
func TestPropertyLayout(t *testing.T) {
	var k PropertyKey
	if unsafe.Sizeof(k) != 20 || unsafe.Offsetof(k.PID) != 16 {
		t.Errorf("PROPERTYKEY: size %d, pid at %d", unsafe.Sizeof(k), unsafe.Offsetof(k.PID))
	}
	var v PropVariant
	want := uintptr(16)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 24
	}
	if unsafe.Sizeof(v) != want || unsafe.Offsetof(v.Str) != 8 {
		t.Errorf("PROPVARIANT: size %d, value at %d", unsafe.Sizeof(v), unsafe.Offsetof(v.Str))
	}
}
