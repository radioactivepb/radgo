package updateprompt

import (
	"context"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/app/update"
	"git.radon.win/radon/radui-go/v2/widget"
)

// Watch runs c's scheduled checks (Checker.Run) on a new goroutine
// until ctx is done, and offers each release that Checker.ShouldOffer
// allows: on root's goroutine it makes a Flow with opt, with
// Options.Checker set to c, and passes it to show. A nil show means
// Flow.ShowDialog; to offer releases in a banner instead, show can put
// f.Banner() in the layout. A nil opt means the zero Options.
//
// While a flow from Watch is not Dismissed, a newer release found by a
// check is not offered; a later check offers it. Nothing is offered
// once root's window has closed; cancel ctx then to stop the checks.
//
// Watch sets c.OnRelease; c.OnError, if set, gets the failed checks, on
// Run's goroutine. Call Watch on the UI goroutine, once per Checker,
// after Checker.Start.
func Watch(ctx context.Context, root *widget.Root, c *update.Checker, opt *Options, show func(*Flow)) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o.Checker = c
	if show == nil {
		show = (*Flow).ShowDialog
	}
	var cur *Flow // the flow showing; UI goroutine only
	offer := func(rel *update.Release) {
		if ctx.Err() != nil {
			return
		}
		if w := root.Window(); w != nil && w.Closed() {
			return
		}
		if cur != nil && cur.State() != Dismissed {
			return
		}
		// Asked again: the user may have picked Skip or Later since
		// the check.
		if !c.ShouldOffer(rel) {
			return
		}
		o := o // each Flow its own copy
		cur = New(root, rel, &o)
		show(cur)
	}
	c.OnRelease = func(rel *update.Release) {
		root.Post(func() { offer(rel) })
	}
	go c.Run(ctx)
}

// WhatsNew shows trial's release notes in a "What's new in version X"
// dialog, after the restart into an update installed by
// Checker.Install, and reports whether it showed it. It shows nothing
// unless trial is the update that runs now, starting for the first
// time: its Version is running (update.Compare), its Starts is 0 and it
// has Notes.
//
// Read trial from Checker.State before Checker.Start, which counts the
// start or, with MaxStarts 0, clears the trial:
//
//	trial := checker.State().Trial
//	checker.Start()
//	// ... on the UI goroutine:
//	updateprompt.WhatsNew(root, trial, updater.Version, nil)
//
// Of opt only Strings and NotesHeight are used; a nil opt means the
// zero Options. Call WhatsNew on the UI goroutine.
func WhatsNew(root *widget.Root, trial update.Trial, running string, opt *Options) bool {
	if trial.Version == "" || trial.Notes == "" || trial.Starts != 0 ||
		update.Compare(trial.Version, running) != 0 {
		return false
	}
	var o Options
	if opt != nil {
		o = *opt
	}
	str := o.Strings
	fillStrings(&str)
	d := widget.NewDialog(fmt.Sprintf(str.WhatsNew, trial.Version), notesView(trial.Notes, o.NotesHeight))
	ok := d.AddButton(str.Close, widget.ButtonPrimary, nil)
	d.OnCancel = ok.Click
	root.ShowDialog(d)
	root.SetFocus(ok)
	return true
}

// notesView shows release notes, scrolling beyond height logical
// pixels (DefaultNotesHeight when 0 or less).
func notesView(notes string, height float64) widget.Widget {
	if height <= 0 {
		height = DefaultNotesHeight
	}
	sv := widget.NewScrollView(widget.NewParagraph(notes))
	sv.MaxH = height
	return sv
}
