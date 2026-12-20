package toml

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Keys under a deep table header must not each re-walk the header path
// (#254): parsing is linear in the input when depth and key count grow
// together.
func TestDeepHeaderKeysLinear(t *testing.T) {
	small := 120
	if testutil.RaceEnabled {
		small = 60
	}
	testutil.CheckGrowth(t, small, 8*small, 1.6, func(depth int) func() {
		var b strings.Builder
		b.WriteString("[" + strings.TrimSuffix(strings.Repeat("a.", depth), ".") + "]\n")
		for i := 0; i < 40*depth; i++ {
			fmt.Fprintf(&b, "k%d=1\nd%d.x=2\n", i, i)
		}
		src := []byte(b.String())
		return func() {
			var v map[string]any
			if err := Unmarshal(src, &v); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The cached header table and flags keep the old rules.
func TestHeaderKeyRules(t *testing.T) {
	for _, c := range []struct {
		src string
		ok  bool
	}{
		{"[a.b]\nc.d = 1\nc.e = 2\n", true},
		{"[a.b]\nc.d = 1\n[a.b.c]\n", false},
		{"[a.b]\nc = {d = 1}\nc.e = 2\n", false},
		{"[a]\nb.c = 1\n[a.b.d]\n", true},
		{"[[a]]\nb.c = 1\n[[a]]\nb.c = 2\n", true},
		{"[a]\nx = 1\nx = 2\n", false},
		{"[a]\nx = 1\nx.y = 2\n", false},
		{"x = 1\n[a]\nx = 2\n", true},
	} {
		var v map[string]any
		if err := Unmarshal([]byte(c.src), &v); (err == nil) != c.ok {
			t.Errorf("%q: err %v, want ok=%v", c.src, err, c.ok)
		}
	}
}
