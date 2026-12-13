package compose_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb"
	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb/compose"
)

// Feed every key press's keysym through a State; send text only when a
// sequence is Composed, and swallow keys while Composing. Load reads the
// user's real tables (XCOMPOSEFILE, ~/.XCompose, the locale's file).
func Example() {
	var t compose.Table
	t.Parse(strings.NewReader(`
<dead_acute> <e>     : "é"
<Multi_key> <o> <c>  : "©"
`))
	s := t.NewState()
	for _, key := range []string{"dead_acute", "e", "Multi_key", "o", "c", "x"} {
		r, text := s.Feed(xkb.KeysymFromName(key))
		switch r {
		case compose.Composed:
			fmt.Printf("%s: type %q\n", key, text)
		case compose.Composing:
			fmt.Printf("%s: wait\n", key)
		case compose.Ignored:
			fmt.Printf("%s: handle as usual\n", key)
		}
	}
	// Output:
	// dead_acute: wait
	// e: type "é"
	// Multi_key: wait
	// o: wait
	// c: type "©"
	// x: handle as usual
}
