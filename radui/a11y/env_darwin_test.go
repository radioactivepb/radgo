//go:build darwin

package a11y

import (
	"context"
	"testing"
)

// Open reads RADUI_A11Y without touching AppKit; a stub Native is enough.
func TestOpenRADUIA11YEnvDarwin(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want bool
	}{{"true", true}, {"1", true}, {"0", false}, {"", false}, {"yes", false}} {
		t.Run("env="+tc.env, func(t *testing.T) {
			t.Setenv("RADUI_A11Y", tc.env)
			a, err := Open(context.Background(), &Options{Native: func(uint32) uintptr { return 0 }})
			if err != nil {
				t.Skip("cannot load AppKit:", err)
			}
			if a.force != tc.want {
				t.Errorf("RADUI_A11Y=%q: force = %v, want %v", tc.env, a.force, tc.want)
			}
		})
	}
}
