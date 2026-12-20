package widget_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A Git client's commit button: the main part commits, its menu offers
// the alternatives. Both come from actions, so disabling Commit (with
// nothing staged) greys out the button and its arrow, and a "New"
// button opens a menu of documents to make.
func ExampleAction_SplitButton() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Commit"},
	}, func(root *widget.Root) widget.Widget {
		commit := widget.NewAction("git.commit", "Commit", func() { /* commit */ })
		commit.SetShortcuts("Primary+Enter")
		push := widget.NewAction("git.commitPush", "Commit and Push", func() { /* commit, push */ })
		amend := widget.NewAction("git.amend", "Amend Last Commit", func() { /* amend */ })
		root.AddActions(commit, push, amend)

		split := commit.SplitButton(push.MenuItem(), amend.MenuItem())
		split.Kind = widget.ButtonPrimary
		newDoc := widget.NewMenuButton("New",
			&widget.MenuItem{Label: "Document", Action: func() { /* new document */ }},
			&widget.MenuItem{Label: "Folder", Action: func() { /* new folder */ }})
		return widget.Row(newDoc, split)
	})
	if err != nil {
		fmt.Println(err)
	}
}

// A checkable tree of components: checking a component group checks
// everything in it, and its parent shows mixed while only some of it is
// checked.
func ExampleTree_CheckedNodes() {
	kids := map[string][]string{
		"App":  {"Core", "Docs"},
		"Docs": {"Manual", "Examples"},
	}
	tr := widget.NewTree([]string{"App"}, func(n string) []string { return kids[n] },
		func(n string) string { return n })
	tr.Checkable = true
	tr.SetExpanded("App", true)
	tr.SetExpanded("Docs", true)

	tr.SetChecked("Docs", true)
	app, _ := tr.CheckState("App")
	fmt.Println(tr.CheckedNodes(), app == widget.CheckMixed)

	tr.SetChecked("Core", true) // now all of App is checked
	tr.SetChecked("Examples", false)
	fmt.Println(tr.CheckedNodes())
	// Output:
	// [Docs] true
	// [Core Manual]
}
