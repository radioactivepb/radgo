package markdown

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// #394 (0.2.0 confirming review, pass 4): with Options.Smart a matched
// quote pair stayed on the delimiter stack, so each later closing quote
// walked back over all of them: quadratic in `"a"a"a...`.
func TestSmartQuotesLinear(t *testing.T) {
	opt := &Options{Smart: true}
	if got, want := string(ToHTML([]byte(`"a"a"a`), opt)), "<p>“a”a”a</p>\n"; got != want {
		t.Errorf("ToHTML = %q, want %q", got, want)
	}
	testutil.CheckGrowth(t, 5000, 40000, 1.6, func(n int) func() {
		src := []byte(`"` + strings.Repeat(`a"`, n))
		return func() { ToHTML(src, opt) }
	})
}
