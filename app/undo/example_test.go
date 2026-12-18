package undo_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/app/undo"
)

// doc is a tiny document: a list of names.
type doc struct{ names []string }

// typing appends text to a string; consecutive typing merges into one step.
type typing struct {
	s    *string
	text string
}

func (t *typing) Do() error   { *t.s += t.text; return nil }
func (t *typing) Undo() error { *t.s = strings.TrimSuffix(*t.s, t.text); return nil }
func (t *typing) Label() string {
	return "Typing"
}

// Merge absorbs the next keystroke when it is typing into the same string.
func (t *typing) Merge(next undo.Command) bool {
	n, ok := next.(*typing)
	if !ok || n.s != t.s {
		return false
	}
	t.text += n.text
	return true
}

// Keystrokes merge into one "Typing" step; a menu shows its label.
func Example() {
	var text string
	hist := undo.New(nil)
	hist.OnChange(func() {
		// A UI would enable and relabel its Edit menu items here.
	})
	for _, r := range "hello" {
		hist.Do(&typing{&text, string(r)})
	}
	hist.BreakMerge() // the user moved the cursor
	hist.Do(&typing{&text, " world"})

	fmt.Printf("%q, menu: Undo %s\n", text, hist.UndoLabel())
	hist.Undo()
	fmt.Printf("%q\n", text)
	hist.Undo()
	fmt.Printf("%q, can undo: %v, menu: Redo %s\n", text, hist.CanUndo(), hist.RedoLabel())
	// Output:
	// "hello world", menu: Undo Typing
	// "hello"
	// "", can undo: false, menu: Redo Typing
}

// A group makes several commands one step.
func ExampleStack_BeginGroup() {
	d := &doc{}
	add := func(name string) undo.Command {
		return undo.Func("Add "+name,
			func() error { d.names = append(d.names, name); return nil },
			func() error { d.names = d.names[:len(d.names)-1]; return nil })
	}
	hist := undo.New(nil)
	hist.BeginGroup("Add Team")
	hist.Do(add("ann"))
	hist.Do(add("bob"))
	hist.EndGroup()
	fmt.Println(d.names, "Undo "+hist.UndoLabel())
	hist.Undo()
	fmt.Println(d.names, "Redo "+hist.RedoLabel())
	hist.Redo()
	fmt.Println(d.names)
	// Output:
	// [ann bob] Undo Add Team
	// [] Redo Add Team
	// [ann bob]
}

// The clean mark drives a window's "modified" flag.
func ExampleStack_SetClean() {
	n := 0
	inc := undo.Func("Increment",
		func() error { n++; return nil },
		func() error { n--; return nil })
	hist := undo.New(nil)
	hist.Do(inc)
	hist.SetClean() // saved
	fmt.Println(n, "modified:", !hist.IsClean())
	hist.Do(inc)
	fmt.Println(n, "modified:", !hist.IsClean())
	hist.Undo()
	fmt.Println(n, "modified:", !hist.IsClean())
	// Output:
	// 1 modified: false
	// 2 modified: true
	// 1 modified: false
}
