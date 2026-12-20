package spellcheck_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/spellcheck"
)

func Example() {
	// Real apps use spell.OpenLang("en_US") to find an installed
	// Hunspell dictionary; a tiny inline one keeps the example
	// self-contained.
	d, err := spell.Load([]byte("SET UTF-8\n"), []byte("3\nhello\nworld\nthere\n"))
	if err != nil {
		panic(err)
	}
	c := spellcheck.New(d)

	editor := widget.NewTextArea()
	editor.SetStyler(c)
	editor.SetText("hello wrold")
	editor.ContextMenu = func() []*widget.MenuItem {
		return append(c.Menu(editor, nil), editor.EditMenu()...)
	}

	for _, st := range c.StyleLine(0, editor.Text()) {
		fmt.Println("underlined:", editor.Text()[st.Start:st.End])
	}
	// Output:
	// underlined: wrold
}
