package toml

import (
	"strings"
	"testing"
)

type issue446Text []byte

func (t issue446Text) MarshalText() ([]byte, error) { return t, nil }

// TestIssue446InvalidUTF8 checks that Marshal refuses a string or key
// that is not valid UTF-8 instead of writing U+FFFD in its place (which
// made the keys "\xff" and "\xfe" one duplicate key), and still writes
// valid text, U+FFFD included, as before.
func TestIssue446InvalidUTF8(t *testing.T) {
	for i, v := range []any{
		map[string]int{"\xff": 1, "\xfe": 2},
		map[string]string{"k": "a\xffb"},
		map[string]any{"t": map[string]any{"a\xff": 1}},
		map[string]any{"a": []string{"\xc3"}},
		map[string]any{"m": issue446Text("\xff")},
	} {
		b, err := Marshal(v)
		if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
			t.Errorf("%d: Marshal wrote %q, err %v", i, b, err)
		}
	}
	in := map[string]string{"k\uFFFD": "a\uFFFDb é"}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := Unmarshal(b, &out); err != nil || out["k\uFFFD"] != in["k\uFFFD"] {
		t.Fatalf("round trip of %q: %v, %v", b, out, err)
	}
}
