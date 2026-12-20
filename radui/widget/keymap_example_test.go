package widget_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radui/widget"
)

// An app lets the user change its shortcuts and keeps the changes in its
// settings file (radlib's app/settings). Only the shortcuts the user
// changed are saved, so a new default in a later version still reaches
// everyone who left that action alone. A real app opens the store with
// dirs.Default().AppID(...) and no Path; this example uses a temporary
// folder.
func ExampleKeymap() {
	type Prefs struct {
		Keys widget.SavedKeymap `toml:"keys"`
	}
	dir, _ := os.MkdirTemp("", "keymap")
	defer os.RemoveAll(dir)
	opt := &settings.Options{Path: filepath.Join(dir, "settings.toml"), System: []string{}}

	launch := func(userEdits func(k *widget.Keymap, save *widget.Action)) {
		st, err := settings.Open(dirs.App{}, Prefs{}, opt)
		if st == nil {
			fmt.Println(err)
			return
		}
		defer st.Close()

		save := widget.NewAction("file.save", "Save", nil)
		save.SetShortcuts("Primary+S")
		find := widget.NewAction("edit.find", "Find", nil)
		find.SetShortcuts("Primary+F", "F3")

		k := widget.NewKeymap(save, find) // after the defaults are set
		k.Restore(st.Get().Keys)
		k.OnChange = func() { st.Update(func(p *Prefs) { p.Keys = k.State() }) }
		// root.AddActions(k.Actions()...), and a preferences page
		// showing widget.NewShortcutEditor(k).
		fmt.Println(save.Shortcuts(), find.Shortcuts())

		if userEdits != nil {
			userEdits(k, save)
		}
	}

	launch(func(k *widget.Keymap, save *widget.Action) { k.Set(save, "Primary+Shift+S") })
	launch(nil)
	// Output:
	// [Primary+S] [Primary+F F3]
	// [Primary+Shift+S] [Primary+F F3]
}
