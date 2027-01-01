package widget

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// closingHost is a test host with a Close method, like a window.
type closingHost struct {
	*testHost
	closed bool
}

func (h *closingHost) Close() { h.closed = true }

// noLeak fails t if the goroutine count does not come back to what it
// was when noLeak was called, within a few seconds.
func noLeak(t *testing.T) func() {
	t.Helper()
	before := runtime.NumGoroutine()
	return func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for runtime.NumGoroutine() > before {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<16)
				t.Fatalf("goroutines: %d before, %d after\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// frameUntil runs frames until t has finished.
func frameUntil(tb testing.TB, r *Root, t *Task) {
	tb.Helper()
	select {
	case <-t.Done():
	case <-time.After(10 * time.Second):
		tb.Fatal("task did not return")
	}
	r.Frame()
	if !t.Finished() {
		tb.Fatal("task not finished after a frame")
	}
}

func TestTaskProgressAndDone(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	step := make(chan struct{})
	var got []TaskProgress
	var doneErr error
	dones := 0
	task := r.Go(context.Background(), func(ctx context.Context, report func(TaskProgress)) error {
		report(TaskProgress{Fraction: 0.25, Status: "a"})
		report(TaskProgress{Fraction: 0.5, Status: "b"}) // merged with a
		step <- struct{}{}
		<-step
		report(TaskProgress{Fraction: 2, Status: "c"}) // clamped
		return errors.New("boom")
	}, &TaskOptions{
		Name:       "job",
		OnProgress: func(p TaskProgress) { got = append(got, p) },
		OnDone: func(err error) {
			dones++
			doneErr = err
		},
	})
	if p := task.Progress(); p.Fraction != -1 || task.Name() != "job" {
		t.Fatalf("initial %+v %q", p, task.Name())
	}
	if len(r.Tasks()) != 1 {
		t.Fatal("Tasks")
	}
	<-step
	r.Frame()
	if len(got) != 1 || got[0] != (TaskProgress{0.5, "b"}) || task.Progress() != got[0] {
		t.Fatalf("progress %+v", got)
	}
	r.Frame() // nothing new
	if len(got) != 1 {
		t.Fatalf("progress delivered twice: %+v", got)
	}
	step <- struct{}{}
	frameUntil(t, r, task)
	if len(got) != 2 || got[1] != (TaskProgress{1, "c"}) {
		t.Fatalf("progress %+v", got)
	}
	if dones != 1 || doneErr == nil || doneErr.Error() != "boom" || task.Err() != doneErr {
		t.Fatalf("done %d %v", dones, doneErr)
	}
	if len(r.Tasks()) != 0 {
		t.Fatal("finished task still listed")
	}
	r.Frame()
	if dones != 1 {
		t.Fatal("OnDone twice")
	}
}

func TestTaskCancel(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	started := make(chan struct{})
	var doneErr error
	task := r.Go(nil, func(ctx context.Context, report func(TaskProgress)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, &TaskOptions{OnDone: func(err error) { doneErr = err }})
	<-started
	go task.Cancel() // from any goroutine
	frameUntil(t, r, task)
	if !errors.Is(doneErr, context.Canceled) {
		t.Fatalf("err %v", doneErr)
	}
	task.Cancel() // after the end: harmless
}

func TestTaskParentContext(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	ctx, cancel := context.WithCancel(context.Background())
	task := r.Go(ctx, func(ctx context.Context, _ func(TaskProgress)) error {
		<-ctx.Done()
		return ctx.Err()
	}, nil)
	cancel()
	frameUntil(t, r, task)
	if !errors.Is(task.Err(), context.Canceled) {
		t.Fatal(task.Err())
	}
}

func TestTaskCancelledOnClose(t *testing.T) {
	defer noLeak(t)()
	h := &closingHost{testHost: newTestHost(300, 100)}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	run := func() *Task {
		return r.Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error {
			<-ctx.Done()
			return ctx.Err()
		}, nil)
	}
	a, b := run(), run()
	r.Close()
	if !h.closed {
		t.Fatal("host not closed")
	}
	for _, task := range []*Task{a, b} {
		select {
		case <-task.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("task not cancelled by Close")
		}
	}
	c := run() // started after the close: cancelled at once
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("task started after Close not cancelled")
	}
}

func TestTaskReportAfterReturn(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	var rep func(TaskProgress)
	n := 0
	task := r.Go(context.Background(), func(ctx context.Context, report func(TaskProgress)) error {
		rep = report
		return nil
	}, &TaskOptions{OnProgress: func(TaskProgress) { n++ }})
	frameUntil(t, r, task)
	rep(TaskProgress{Fraction: 0.5})
	r.Frame()
	if n != 0 || task.Progress().Fraction != -1 {
		t.Fatalf("late report delivered: %d %+v", n, task.Progress())
	}
}

// Many goroutines report at once while the UI goroutine draws frames;
// run with -race.
func TestTaskConcurrentReports(t *testing.T) {
	defer noLeak(t)()
	view := NewTaskView()
	r, _ := newTestRoot(t, 400, 100, view)
	var last TaskProgress
	task := r.Go(context.Background(), func(ctx context.Context, report func(TaskProgress)) error {
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range 200 {
					report(TaskProgress{Fraction: float64(i) / 200, Status: string(rune('a' + g))})
				}
			}()
		}
		wg.Wait()
		report(TaskProgress{Fraction: 1, Status: "end"})
		return nil
	}, &TaskOptions{OnProgress: func(p TaskProgress) { last = p }})
	view.Add(task)
	for {
		r.Frame()
		select {
		case <-task.Done():
			r.Frame()
			if last.Status != "end" || !task.Finished() {
				t.Fatalf("last %+v", last)
			}
			if !view.Hidden() || len(view.Tasks()) != 0 {
				t.Fatal("view not idle after the task")
			}
			return
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestTaskViewAggregate(t *testing.T) {
	defer noLeak(t)()
	view := NewTaskView()
	r, _ := newTestRoot(t, 400, 100, Column(view))
	if !view.Hidden() || !view.CancelButton().Disabled() {
		t.Fatal("idle view shown")
	}
	type ctl struct {
		rep  chan TaskProgress
		stop chan error
	}
	start := func(name string) (*Task, ctl) {
		c := ctl{make(chan TaskProgress), make(chan error)}
		task := r.Go(context.Background(), func(ctx context.Context, report func(TaskProgress)) error {
			for {
				select {
				case p := <-c.rep:
					report(p)
					c.rep <- p // acknowledge
				case err := <-c.stop:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}, &TaskOptions{Name: name})
		return task, c
	}
	send := func(c ctl, p TaskProgress) { c.rep <- p; <-c.rep }
	a, ca := start("alpha")
	b, cb := start("beta")
	view.Add(a)
	view.Add(a) // twice: once
	if view.Hidden() || len(view.Tasks()) != 1 {
		t.Fatal("view with a task hidden")
	}
	if p := view.Progress(); p.Status != "alpha" || p.Fraction != -1 {
		t.Fatalf("one task %+v", p)
	}
	send(ca, TaskProgress{Fraction: 0.5, Status: "half"})
	r.Frame()
	if p := view.Progress(); p != (TaskProgress{0.5, "half"}) || view.Label().Text() != "half" || view.Bar().Value() != 0.5 {
		t.Fatalf("one task %+v", p)
	}
	view.Add(b)
	if p := view.Progress(); p.Fraction != -1 || p.Status != "2 tasks" {
		t.Fatalf("two tasks %+v", p)
	}
	send(cb, TaskProgress{Fraction: 0.1})
	r.Frame()
	if p := view.Progress(); p.Fraction != 0.3 || view.Label().Text() != "2 tasks" {
		t.Fatalf("two tasks %+v, label %q", p, view.Label().Text())
	}
	// The status follows a change of locale at once.
	de, _ := locale.Parse("de")
	r.SetLocale(de)
	if got := view.Label().Text(); got != "2 Aufgaben" {
		t.Errorf("German status %q", got)
	}
	en, _ := locale.Parse("en")
	r.SetLocale(en)
	view.Text = func(running []*Task) string {
		var s []string
		for _, t := range running {
			s = append(s, t.Name())
		}
		return strings.Join(s, ", ")
	}
	if p := view.Progress(); p.Status != "alpha, beta" {
		t.Fatalf("Text %+v", p)
	}
	ca.stop <- nil
	frameUntil(t, r, a)
	// a counts as done until b ends; b is the only one running.
	if p := view.Progress(); p.Fraction != 0.55 || p.Status != "beta" || len(view.Tasks()) != 2 {
		t.Fatalf("one of two done %+v", p)
	}
	view.Cancel()
	frameUntil(t, r, b)
	if !errors.Is(b.Err(), context.Canceled) {
		t.Fatal(b.Err())
	}
	if !view.Hidden() || len(view.Tasks()) != 0 || len(a.views) != 0 || len(b.views) != 0 {
		t.Fatal("view not idle")
	}
	view.Add(a) // finished: skipped
	if len(view.Tasks()) != 0 {
		t.Fatal("finished task added")
	}
	view.ShowIdle, view.IdleText = true, "Ready"
	view.update()
	if view.Hidden() || view.Label().Text() != "Ready" {
		t.Fatal("ShowIdle")
	}
}

func TestTaskViewCancelButtonAndRemove(t *testing.T) {
	defer noLeak(t)()
	view := NewTaskView()
	r, _ := newTestRoot(t, 400, 100, Column(view))
	wait := func(ctx context.Context, _ func(TaskProgress)) error { <-ctx.Done(); return ctx.Err() }
	a := r.Go(context.Background(), wait, nil)
	b := r.Go(context.Background(), wait, nil)
	view.Add(a, b)
	view.Remove(b)
	if len(view.Tasks()) != 1 || len(b.views) != 0 {
		t.Fatal("Remove")
	}
	r.Frame()
	r.Layout()
	btn := view.CancelButton()
	btn.OnClick()
	frameUntil(t, r, a)
	select {
	case <-b.Done():
		t.Fatal("removed task cancelled")
	default:
	}
	b.Cancel()
	frameUntil(t, r, b)
}

// TestRunCancelsTasks checks that a run ends no matter how with every
// task of its roots cancelled and returned, and that a later run still
// starts tasks normally.
func TestRunCancelsTasks(t *testing.T) {
	for _, viaCtx := range []bool{true, false} {
		check := noLeak(t)
		app := newFakeApp()
		r, _ := newTestRoot(t, 50, 50, NewLabel("x"))
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		var task *Task
		opt := &RunOptions{NoAccess: true, OnTick: func() {
			if task != nil {
				return
			}
			task = r.Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}, nil)
			<-started
			if viaCtx {
				cancel()
			} else {
				app.stop()
			}
			app.Post(wakeEvent{})
		}}
		app.Post(wakeEvent{})
		err := runLoop(ctx, app, opt, []*Root{r})
		if viaCtx && !errors.Is(err, context.Canceled) || !viaCtx && err != nil {
			t.Fatalf("viaCtx %v: runLoop = %v", viaCtx, err)
		}
		select {
		case <-task.Done():
		case <-time.After(10 * time.Second):
			t.Fatalf("viaCtx %v: task not cancelled when the run ended", viaCtx)
		}
		cancel()
		check()
		// A task started after the run is not cancelled at once.
		later := r.Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
				return nil
			}
		}, nil)
		frameUntil(t, r, later)
		if later.Err() != nil {
			t.Fatalf("viaCtx %v: task after the run: %v", viaCtx, later.Err())
		}
	}
}

// TestTaskViewKeepsAppHidden checks that progress does not undo an
// app's own SetHidden; only idle/busy changes set Hidden.
func TestTaskViewKeepsAppHidden(t *testing.T) {
	defer noLeak(t)()
	view := NewTaskView()
	r, _ := newTestRoot(t, 400, 100, Column(view))
	rep := make(chan TaskProgress)
	task := r.Go(context.Background(), func(ctx context.Context, report func(TaskProgress)) error {
		for {
			select {
			case p := <-rep:
				report(p)
				rep <- p
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}, nil)
	view.Add(task)
	if view.Hidden() {
		t.Fatal("busy view hidden")
	}
	view.SetHidden(true) // the app hides it
	rep <- TaskProgress{Fraction: 0.5}
	<-rep
	r.Frame()
	if !view.Hidden() || view.Bar().Value() != 0.5 {
		t.Fatalf("progress: hidden %v, value %v", view.Hidden(), view.Bar().Value())
	}
	task.Cancel()
	frameUntil(t, r, task)
	if !view.Hidden() {
		t.Fatal("idle view shown")
	}
	view.SetHidden(false) // the app shows it while idle
	view.update()
	if view.Hidden() {
		t.Fatal("idle update hid the app's shown view")
	}
	view.ShowIdle = true
	view.SetHidden(true)
	view.update() // ShowIdle changed while idle: applied
	if view.Hidden() {
		t.Fatal("ShowIdle not applied")
	}
}

// latestLog records the callbacks of the requests of a LatestTask.
type latestLog struct{ calls []string }

func (l *latestLog) options(name string) *TaskOptions {
	return &TaskOptions{
		Name:       name,
		OnProgress: func(p TaskProgress) { l.calls = append(l.calls, name+" "+p.Status) },
		OnDone:     func(err error) { l.calls = append(l.calls, fmt.Sprint(name, " done ", err)) },
	}
}

func (l *latestLog) check(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(l.calls, want) {
		t.Fatalf("callbacks %q, want %q", l.calls, want)
	}
	l.calls = nil
}

func reportAndReturn(_ context.Context, report func(TaskProgress)) error {
	report(TaskProgress{Status: "half"})
	return nil
}

func untilCancelled(ctx context.Context, report func(TaskProgress)) error {
	report(TaskProgress{Status: "half"})
	<-ctx.Done()
	return ctx.Err()
}

// A request that had returned before the next one started, its progress and
// end already queued, calls nothing; nor does one that is still running.
func TestLatestTaskNewest(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	var l LatestTask
	var log latestLog
	returned := l.Go(context.Background(), r, reportAndReturn, log.options("a"))
	<-returned.Done()
	running := l.Go(context.Background(), r, untilCancelled, log.options("b"))
	last := l.Go(nil, r, reportAndReturn, log.options("c"))
	<-running.Done() // Go cancelled it
	frameUntil(t, r, last)
	log.check(t, "c half", "c done <nil>")
	if !returned.Finished() || !running.Finished() || running.Err() != context.Canceled {
		t.Fatalf("the replaced tasks: finished %v %v, %v", returned.Finished(), running.Finished(), running.Err())
	}
	if l.current != nil {
		t.Fatal("the finished task is still held")
	}

	// Options are optional, and not changed.
	o := log.options("d")
	o.OnDone = nil
	frameUntil(t, r, l.Go(nil, r, reportAndReturn, o))
	if o.OnDone != nil {
		t.Fatal("Go changed the caller's options")
	}
	log.check(t, "d half")
	frameUntil(t, r, l.Go(nil, r, reportAndReturn, nil))
}

// Cancel silences a request; the Task's own Cancel, as a TaskView's button
// calls it, reports its end.
func TestLatestTaskCancel(t *testing.T) {
	defer noLeak(t)()
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	var l LatestTask
	var log latestLog
	l.Cancel() // nothing runs
	task := l.Go(nil, r, untilCancelled, log.options("a"))
	l.Cancel()
	l.Cancel()
	frameUntil(t, r, task)
	log.check(t)

	task = l.Go(nil, r, untilCancelled, log.options("b"))
	task.Cancel()
	frameUntil(t, r, task)
	log.check(t, "b half", "b done context canceled")
}

// OnDone can start the next request.
func TestLatestTaskGoInOnDone(t *testing.T) {
	r, _ := newTestRoot(t, 300, 100, NewLabel("x"))
	var l LatestTask
	var log latestLog
	var second *Task
	first := l.Go(nil, r, reportAndReturn, &TaskOptions{OnDone: func(error) {
		second = l.Go(nil, r, reportAndReturn, log.options("second"))
	}})
	frameUntil(t, r, first)
	frameUntil(t, r, second)
	log.check(t, "second half", "second done <nil>")
}

// latestWidget is a widget that owns a LatestTask, as its docs say to.
type latestWidget struct {
	Label
	task LatestTask
}

func (w *latestWidget) Detached() { w.task.Cancel() }

func TestLatestTaskDetached(t *testing.T) {
	defer noLeak(t)()
	w := &latestWidget{}
	r, _ := newTestRoot(t, 300, 100, w)
	var log latestLog
	task := w.task.Go(nil, r, untilCancelled, log.options("a"))
	r.SetContent(NewLabel("other"))
	frameUntil(t, r, task)
	log.check(t)
}

// The window closing cancels the request through its Root, as any Task.
func TestLatestTaskRootClose(t *testing.T) {
	defer noLeak(t)()
	r := NewRoot(&closingHost{testHost: newTestHost(300, 100)}, testTheme(t, Light))
	r.SetContent(NewLabel("x"))
	var l LatestTask
	task := l.Go(nil, r, untilCancelled, nil)
	r.Close()
	select {
	case <-task.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("closing the window did not cancel the request")
	}
}
