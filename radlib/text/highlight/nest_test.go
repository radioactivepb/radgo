package highlight

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Deeply nested JSON or plist must be an error, not a fatal stack
// overflow (#260).
func TestDeepNestingRejected(t *testing.T) {
	n := 4_000_000
	if testutil.RaceEnabled {
		n = 100_000
	}
	r := NewRegistry()
	if _, err := r.Add([]byte(`{"scopeName":"x","a":` + strings.Repeat(`[`, n))); err == nil {
		t.Error("deep JSON grammar: no error")
	}
	if _, err := r.Add([]byte(`{"scopeName":"x","patterns":` + strings.Repeat(`[{"patterns":`, n/12))); err == nil {
		t.Error("deep JSON patterns: no error")
	}
	if _, err := r.Add([]byte(`<plist><dict><key>scopeName</key><string>x</string><key>a</key>` + strings.Repeat(`<array>`, n/2))); err == nil {
		t.Error("deep plist grammar: no error")
	}
	if _, err := ParseTheme([]byte(`{"a":` + strings.Repeat(`[`, n))); err == nil {
		t.Error("deep JSON theme: no error")
	}
	// Moderate nesting still works.
	ok := `{"scopeName":"y","a":` + strings.Repeat(`[`, 100) + strings.Repeat(`]`, 100) + `}`
	if _, err := r.Add([]byte(ok)); err != nil {
		t.Errorf("100-deep grammar: %v", err)
	}
}
