package widget

import (
	"context"
	"sync"

	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// TaskProgress is what a background task reports: how far it is and
// what it is doing.
type TaskProgress struct {
	// Fraction is the part done, from 0 to 1. A negative Fraction means
	// the task cannot tell (an indeterminate bar).
	Fraction float64
	// Status is a short line on what the task is doing now ("Copying
	// photo.jpg"). Empty means the task's Name.
	Status string
}

// TaskFunc is the work Root.Go runs off the UI goroutine. It should
// return soon after ctx is done (ctx.Err() is the usual error then). It
// may call report from any goroutine, as often as it likes, until it
// returns: reports are merged, and only the latest reaches the UI
// goroutine at each frame. Reports made after it returned are dropped.
//
// TaskFunc must not touch widgets or the Root (other than Root.Post):
// they belong to the UI goroutine.
type TaskFunc func(ctx context.Context, report func(TaskProgress)) error

// TaskOptions configures Root.Go. A nil *TaskOptions and the zero value
// mean no name and no callbacks.
type TaskOptions struct {
	// Name says what the task is ("Copying 12 files"). TaskView shows it
	// while the task reports no Status.
	Name string
	// OnProgress, if set, is called on the UI goroutine with the latest
	// report, at most once per frame.
	OnProgress func(TaskProgress)
	// OnDone, if set, is called on the UI goroutine once the task has
	// returned, with its error: nil on success. A cancelled task has
	// the error its TaskFunc returned, usually context.Canceled. It is
	// called after the last OnProgress.
	OnDone func(err error)
}

// Task is work started by Root.Go. Its Cancel and Done methods may be
// called from any goroutine; the others belong to the UI goroutine,
// where its state changes.
type Task struct {
	root   *Root
	name   string
	opt    TaskOptions
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	latest   TaskProgress // the latest report, under mu
	fresh    bool         // latest is not delivered yet, under mu
	returned bool         // the TaskFunc returned, under mu

	// UI goroutine only.
	prog     TaskProgress
	finished bool
	err      error
	views    []*TaskView
}

// Go runs fn on a new goroutine and returns its Task. The context fn
// gets is done when ctx is, when Task.Cancel is called, and when the
// Root's window closes (Root.Close, a close request that OnClose
// allows, or the window closing otherwise, seen at the next Step). Its
// reports and its end are delivered on the UI goroutine through Post,
// to opt's callbacks and to TaskViews showing the task.
//
// Callbacks run only while the Root's loop runs: once the window has
// closed and the loop stopped, they are not called, but fn is still
// cancelled and Done still closes when it returns. A goroutine is
// left behind only while fn ignores its context. A panic in fn is not
// recovered: like any goroutine's, it ends the program.
//
// On the Root of a dialog window (ShowDialogWindow) or a tool window
// (OpenToolWindow), Go runs the task on the Root that opened it, as for
// a dialog shown in the window: it outlives the window and is among
// that Root's Tasks.
//
// For work that each new request makes out of date (a search as the user
// types, a preview of the selected file), start it with a LatestTask: it
// cancels the request before and never delivers its results. Cancelling
// the old Task by hand is not enough, as it may have returned already,
// with its OnDone on the way.
//
// Call Go on the UI goroutine. A nil ctx means context.Background().
func (r *Root) Go(ctx context.Context, fn TaskFunc, opt *TaskOptions) *Task {
	if opt != nil && opt.OnDone != nil && len(r.actingIn) > 0 {
		o, done := *opt, opt.OnDone
		var end error
		then := r.later(func() { done(end) })
		o.OnDone = func(err error) { end = err; then() }
		opt = &o
	}
	if o := r.ownerRoot(); o != nil {
		return o.Go(ctx, fn, opt)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	t := &Task{root: r, done: make(chan struct{}), prog: TaskProgress{Fraction: -1}}
	if opt != nil {
		t.opt = *opt
		t.name = opt.Name
	}
	t.latest = t.prog
	ctx, t.cancel = context.WithCancel(ctx)
	if w, ok := r.host.(*window.Window); ok && w.Closed() || r.tasksOff {
		t.cancel()
	}
	r.tasks = append(r.tasks, t)
	go t.run(ctx, fn)
	return t
}

func (t *Task) run(ctx context.Context, fn TaskFunc) {
	var err error
	defer func() {
		t.cancel() // release the context's resources
		t.mu.Lock()
		t.returned = true
		t.mu.Unlock()
		// Queue the end before Done reports it: a caller that waits on
		// Done and then runs a frame must find finish already posted.
		t.root.Post(func() { t.finish(err) })
		close(t.done)
	}()
	err = fn(ctx, t.report)
}

// report records p and, when no delivery is pending, posts one. It runs
// on any goroutine.
func (t *Task) report(p TaskProgress) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.returned {
		return
	}
	if p.Fraction > 1 {
		p.Fraction = 1
	} else if p.Fraction < 0 || p.Fraction != p.Fraction { // NaN is unknown too
		p.Fraction = -1
	}
	t.latest = p
	if !t.fresh {
		t.fresh = true
		// Posted under mu, so it is queued before finish's post.
		t.root.Post(t.deliver)
	}
}

// deliver hands the latest report to the UI (UI goroutine).
func (t *Task) deliver() {
	t.mu.Lock()
	p, fresh := t.latest, t.fresh
	t.fresh = false
	t.mu.Unlock()
	if !fresh || t.finished {
		return
	}
	t.prog = p
	if t.opt.OnProgress != nil {
		t.opt.OnProgress(p)
	}
	t.notify()
}

// finish runs on the UI goroutine once fn has returned.
func (t *Task) finish(err error) {
	t.deliver() // a report made from another goroutine as fn returned
	t.finished, t.err = true, err
	r := t.root
	for i, x := range r.tasks {
		if x == t {
			r.tasks = append(r.tasks[:i:i], r.tasks[i+1:]...)
			break
		}
	}
	if t.opt.OnDone != nil {
		t.opt.OnDone(err)
	}
	t.notify()
}

func (t *Task) notify() {
	for _, v := range append([]*TaskView(nil), t.views...) {
		v.update()
	}
}

// Cancel asks the task to stop: it cancels the context its TaskFunc
// got. It may be called from any goroutine, more than once, and after
// the task has finished.
func (t *Task) Cancel() { t.cancel() }

// Done returns a channel that is closed once the TaskFunc has returned and
// the task's end is queued for the UI goroutine (the next frame runs it).
// It may be used from any goroutine; OnDone runs later, on the UI
// goroutine.
func (t *Task) Done() <-chan struct{} { return t.done }

// Name returns TaskOptions.Name.
func (t *Task) Name() string { return t.name }

// Progress returns the latest report delivered to the UI goroutine;
// before any, a Fraction of -1 and no Status.
func (t *Task) Progress() TaskProgress { return t.prog }

// Finished reports whether the task's end has been delivered to the UI
// goroutine (after OnDone was called).
func (t *Task) Finished() bool { return t.finished }

// Err returns the TaskFunc's error once Finished, else nil.
func (t *Task) Err() error { return t.err }

// Tasks returns the Root's tasks that have not finished, oldest first:
// for asking before quitting while work is running. The slice is a
// copy.
func (r *Root) Tasks() []*Task { return append([]*Task(nil), r.tasks...) }

// cancelTasks cancels every running task and every task started later;
// called when the Root's window closes.
func (r *Root) cancelTasks() {
	r.tasksOff = true
	r.cancelRunning()
}

// cancelRunning cancels every running task, but not tasks started
// later; called when Run or RunWith returns, which may run again.
func (r *Root) cancelRunning() {
	for _, t := range r.tasks {
		t.cancel()
	}
}

// LatestTask runs requests of which only the newest matters, such as a
// search as the user types, a preview of the selected file or the listing
// of a folder. Each Go cancels the request before it, whose callbacks are
// then never called, even when its TaskFunc had already returned: an old
// result cannot replace a newer one.
//
//	var search widget.LatestTask // one for each kind of request
//	field.OnSearch = func(query string) {
//		var found []string // this request's own
//		search.Go(ctx, root, func(ctx context.Context, _ func(widget.TaskProgress)) (err error) {
//			found, err = find(ctx, query)
//			return err
//		}, &widget.TaskOptions{OnDone: func(err error) {
//			show(found, err)
//		}})
//	}
//
// A widget that owns a LatestTask calls Cancel in its Detached method
// (Detacher), so that nothing arrives for a widget that is gone. When the
// window closes, its Root cancels the request as it does every Task.
//
// The zero LatestTask is ready to use. Use it on the UI goroutine, and do
// not copy it after its first Go.
//
// Experimental: new in 1.4.
type LatestTask struct {
	current *Task // nil once it has finished or was cancelled here
}

// Go cancels the request before, if it is still running, and starts fn with
// r.Go, which says what ctx, fn and opt are. It does not wait for the old
// TaskFunc to return, so the two may run side by side for a moment: give
// each request variables of its own for its results, and read them in
// OnDone.
//
// The returned Task is for a TaskView or to wait on. Its own Cancel, as a
// TaskView's Cancel button calls it, stops the work but still calls OnDone,
// with the error, unless a newer request has taken its place.
func (l *LatestTask) Go(ctx context.Context, r *Root, fn TaskFunc, opt *TaskOptions) *Task {
	l.Cancel()
	var o TaskOptions
	if opt != nil {
		o = *opt
	}
	// The callbacks run on the UI goroutine, as this does, so t is set by then.
	var t *Task
	if progress := o.OnProgress; progress != nil {
		o.OnProgress = func(p TaskProgress) {
			if l.current == t {
				progress(p)
			}
		}
	}
	done := o.OnDone
	o.OnDone = func(err error) {
		if l.current != t {
			return
		}
		l.current = nil // first: done may start the next request
		if done != nil {
			done(err)
		}
	}
	t = r.Go(ctx, fn, &o)
	l.current = t
	return t
}

// Cancel cancels the running request, if there is one, without starting
// another. None of its callbacks is called any more, so a "Searching…" the
// app shows is the app's to take away.
func (l *LatestTask) Cancel() {
	if l.current != nil {
		l.current.Cancel()
		l.current = nil
	}
}

// TaskView shows background tasks: a label, a progress bar and a Cancel
// button in a row, for a status bar, a dialog or a panel. With one task
// it shows that task's status and progress; with several it shows how
// many are running and their combined progress (the mean, finished
// tasks counting as done, and indeterminate while any task cannot
// tell), and Cancel cancels them all. A finished task stays counted
// until every task shown has finished; then the view lets them go and
// is idle again.
//
// While idle it hides itself, unless ShowIdle is set; it then shows
// IdleText and an empty bar, with Cancel disabled. The view sets its
// Hidden only when it turns idle or busy (and when it finds ShowIdle
// changed while idle), never on a mere progress report, so an app may
// hide or show it itself in between: a view the app hid stays hidden
// until its next change between idle and busy.
//
// Make one with NewTaskView; the zero TaskView is not usable. Use it on
// the UI goroutine.
type TaskView struct {
	Flex
	// ShowIdle keeps the view shown while it has no task. Set it before
	// NewTaskView; a later change takes effect at the view's next
	// update (Add, Remove, or a task's report or end), or at once with
	// SetHidden.
	ShowIdle bool
	// IdleText is the label while idle (with ShowIdle).
	IdleText string
	// Text, if set, makes the label while several tasks run, from the
	// running ones; nil means "3 tasks". It is not called for one task.
	Text func(running []*Task) string

	label      *Label
	bar        *ProgressBar
	cancel     *Button
	cancelText string // the label stringsChanged last gave cancel
	tasks      []*Task

	// The state Hidden was last set for, so update changes it only on a
	// transition.
	synced   bool
	wasIdle  bool
	wasShown bool // ShowIdle then
}

// NewTaskView returns a view showing tasks (none is fine; add them with
// Add).
func NewTaskView(tasks ...*Task) *TaskView {
	v := &TaskView{}
	v.label = NewLabel("")
	v.label.Grow = 1
	v.bar = NewProgressBar(0)
	v.cancel = NewButton(englishStrings.Cancel, v.Cancel)
	v.cancelText = englishStrings.Cancel
	v.cancel.Kind = ButtonFlat
	v.Axis, v.Gap, v.Align = Horizontal, -1, AlignCenter
	v.SetChildren(v.label, v.bar, v.cancel)
	v.Add(tasks...)
	v.update()
	return v
}

// Add starts showing tasks. A task already shown, or already finished,
// is skipped.
func (v *TaskView) Add(tasks ...*Task) {
	for _, t := range tasks {
		if t == nil || t.finished || v.has(t) {
			continue
		}
		v.tasks = append(v.tasks, t)
		t.views = append(t.views, v)
	}
	v.update()
}

// Remove stops showing t, without cancelling it.
func (v *TaskView) Remove(t *Task) {
	for i, x := range v.tasks {
		if x == t {
			v.tasks = append(v.tasks[:i:i], v.tasks[i+1:]...)
			t.unwatch(v)
			v.update()
			return
		}
	}
}

func (t *Task) unwatch(v *TaskView) {
	for i, x := range t.views {
		if x == v {
			t.views = append(t.views[:i:i], t.views[i+1:]...)
			return
		}
	}
}

func (v *TaskView) has(t *Task) bool {
	for _, x := range v.tasks {
		if x == t {
			return true
		}
	}
	return false
}

// Tasks returns the tasks shown, finished ones included until all have
// finished. The slice is a copy.
func (v *TaskView) Tasks() []*Task { return append([]*Task(nil), v.tasks...) }

// stringsChanged labels the Cancel button from the Root's Strings,
// unless the app has changed its text (CancelButton), and shows the
// status again, since "3 tasks" comes from them too.
func (v *TaskView) stringsChanged() {
	if s := stringsOf(v).Cancel; v.cancel.Text() == v.cancelText && s != v.cancelText {
		v.cancel.SetText(s)
		v.cancelText = s
	}
	p := v.Progress()
	v.label.SetText(p.Status)
	v.bar.SetLabel(p.Status)
}

// Cancel cancels every running task shown; the Cancel button calls it.
func (v *TaskView) Cancel() {
	for _, t := range v.tasks {
		t.Cancel()
	}
}

// Label returns the view's label, to restyle it.
func (v *TaskView) Label() *Label { return v.label }

// Bar returns the view's progress bar.
func (v *TaskView) Bar() *ProgressBar { return v.bar }

// CancelButton returns the view's Cancel button, to relabel or hide it.
func (v *TaskView) CancelButton() *Button { return v.cancel }

// Progress returns the combined progress the view shows: the fraction
// (-1 when indeterminate, 0 when idle) and the label text.
func (v *TaskView) Progress() TaskProgress {
	var running []*Task
	for _, t := range v.tasks {
		if !t.finished {
			running = append(running, t)
		}
	}
	if len(running) == 0 {
		return TaskProgress{Status: v.IdleText}
	}
	sum := 0.0
	for _, t := range v.tasks {
		f := 1.0
		if !t.finished {
			f = t.prog.Fraction
		}
		if f < 0 {
			sum = -1
			break
		}
		sum += f
	}
	if sum >= 0 {
		sum /= float64(len(v.tasks))
	}
	p := TaskProgress{Fraction: sum}
	switch {
	case len(running) == 1:
		p.Status = running[0].prog.Status
		if p.Status == "" {
			p.Status = running[0].name
		}
	case v.Text != nil:
		p.Status = v.Text(running)
	default:
		p.Status = formatString(v, func(s *Strings) string { return s.TasksRunning }, message.Args{"count": len(running)})
	}
	return p
}

// update shows the tasks' state, and lets them go once all finished.
func (v *TaskView) update() {
	idle := true
	for _, t := range v.tasks {
		if !t.finished {
			idle = false
			break
		}
	}
	if idle {
		for _, t := range v.tasks {
			t.unwatch(v)
		}
		v.tasks = nil
	}
	p := v.Progress()
	v.label.SetText(p.Status)
	v.bar.SetValue(p.Fraction)
	v.cancel.SetDisabled(idle)
	v.bar.SetLabel(p.Status)
	if !v.synced || idle != v.wasIdle || idle && v.ShowIdle != v.wasShown {
		v.SetHidden(idle && !v.ShowIdle)
		v.synced, v.wasIdle, v.wasShown = true, idle, v.ShowIdle
	}
	v.accessChanged()
}

// Access describes the view as a group named by its label; the bar
// inside is named the same.
func (v *TaskView) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = v.label.Text()
}
