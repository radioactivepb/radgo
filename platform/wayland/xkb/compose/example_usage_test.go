package compose_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb"
	"git.radon.win/radon/radui-go/v2/platform/wayland/xkb/compose"
)

// A sequence that the next key does not continue is cancelled, and the
// key is swallowed; the state is then ready for a new sequence.
func ExampleState_Feed_cancel() {
	var t compose.Table
	t.Parse(strings.NewReader(`<Multi_key> <a> <quotedbl> : "ä"` + "\n"))
	s := t.NewState()
	names := map[compose.Result]string{
		compose.Ignored: "ignored", compose.Composing: "composing",
		compose.Composed: "composed", compose.Cancelled: "cancelled",
	}
	for _, key := range []string{"Multi_key", "a", "x", "Multi_key", "a", "quotedbl"} {
		r, text := s.Feed(xkb.KeysymFromName(key))
		fmt.Printf("%s: %s %q\n", key, names[r], text)
	}
	// Output:
	// Multi_key: composing ""
	// a: composing ""
	// x: cancelled ""
	// Multi_key: composing ""
	// a: composing ""
	// quotedbl: composed "ä"
}
