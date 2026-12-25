package keys

import "testing"

func TestUSText(t *testing.T) {
	for _, c := range []struct {
		key   Code
		shift bool
		want  string
	}{{30, false, "a"}, {30, true, "A"}, {2, true, "!"}, {57, false, " "}, {1, false, ""}} {
		if got := USText(c.key, Mods{Shift: c.shift}); got != c.want {
			t.Errorf("USText(%d, %v) = %q, want %q", c.key, c.shift, got, c.want)
		}
	}
}
