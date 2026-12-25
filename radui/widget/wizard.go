package widget

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// WizardPage is one step of a Wizard.
type WizardPage struct {
	// Title names the step in the step list and, for assistive
	// technologies, the page.
	Title string
	// Content is the page's body. The Wizard takes it as a child while
	// the page is on its path. Each page needs its own Content.
	Content Widget
	// Validate, if set, checks the page when the user asks for Next or
	// Finish; an error keeps the wizard on the page, so Validate should
	// show why (TextField.SetError, a Label). Nil means
	// ValidateAll(Content), which shows each field's message and
	// focuses the first invalid one.
	Validate func() error
	// Next, if set, returns the index of the page that follows this
	// one, for a wizard that branches on the user's answers. Nil means
	// the page after it in the list. An index outside the pages, or of
	// a page already on the path back to the first, makes this the last
	// page: its Next button reads Finish. The button and the step list
	// follow it as the user answers: the Root calls Next again at each
	// frame, so it should be cheap and must not have side effects. A
	// press of the button or Enter that finds the button out of date
	// updates it and does nothing else, so the wizard never finishes on
	// a button that reads Next, nor goes on from one that reads Finish.
	Next func() int
	// OnEnter, if set, is called each time the user moves forward onto
	// the page, before it is shown and before its Work starts: fill a
	// summary page here.
	OnEnter func()
	// Work, if set, runs (Root.Go) each time the user moves forward
	// onto the page, with its progress shown under the page; Back and
	// Next wait for it. If it fails, its error is shown, Back works
	// again and Next reads Retry and runs it again. Cancel cancels it
	// along with the wizard.
	Work TaskFunc
}

// Wizard leads the user through a series of pages (an installer,
// first-run setup, an import): a step list at the top, the current page
// on a PageStack, and Back, Cancel and Next buttons at the bottom; Next
// reads Finish on the last page. Each page's Validate gates Next, its
// Next func may branch, its Work may run in the background with
// progress, and its OnEnter may fill a summary. Back returns to the
// previous page on the path the user took, as it was left.
//
// Keyboard: Enter (when the focused widget does not use it) is Next or
// Finish, once per press however long it is held, Escape is Cancel, and
// PageStack's back key (Command+[ on macOS, Alt+Left elsewhere) is
// Back. While a page's Work disables the button that had the focus, the
// Wizard holds it, so Escape still cancels, and Next gets it when the
// Work ends. Show it full-window as a
// Root's content, inside any layout, or in a dialog with
// Root.ShowWizard. Assistive technologies see the step list as a list
// with the current step selected, and the page as a group named by its
// title.
//
// Make one with NewWizard; the zero Wizard has no pages. Use it on the
// UI goroutine.
type Wizard struct {
	Base
	// OnFinish, if set, is called when the user finishes on the last
	// page and it is valid. A dialog from ShowWizard closes first.
	// Once finished or cancelled the wizard is done: its buttons are
	// disabled and Next, Back, Cancel, Enter and Escape do nothing,
	// so OnFinish and OnCancel are called at most once between them
	// (ShowWizard shows a done wizard again as it was left).
	OnFinish func()
	// OnCancel, if set, is called when the user cancels (the Cancel
	// button, Escape). A dialog from ShowWizard closes first.
	OnCancel func()
	// OnChange, if set, is called with the page's index after the user
	// moves to another page (Next or Back). Like Button.Click, the
	// Wizard's Next and Back methods act as the user and call it, as
	// Next and Cancel call OnFinish and OnCancel.
	OnChange func(index int)

	pages  []WizardPage
	path   []int
	stack  *PageStack
	steps  *wizardSteps
	back   *Button
	cancel *Button
	next   *Button
	status *Flex // the work's progress or error
	tview  *TaskView
	errLab *Label

	task       *Task // the current page's Work, while it runs
	failed     bool  // the current page's Work failed or was cancelled
	done       bool  // finished or cancelled: inert until shown again
	pending    bool  // the first page's Work waits for a Root
	dialog     *Dialog
	finishText bool // next shows Finish
	holding    bool // the Wizard holds the focus until Next works again
}

// wizardPad is the space around the page and between the parts, in
// logical pixels.
const wizardPad = 12

// NewWizard returns a wizard showing pages[0]. It copies pages; their
// Content widgets become its children as they are reached. With no
// pages it shows only Cancel.
func NewWizard(pages ...WizardPage) *Wizard {
	w := &Wizard{pages: append([]WizardPage(nil), pages...)}
	str := englishStrings
	w.back = NewButton(str.Back, func() { w.Back() })
	w.cancel = NewButton(str.Cancel, func() { w.Cancel() })
	w.next = NewPrimaryButton(str.Next, func() { w.advance(true) })
	w.steps = &wizardSteps{w: w}
	w.stack = NewPageStack("", nil)
	w.stack.SetHeaderHidden(true)
	w.stack.Grow = 1
	w.stack.fallback = func() Widget { return w.next }
	w.stack.goBack = w.Back
	w.tview = NewTaskView()
	w.tview.CancelButton().SetHidden(true)
	w.errLab = NewParagraph("")
	w.errLab.SetHidden(true)
	w.status = Column(w.tview, w.errLab)
	w.status.SetHidden(true)
	row := Row(w.back, NewSpacer(), w.cancel, w.next).WithGap(8)
	w.SetChildren(Column(w.steps, w.stack, w.status, row).WithGap(wizardPad).WithPadding(Pad(wizardPad)))
	if len(w.pages) > 0 {
		w.path = []int{0}
		w.stack.Push(w.pages[0].Title, w.content(0))
		w.enter(0)
	}
	w.sync()
	return w
}

// content returns page i's Content, or an empty placeholder.
func (w *Wizard) content(i int) Widget {
	if w.pages[i].Content == nil {
		w.pages[i].Content = &Spacer{}
	}
	return w.pages[i].Content
}

// Len returns the number of pages.
func (w *Wizard) Len() int { return len(w.pages) }

// Current returns the index of the page shown, or -1 with no pages.
func (w *Wizard) Current() int {
	if len(w.path) == 0 {
		return -1
	}
	return w.path[len(w.path)-1]
}

// Path returns the indexes of the pages from the first to the current
// one, as the user took them.
func (w *Wizard) Path() []int { return append([]int(nil), w.path...) }

// Steps returns the indexes of the pages the step list shows: the path
// so far, then the pages ahead as each page's Next func gives them
// now.
func (w *Wizard) Steps() []int {
	plan := append([]int(nil), w.path...)
	for len(plan) > 0 && len(plan) <= len(w.pages) {
		j := w.follow(plan[len(plan)-1], plan)
		if j < 0 {
			break
		}
		plan = append(plan, j)
	}
	return plan
}

// follow returns the page after page i, or -1 when i is the last given
// the pages already on path.
func (w *Wizard) follow(i int, path []int) int {
	j := i + 1
	if f := w.pages[i].Next; f != nil {
		j = f()
	}
	if j < 0 || j >= len(w.pages) {
		return -1
	}
	for _, k := range path {
		if k == j {
			return -1
		}
	}
	return j
}

// Busy reports whether the current page's Work is running.
func (w *Wizard) Busy() bool { return w.task != nil }

// Next does what the Next button does: it validates the current page
// and moves to the page after it, or finishes on the last page (calling
// OnFinish). After a failed or cancelled Work it runs the Work again
// instead. It reports whether it did anything: it does nothing while
// Work runs, when the page is invalid, when the wizard is disabled, or
// once it is done (finished or cancelled).
func (w *Wizard) Next() bool { return w.advance(false) }

// advance is Next. With shown, the user asked for it with the button or
// Enter: where the button does not say what would happen now, it is
// brought up to date in place of that.
func (w *Wizard) advance(shown bool) bool {
	cur := w.Current()
	if cur < 0 || w.task != nil || w.done || w.Disabled() {
		return false
	}
	if w.failed {
		w.startWork()
		return true
	}
	if !w.valid(cur) {
		return false
	}
	j := w.follow(cur, w.path)
	if shown && (j < 0) != w.finishText {
		w.sync()
		return true
	}
	if j < 0 {
		w.done = true
		w.sync()
		w.closeDialog()
		if w.OnFinish != nil {
			w.OnFinish()
		}
		return true
	}
	w.path = append(w.path, j)
	w.stack.Push(w.pages[j].Title, w.content(j))
	w.enter(j)
	w.sync()
	if w.OnChange != nil {
		w.OnChange(j)
	}
	return true
}

func (w *Wizard) valid(i int) bool {
	p := &w.pages[i]
	if p.Validate != nil {
		return p.Validate() == nil
	}
	return ValidateAll(p.Content) == nil
}

// Back does what the Back button does: it returns to the previous page
// on the path, as it was left. It reports whether it did: not on the
// first page, while Work runs, when the wizard is disabled, or once it
// is done.
func (w *Wizard) Back() bool {
	if len(w.path) < 2 || w.task != nil || w.done || w.Disabled() {
		return false
	}
	w.path = w.path[:len(w.path)-1]
	w.stack.Pop()
	w.failed = false
	w.sync()
	if w.OnChange != nil {
		w.OnChange(w.Current())
	}
	return true
}

// Cancel does what the Cancel button does: it cancels the running
// Work, if any, closes the dialog from ShowWizard, if any, and calls
// OnCancel. A cancelled Work counts as failed: if the wizard is shown
// again, Next reads Retry. Once the wizard is done it does nothing.
func (w *Wizard) Cancel() {
	if w.done {
		return
	}
	w.done = true
	if w.task != nil {
		w.task.Cancel()
		w.tview.Remove(w.task)
		w.task = nil
		w.failed = true
		w.errLab.SetText("")
	}
	w.sync()
	w.closeDialog()
	if w.OnCancel != nil {
		w.OnCancel()
	}
}

func (w *Wizard) closeDialog() {
	if w.dialog != nil {
		d := w.dialog
		w.dialog = nil
		d.Close()
	}
}

// enter runs page i's OnEnter and starts its Work.
func (w *Wizard) enter(i int) {
	w.failed = false
	if f := w.pages[i].OnEnter; f != nil {
		f()
	}
	if w.pages[i].Work != nil {
		w.startWork()
	}
}

// startWork runs the current page's Work, or waits for a Root (also
// while a dialog window measures the wizard: startPending).
func (w *Wizard) startWork() {
	r := w.Root()
	if r == nil || r.sizing() {
		w.pending = true
		w.sync()
		return
	}
	w.pending, w.failed = false, false
	page := w.Current()
	var t *Task
	t = r.Go(context.Background(), w.pages[page].Work, &TaskOptions{
		Name: w.pages[page].Title,
		OnDone: func(err error) {
			if w.task != t {
				return // cancelled, or the wizard moved on
			}
			w.task = nil
			w.tview.Remove(t)
			if err != nil && !errors.Is(err, context.Canceled) {
				w.failed = true
				w.errLab.SetText(err.Error())
			}
			w.sync()
		},
	})
	w.task = t
	w.tview.Add(t)
	w.sync()
}

// attachHook registers the wizard with its Root, which keeps its button
// and step list current (refresh), and starts a Work that waited for a
// Root.
func (w *Wizard) attachHook() {
	if r := w.Root(); r != nil && !slices.Contains(r.wizards, w) {
		r.wizards = append(r.wizards, w)
	}
	if w.pending && w.Current() >= 0 && w.pages[w.Current()].Work != nil {
		w.startWork()
	}
}

// syncWizards brings the buttons and step lists of the Root's wizards up
// to date: the user's answers on a page decide what follows it.
func (r *Root) syncWizards() {
	r.wizards = slices.DeleteFunc(r.wizards, func(w *Wizard) bool { return w.Root() != r })
	for _, w := range r.wizards {
		w.refresh()
	}
}

// refresh syncs the wizard if the pages' Next funcs answer otherwise
// than at the last sync. Work that runs leaves them until it ends.
func (w *Wizard) refresh() {
	cur := w.Current()
	if cur < 0 || w.done || w.task != nil || w.pending {
		return
	}
	if (w.follow(cur, w.path) < 0) != w.finishText || !slices.Equal(w.Steps(), w.steps.plan) {
		w.sync()
	}
}

// keepKeys moves the focus off a button that sync is about to disable,
// as Next is while a page's Work runs: the focus would be left on
// nothing, and the wizard deaf to Enter and Escape. Next takes it if it
// works, else the Wizard itself (not Cancel, where a second press of
// Enter would cancel the Work) until Next works again (giveKeys).
func (w *Wizard) keepKeys(backOff, nextOff bool) {
	r := w.Root()
	if r == nil || w.done {
		return
	}
	switch f := r.Focus(); {
	case f == Widget(w.back) && backOff && !nextOff && canFocus(w.next, r):
		r.setFocusReveal(w.next, false)
	case f == Widget(w.back) && backOff, f == Widget(w.next) && nextOff:
		w.holding = true
		w.SetFocusable(true)
		r.setFocusReveal(w, false)
	}
}

// giveKeys ends what keepKeys began, once Next works again or the wizard
// is done.
func (w *Wizard) giveKeys(nextOff bool) {
	if !w.holding || nextOff && !w.done {
		return
	}
	w.holding = false
	w.SetFocusable(false)
	r := w.Root()
	if r == nil || w.done {
		return
	}
	if r.Focus() == Widget(w) {
		r.setFocusReveal(w.next, false)
	}
	for _, l := range r.layers { // a dialog the Work ended under gives it back
		if l.prevFocus == Widget(w) {
			l.prevFocus = w.next
		}
	}
}

// sync updates the buttons, the status area and the step list.
func (w *Wizard) sync() {
	cur := w.Current()
	busy := w.task != nil || w.pending
	backOff := len(w.path) < 2 || busy || w.done
	nextOff := cur < 0 || busy || w.done
	w.keepKeys(backOff, nextOff)
	w.back.SetDisabled(backOff)
	w.next.SetDisabled(nextOff)
	w.cancel.SetDisabled(w.done)
	w.giveKeys(nextOff)
	str := stringsOf(w)
	w.finishText = cur >= 0 && w.follow(cur, w.path) < 0
	switch {
	case w.failed:
		w.next.SetText(str.Retry)
	case w.finishText:
		w.next.SetText(str.Finish)
	default:
		w.next.SetText(str.Next)
	}
	w.errLab.SetHidden(!w.failed || w.errLab.Text() == "")
	if w.failed {
		w.errLab.Color = w.Theme().Danger
	}
	w.status.SetHidden(!busy && !w.failed)
	w.steps.changed()
}

// stringsChanged relabels the buttons from the Root's table.
func (w *Wizard) stringsChanged() {
	str := stringsOf(w)
	w.back.SetText(str.Back)
	w.cancel.SetText(str.Cancel)
	w.sync()
}

// ThemeChanged recolours a shown error.
func (w *Wizard) ThemeChanged() {
	if w.failed && w.Theme() != nil {
		w.errLab.Color = w.Theme().Danger
	}
}

// Event takes Enter as Next and Escape as Cancel when the focused
// widget inside did not use them (Widget).
func (w *Wizard) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed {
		return false
	}
	if k.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 {
		return false
	}
	switch k.Key {
	case window.KeyEnter, window.KeyKPEnter:
		if k.Repeat {
			return !w.done // a held key does not walk through the pages
		}
		return w.advance(true)
	case window.KeyEscape:
		if w.Disabled() || w.done {
			return false
		}
		w.Cancel()
		return true
	}
	return false
}

// Access describes the wizard as a group named by its Label, or by the
// current page's title (Accessible).
func (w *Wizard) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	if c.Node.Name == "" {
		if cur := w.Current(); cur >= 0 {
			c.Node.Name = w.pages[cur].Title
		}
	}
}

// ShowWizard shows w in a modal dialog titled title, without the
// dialog's own buttons: the wizard's Cancel and Escape, and its Finish,
// close the dialog before calling OnCancel or OnFinish. A wizard that
// was finished or cancelled is shown again as it was left, working
// again (after a cancelled Work, Next reads Retry). It returns the
// dialog.
func (r *Root) ShowWizard(title string, w *Wizard) *Dialog {
	w.done = false
	w.sync()
	d := NewDialog(title, w)
	d.row.SetHidden(true)
	d.OnCancel = w.Cancel
	w.dialog = d
	r.ShowDialog(d)
	return d
}

// wizardSteps is a Wizard's step list: a numbered circle per step,
// joined by lines, with the titles beside them while they fit (else
// only the current one's).
type wizardSteps struct {
	Base
	w    *Wizard
	plan []int
	lays []*text.Layout
}

// Step list metrics, in logical pixels.
const (
	stepDot = 22 // circle diameter
	stepGap = 8  // circle to title, and title to the next line
	stepRun = 16 // the joining line's shortest length
)

func (s *wizardSteps) changed() {
	s.plan = s.w.Steps()
	s.lays = nil
	s.Relayout()
	s.Invalidate()
	s.accessChanged()
}

// ThemeChanged drops the cached layouts.
func (s *wizardSteps) ThemeChanged() { s.lays = nil }

func (s *wizardSteps) layouts() []*text.Layout {
	if len(s.lays) != len(s.plan) {
		s.lays = s.lays[:0]
		for _, i := range s.plan {
			s.lays = append(s.lays, s.Theme().Body().Layout(s.w.pages[i].Title, text.Options{}))
		}
	}
	return s.lays
}

// full is the width with every title shown.
func (s *wizardSteps) full() float64 {
	w := 0.0
	for i, l := range s.layouts() {
		if i > 0 {
			w += stepRun + 2*stepGap
		}
		w += stepDot
		if l.Width > 0 {
			w += stepGap + l.Width
		}
	}
	return w
}

// Measure returns the width with every title shown, and one circle's height (Widget).
func (s *wizardSteps) Measure(c Constraints) Size {
	if len(s.plan) == 0 || s.Theme() == nil {
		return c.Clamp(Size{})
	}
	h := max(stepDot, s.Theme().Body().Metrics().LineHeight())
	return c.Clamp(Size{min(s.full(), c.MaxW), h})
}

// dots returns the left edge of each circle, laid out left to right,
// and whether only the current title fits.
func (s *wizardSteps) dots() ([]float64, bool) {
	lays := s.layouts()
	n := len(lays)
	xs := make([]float64, n)
	if s.full() <= s.rect.W {
		x := 0.0
		for i, l := range lays {
			xs[i] = x
			x += stepDot
			if l.Width > 0 {
				x += stepGap + l.Width
			}
			x += 2*stepGap + stepRun
		}
		return xs, false
	}
	// Circles spread evenly, the current title after its circle.
	cur := len(s.w.path) - 1
	title := 0.0
	if cur >= 0 && cur < n && lays[cur].Width > 0 {
		title = stepGap + lays[cur].Width
	}
	step := 0.0
	if n > 1 {
		step = max(stepDot+4, (s.rect.W-stepDot-title)/float64(n-1))
	}
	x := 0.0
	for i := range xs {
		xs[i] = x
		x += step
		if i == cur {
			x += title
		}
	}
	return xs, true
}

// shows reports whether step i's title is drawn.
func shows(compact bool, i, cur int) bool { return !compact || i == cur }

// mirror mirrors r, laid out left to right, in a right-to-left
// subtree.
func (s *wizardSteps) mirror(r gfx.Rect) gfx.Rect {
	if s.rtl() {
		return mirrorX(r, s.rect.W)
	}
	return r
}

func (s *wizardSteps) dotRect(xs []float64, i int) gfx.Rect {
	return s.mirror(gfx.Rect{X: xs[i], Y: (s.rect.H - stepDot) / 2, W: stepDot, H: stepDot})
}

// Paint draws the circles, the lines between them and the titles.
func (s *wizardSteps) Paint(p *Painter) {
	if len(s.plan) == 0 {
		return
	}
	t := p.Theme
	lays := s.layouts()
	xs, compact := s.dots()
	cur := len(s.w.path) - 1
	f := t.Font(TypeSmall)
	for i, l := range lays {
		end := xs[i] + stepDot // left to right
		if l.Width > 0 && shows(compact, i, cur) {
			end += stepGap + l.Width
		}
		if i+1 < len(lays) {
			col := t.Border
			if i < cur {
				col = t.Accent
			}
			if w := xs[i+1] - end - 2*stepGap; w > 0 {
				p.Fill(s.mirror(gfx.Rect{X: end + stepGap, Y: s.rect.H/2 - 0.5, W: w, H: 1}), col)
			}
		}
		d := s.dotRect(xs, i)
		cx, cy := d.X+d.W/2, d.Y+d.H/2
		fg := t.TextMuted
		switch {
		case i < cur:
			p.FillCircle(cx, cy, d.W/2, t.Accent)
			p.Check(d.Inset(6), 1.8, t.AccentText)
		case i == cur:
			bg, _ := accentLabel(t)
			p.FillCircle(cx, cy, d.W/2, bg)
			fg = t.Text
		default:
			p.StrokeCircle(cx, cy, d.W/2-0.5, 1, t.BorderStrong)
		}
		if i >= cur {
			num := f.Layout(strconv.Itoa(i+1), text.Options{})
			c := t.TextMuted
			if i == cur {
				_, c = accentLabel(t)
			}
			p.DrawLayout(num, cx-num.Width/2, cy-num.Height/2, c)
		}
		if l.Width > 0 && shows(compact, i, cur) {
			r := s.mirror(gfx.Rect{X: xs[i] + stepDot + stepGap, W: l.Width})
			p.DrawLayout(l, r.X, (s.rect.H-l.Height)/2, fg)
		}
	}
}

// Access describes the steps as a list with the current one selected
// (Accessible).
func (s *wizardSteps) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleList
	c.Node.Name = stringsOf(s).Steps
	if len(s.plan) == 0 {
		return
	}
	xs, _ := s.dots()
	cur := len(s.w.path) - 1
	for i, pg := range s.plan {
		n := c.Virtual(i, s.dotRect(xs, i))
		n.Role = a11y.RoleListItem
		n.Name = s.w.pages[pg].Title
		n.States |= a11y.Selectable
		if i == cur {
			n.States |= a11y.Selected
		}
	}
}
