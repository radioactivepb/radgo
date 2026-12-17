package yaml

import (
	"strings"
	"testing"
)

// TestIssue446InvalidUTF8 checks that Marshal refuses a string, key or
// node text that is not valid UTF-8, which Unmarshal would refuse (or
// which was written as U+FFFD when double-quoted), and still writes valid
// text, U+FFFD included, as before.
func TestIssue446InvalidUTF8(t *testing.T) {
	for i, v := range []any{
		map[string]string{"k": "a\xffb"},    // plain
		map[string]string{"k": "a\xff\nb"},  // double-quoted
		map[string]string{"k": "a\xff\x01"}, // double-quoted
		map[string]int{"\xff": 1},
		[]string{"- \xff"},
		&Node{Kind: ScalarNode, Value: "\xfe"},
		&Node{Kind: ScalarNode, Value: "x", Anchor: "a\xff"},
	} {
		b, err := Marshal(v)
		if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
			t.Errorf("%d: Marshal wrote %q, err %v", i, b, err)
		}
	}
	in := map[string]string{"k\uFFFD": "a\uFFFDb é", "q": "\uFFFD\n\x01"}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	if err := Unmarshal(b, &out); err != nil || len(out) != 2 || out["k\uFFFD"] != in["k\uFFFD"] || out["q"] != in["q"] {
		t.Fatalf("round trip of %q: %q, %v", b, out, err)
	}
}
