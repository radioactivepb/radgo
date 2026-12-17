package cbor

import (
	"strings"
	"testing"
)

// TestIssue446InvalidUTF8 checks that Marshal refuses a text string or key
// that is not valid UTF-8, which Unmarshal would refuse, and still writes
// valid text, U+FFFD included, as before.
func TestIssue446InvalidUTF8(t *testing.T) {
	for i, v := range []any{
		"a\xffb",
		map[string]string{"k": "a\xffb"},
		map[string]int{"\xff": 1},
		[]any{"ok", "\xc3"},
		struct{ S string }{"\xed\xa0\x80"}, // a surrogate
	} {
		b, err := Marshal(v)
		if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
			t.Errorf("%d: Marshal wrote %x, err %v", i, b, err)
		}
	}
	in := map[string]string{"k\uFFFD": "a\uFFFDb é"}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := Unmarshal(b, &out); err != nil || out["k\uFFFD"] != in["k\uFFFD"] {
		t.Fatalf("round trip: %v, %v", out, err)
	}
	// Byte strings may hold any bytes.
	if _, err := Marshal([]byte("\xff")); err != nil {
		t.Fatal(err)
	}
}
