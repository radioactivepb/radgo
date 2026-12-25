package terminal

import (
	"fmt"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// The View tells which of its text was typed, so that readers say a
// completed name but not typed letters twice (radgo #544). Pasted text is a
// key's answer: readers don't echo it.
func TestAccessTyped(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(v *View, h *widgettest.Harness)
		want func(k *a11y.TypedKeys)
	}{
		{"nothing", func(*View, *widgettest.Harness) {}, func(*a11y.TypedKeys) {}},
		{"letters", func(_ *View, h *widgettest.Harness) { h.Type("aé") }, func(k *a11y.TypedKeys) { k.Text("aé") }},
		{"input method", func(v *View, _ *widgettest.Harness) { v.IME(window.IMEEvent{Commit: "日本"}) }, func(k *a11y.TypedKeys) { k.Text("日本") }},
		{"Tab", func(_ *View, h *widgettest.Harness) { h.Type("a"); h.Press(window.KeyTab, 0) }, func(k *a11y.TypedKeys) { k.Text("a"); k.Tab() }},
		{"Enter", func(_ *View, h *widgettest.Harness) { h.Type("a"); h.Press(window.KeyEnter, 0) }, func(k *a11y.TypedKeys) { k.Text("a"); k.Enter() }},
		{"Up", func(_ *View, h *widgettest.Harness) { h.Press(window.KeyUp, 0) }, func(k *a11y.TypedKeys) { k.Key() }},
		{"Ctrl+R", func(_ *View, h *widgettest.Harness) { h.Press(window.KeyR, window.ModCtrl) }, func(k *a11y.TypedKeys) { k.Key() }},
		{"paste", func(v *View, _ *widgettest.Harness) { v.Paste("abc") }, func(k *a11y.TypedKeys) { k.Key() }},
	} {
		v, h, p := newViewH(t)
		c.do(v, h)
		feed(t, h, p, v, "$ x")
		var want a11y.TypedKeys
		c.want(&want)
		// All but the time of the last key.
		str := func(k a11y.TypedKeys) string {
			r := reflect.ValueOf(k)
			return fmt.Sprint(r.FieldByName("chars"), r.FieldByName("line"), r.FieldByName("last"))
		}
		for _, n := range h.Tree().Nodes {
			if n.Role == a11y.RoleTerminal && str(n.Text.Typed) != str(want) {
				t.Errorf("%s: %s, want %s", c.name, str(n.Text.Typed), str(want))
			}
		}
	}
}
