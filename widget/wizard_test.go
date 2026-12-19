package widget

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/window"
)

// wizardClick clicks button b of a wizard.
func wizardClick(r *Root, b *Button) {
	rc := b.WindowRect()
	click(r, rc.X+rc.W/2, rc.Y+rc.H/2)
	r.Layout()
}

// wizardFrameUntil runs frames until the wizard's Work has finished.
func wizardFrameUntil(t *testing.T, r *Root, w *Wizard) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for w.Busy() {
		if time.Now().After(deadline) {
			t.Fatal("work did not finish")
		}
		time.Sleep(time.Millisecond)
		r.Frame()
	}
}

func TestWizardLinearValidateFinish(t *testing.T) {
	name := NewTextField("")
	name.Validate = func(s string) error {
		if s == "" {
			return errors.New("required")
		}
		return nil
	}
	entered := 0
	w := NewWizard(
		WizardPage{Title: "Name", Content: Column(name)},
		WizardPage{Title: "Options", Content: NewLabel("opts")},
		WizardPage{Title: "Summary", Content: NewLabel("sum"), OnEnter: func() { entered++ }},
	)
	var changes []int
	finished, cancelled := 0, 0
	w.OnChange = func(i int) { changes = append(changes, i) }
	w.OnFinish = func() { finished++ }
	w.OnCancel = func() { cancelled++ }
	r, _ := newTestRoot(t, 600, 400, w)
	if w.Current() != 0 || !w.back.Disabled() || w.next.Text() != "Next" {
		t.Fatalf("start: cur %d back disabled %v next %q", w.Current(), w.back.Disabled(), w.next.Text())
	}
	if got := w.Steps(); !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Errorf("Steps %v", got)
	}
	wizardClick(r, w.next) // invalid: stays
	if w.Current() != 0 || r.Focus() != name || name.Err() == nil {
		t.Fatalf("invalid page left: cur %d focus %T", w.Current(), r.Focus())
	}
	typeText(r, "Ada")
	press(r, window.KeyEnter, 0) // Enter is Next when the field does not use it
	if w.Current() != 1 {
		t.Fatalf("Enter did not go next: %d", w.Current())
	}
	wizardClick(r, w.next)
	if w.Current() != 2 || entered != 1 || w.next.Text() != "Finish" {
		t.Fatalf("summary: cur %d entered %d next %q", w.Current(), entered, w.next.Text())
	}
	wizardClick(r, w.back)
	if w.Current() != 1 || !reflect.DeepEqual(w.Path(), []int{0, 1}) {
		t.Fatalf("back: %v", w.Path())
	}
	wizardClick(r, w.next)
	if entered != 2 {
		t.Error("OnEnter not called again going forward")
	}
	wizardClick(r, w.next)
	if finished != 1 || cancelled != 0 {
		t.Errorf("finished %d cancelled %d", finished, cancelled)
	}
	if want := []int{1, 2, 1, 2}; !reflect.DeepEqual(changes, want) {
		t.Errorf("OnChange %v, want %v", changes, want)
	}
	// Finished, the wizard is done: a second Finish, Escape or Cancel
	// does nothing and the buttons are disabled.
	if !w.next.Disabled() || !w.back.Disabled() || !w.cancel.Disabled() {
		t.Error("buttons enabled after Finish")
	}
	if w.Next() || w.Back() {
		t.Error("Next or Back acted after Finish")
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyEscape, 0)
	w.Cancel()
	if finished != 1 || cancelled != 0 || w.Current() != 2 {
		t.Errorf("after Finish: finished %d cancelled %d cur %d", finished, cancelled, w.Current())
	}
}

func TestWizardCancelOnce(t *testing.T) {
	w := NewWizard(WizardPage{Title: "A"}, WizardPage{Title: "B"})
	finished, cancelled := 0, 0
	w.OnFinish = func() { finished++ }
	w.OnCancel = func() { cancelled++ }
	r, _ := newTestRoot(t, 600, 400, w)
	r.SetFocus(w.next)
	press(r, window.KeyEscape, 0)
	press(r, window.KeyEscape, 0)
	w.Cancel()
	if w.Next() || w.Back() || w.Current() != 0 {
		t.Error("moved after Cancel")
	}
	if cancelled != 1 || finished != 0 {
		t.Errorf("cancelled %d finished %d", cancelled, finished)
	}
	if !w.next.Disabled() || !w.cancel.Disabled() {
		t.Error("buttons enabled after Cancel")
	}
}

func TestWizardBranching(t *testing.T) {
	expert := false
	w := NewWizard(
		WizardPage{Title: "Mode", Next: func() int {
			if expert {
				return 1
			}
			return 2
		}},
		WizardPage{Title: "Expert"},
		WizardPage{Title: "Done", Next: func() int { return 0 }}, // on the path: last
	)
	r, _ := newTestRoot(t, 600, 400, w)
	if got := w.Steps(); !reflect.DeepEqual(got, []int{0, 2}) {
		t.Errorf("Steps %v", got)
	}
	expert = true
	if got := w.Steps(); !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Errorf("expert Steps %v", got)
	}
	wizardClick(r, w.next)
	wizardClick(r, w.next)
	if !reflect.DeepEqual(w.Path(), []int{0, 1, 2}) || w.next.Text() != "Finish" {
		t.Errorf("path %v next %q", w.Path(), w.next.Text())
	}
	w.Back()
	w.Back()
	expert = false
	w.Next()
	if !reflect.DeepEqual(w.Path(), []int{0, 2}) {
		t.Errorf("path %v", w.Path())
	}
	// The step list lays out and describes itself.
	r.Frame()
	tree := r.AccessTree("w")
	list := findNode(tree, a11y.RoleList, "Steps")
	if list == nil {
		t.Fatal("no step list")
	}
	done := findNode(tree, a11y.RoleListItem, "Done")
	if done == nil || done.States&a11y.Selected == 0 {
		t.Error("current step not selected")
	}
}

func TestWizardWork(t *testing.T) {
	defer noLeak(t)()
	fail := true
	release := make(chan struct{})
	w := NewWizard(
		WizardPage{Title: "Start"},
		WizardPage{Title: "Install", Work: func(ctx context.Context, report func(TaskProgress)) error {
			<-release
			report(TaskProgress{Fraction: 1})
			if fail {
				return errors.New("disk full")
			}
			return nil
		}},
		WizardPage{Title: "End"},
	)
	r, _ := newTestRoot(t, 600, 400, w)
	w.Next()
	if !w.Busy() || !w.next.Disabled() || !w.back.Disabled() || w.status.Hidden() {
		t.Fatal("not busy during work")
	}
	if w.Next() || w.Back() {
		t.Error("moved during work")
	}
	release <- struct{}{}
	wizardFrameUntil(t, r, w)
	if w.next.Text() != "Retry" || w.errLab.Text() != "disk full" || w.errLab.Hidden() || w.back.Disabled() {
		t.Fatalf("after failure: next %q err %q", w.next.Text(), w.errLab.Text())
	}
	fail = false
	wizardClick(r, w.next) // Retry
	if !w.Busy() {
		t.Fatal("retry did not run the work")
	}
	release <- struct{}{}
	wizardFrameUntil(t, r, w)
	if w.next.Text() != "Next" || !w.status.Hidden() || w.next.Disabled() {
		t.Fatalf("after success: next %q", w.next.Text())
	}
	w.Next()
	if w.Current() != 2 {
		t.Fatal("did not move on")
	}
	// Cancel during work cancels it.
	w.Back()
	w.Back()
	w.Next()
	if !w.Busy() {
		t.Fatal("work not restarted going forward")
	}
	cancelled := false
	w.OnCancel = func() { cancelled = true }
	w.Cancel()
	if w.Busy() || !cancelled {
		t.Error("Cancel left the work running")
	}
	// The cancelled work counts as failed: Next reads Retry, not Next
	// as if there were no work.
	if w.next.Text() != "Retry" || !w.next.Disabled() || !w.errLab.Hidden() {
		t.Errorf("after Cancel: next %q disabled %v", w.next.Text(), w.next.Disabled())
	}
	// The old task finishing later (here with success) changes nothing.
	release <- struct{}{}
	for i := 0; i < 50; i++ {
		time.Sleep(2 * time.Millisecond)
		r.Frame()
		if w.next.Text() != "Retry" || w.Busy() || !w.next.Disabled() {
			t.Fatalf("stale OnDone: next %q busy %v", w.next.Text(), w.Busy())
		}
	}
	// Shown again in a dialog, the wizard works again and Retry
	// restarts the work.
	r.ShowWizard("Again", w)
	r.Layout()
	if w.next.Disabled() || w.next.Text() != "Retry" {
		t.Fatalf("re-shown: next %q disabled %v", w.next.Text(), w.next.Disabled())
	}
	fail = false
	if !w.Next() || !w.Busy() {
		t.Fatal("Retry did not restart the work")
	}
	close(release)
	wizardFrameUntil(t, r, w)
	if w.next.Text() != "Next" || w.Current() != 1 {
		t.Errorf("after retry: next %q cur %d", w.next.Text(), w.Current())
	}
}

func TestWizardFirstPageWorkWaitsForRoot(t *testing.T) {
	defer noLeak(t)()
	ran := make(chan struct{})
	w := NewWizard(WizardPage{Title: "Scan", Work: func(context.Context, func(TaskProgress)) error {
		close(ran)
		return nil
	}})
	if w.Busy() || !w.next.Disabled() {
		t.Fatal("work started, or Next enabled, with no Root")
	}
	r, _ := newTestRoot(t, 600, 400, w)
	<-ran
	wizardFrameUntil(t, r, w)
	if w.next.Disabled() || w.next.Text() != "Finish" {
		t.Errorf("after work: disabled %v text %q", w.next.Disabled(), w.next.Text())
	}
}

func TestWizardInDialog(t *testing.T) {
	r, _ := newTestRoot(t, 800, 600, NewLabel("app"))
	w := NewWizard(WizardPage{Title: "One", Content: NewTextField("")}, WizardPage{Title: "Two"})
	done := false
	w.OnFinish = func() { done = true }
	d := r.ShowWizard("Set up", w)
	r.Layout()
	if len(r.Layers()) != 1 || d.layer == nil {
		t.Fatal("no dialog")
	}
	if _, ok := r.Focus().(*TextField); !ok {
		t.Errorf("focus %T, want the first page's field", r.Focus())
	}
	press(r, window.KeyEnter, 0)
	press(r, window.KeyEnter, 0)
	if !done || len(r.Layers()) != 0 {
		t.Errorf("finish: done %v layers %d", done, len(r.Layers()))
	}
	// Escape cancels and closes.
	w2 := NewWizard(WizardPage{Title: "One"})
	cancelled := false
	w2.OnCancel = func() { cancelled = true }
	r.ShowWizard("Again", w2)
	r.Layout()
	press(r, window.KeyEscape, 0)
	if !cancelled || len(r.Layers()) != 0 {
		t.Errorf("Escape: cancelled %v layers %d", cancelled, len(r.Layers()))
	}
}

func TestWizardStringsAndRTL(t *testing.T) {
	w := NewWizard(WizardPage{Title: "A"}, WizardPage{Title: "B"})
	w.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 600, 400, w)
	r.SetStrings(Strings{Back: "Zurück", Next: "Weiter", Finish: "Fertig", Cancel: "Abbrechen"})
	if w.back.Text() != "Zurück" || w.next.Text() != "Weiter" || w.cancel.Text() != "Abbrechen" {
		t.Errorf("labels %q %q %q", w.back.Text(), w.next.Text(), w.cancel.Text())
	}
	w.Next()
	if w.next.Text() != "Fertig" {
		t.Errorf("finish label %q", w.next.Text())
	}
	r.Frame()
	if w.back.WindowRect().X < w.next.WindowRect().X {
		t.Error("buttons not mirrored")
	}
	// A narrow wizard draws only the current title; it still paints.
	r2, _ := newTestRoot(t, 120, 300, NewWizard(WizardPage{Title: "A long first title"}, WizardPage{Title: "Another long title"}))
	r2.Frame()
}

func TestWizardEmpty(t *testing.T) {
	w := NewWizard()
	r, _ := newTestRoot(t, 300, 200, w)
	if w.Current() != -1 || w.Next() || w.Back() || !w.next.Disabled() || len(w.Steps()) != 0 {
		t.Error("empty wizard")
	}
	r.Frame()
}
