package darwin

import (
	"errors"
	"slices"
	"testing"
)

// A class pair whose methods cannot be added is disposed, never
// registered; one that fills is registered, never disposed (issue #8).
func TestBuildClass(t *testing.T) {
	errFill := errors.New("darwin: cannot add method")
	errAlloc := errors.New("darwin: cannot define class")
	for _, tc := range []struct {
		name    string
		alloc   uintptr
		fill    error
		wantCls uintptr
		wantErr error
		want    []string
	}{
		{"ok", 7, nil, 7, nil, []string{"alloc", "fill 7", "register 7"}},
		{"fill fails", 7, errFill, 0, errFill, []string{"alloc", "fill 7", "dispose 7"}},
		{"alloc fails", 0, nil, 0, errAlloc, []string{"alloc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log []string
			cls, err := buildClass(
				func() (uintptr, error) {
					log = append(log, "alloc")
					if tc.alloc == 0 {
						return 0, errAlloc
					}
					return tc.alloc, nil
				},
				func(c uintptr) error { log = append(log, "fill "+itoa(c)); return tc.fill },
				func(c uintptr) { log = append(log, "register "+itoa(c)) },
				func(c uintptr) { log = append(log, "dispose "+itoa(c)) },
			)
			if cls != tc.wantCls || !errors.Is(err, tc.wantErr) {
				t.Errorf("got (%d, %v), want (%d, %v)", cls, err, tc.wantCls, tc.wantErr)
			}
			if !slices.Equal(log, tc.want) {
				t.Errorf("steps %q, want %q", log, tc.want)
			}
		})
	}
}

func itoa(v uintptr) string { return string(rune('0' + v)) }
