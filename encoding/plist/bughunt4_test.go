package plist

import "testing"

// TestB4XMLStringSilentlyChanged: Marshal(XML) refuses a string or key XML
// 1.0 cannot carry instead of writing U+FFFD (#311).
func TestB4XMLStringSilentlyChanged(t *testing.T) {
	for _, s := range []string{"a\x01b", "tab\x1bescape", "bad\xffutf8", "nul\x00", "￾"} {
		for _, key := range []bool{false, true} {
			var v any = map[string]any{"k": s}
			if key {
				v = map[string]any{s: "v"}
			}
			if b, err := Marshal(v, XML); err == nil {
				t.Errorf("%q (key=%v): Marshal(XML) succeeded: %q", s, key, b)
			}
		}
	}
	for _, s := range []string{"tab\tlf\ncr\r", "� ok", "é \U0001F600"} {
		b, err := Marshal(map[string]any{"k": s}, XML)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		var back map[string]any
		if _, err := Unmarshal(b, &back); err != nil || back["k"] != s {
			t.Errorf("%q: read back %q, %v", s, back["k"], err)
		}
	}
}
