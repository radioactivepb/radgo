package undo

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
)

// list is a test document.
type list struct{ v []int }

// appendCmd appends x; it can be told to fail.
type appendCmd struct {
	l                *list
	x                int
	size             int64
	extra            int64 // added to size while undone
	failDo, failUndo bool
	mergeable        bool
	merged           []int
	undone           bool
	hook             func() // called by Do, if set
}

func (c *appendCmd) Label() string { return fmt.Sprintf("Add %d", c.x) }

func (c *appendCmd) Size() int64 {
	if c.undone {
		return c.size + c.extra
	}
	return c.size
}

func (c *appendCmd) Do() error {
	if c.failDo {
		return errors.New("do failed")
	}
	if c.hook != nil {
		c.hook()
	}
	c.l.v = append(c.l.v, c.x)
	c.l.v = append(c.l.v, c.merged...)
	c.undone = false
	return nil
}

func (c *appendCmd) Undo() error {
	if c.failUndo {
		return errors.New("undo failed")
	}
	c.l.v = c.l.v[:len(c.l.v)-1-len(c.merged)]
	c.undone = true
	return nil
}

func (c *appendCmd) Merge(next Command) bool {
	n, ok := next.(*appendCmd)
	if !c.mergeable || !ok || !n.mergeable {
		return false
	}
	c.merged = append(c.merged, n.x)
	c.size += n.size
	c.extra += n.extra
	return true
}

func add(l *list, x int) *appendCmd { return &appendCmd{l: l, x: x} }

func want(t *testing.T, l *list, v ...int) {
	t.Helper()
	if !slices.Equal(l.v, v) {
		t.Fatalf("document = %v, want %v", l.v, v)
	}
}

func TestDoUndoRedo(t *testing.T) {
	l := &list{}
	s := New(nil)
	if s.CanUndo() || s.CanRedo() || !s.IsClean() || s.UndoLabel() != "" || s.RedoLabel() != "" {
		t.Fatal("new stack not empty and clean")
	}
	if err := s.Undo(); !errors.Is(err, ErrEmpty) {
		t.Fatalf("Undo on empty = %v", err)
	}
	if err := s.Redo(); !errors.Is(err, ErrEmpty) {
		t.Fatalf("Redo on empty = %v", err)
	}
	s.Do(add(l, 1))
	s.Do(add(l, 2))
	want(t, l, 1, 2)
	if s.UndoLabel() != "Add 2" || s.IsClean() {
		t.Fatalf("label %q clean %v", s.UndoLabel(), s.IsClean())
	}
	s.Undo()
	want(t, l, 1)
	if s.RedoLabel() != "Add 2" || s.UndoLabel() != "Add 1" {
		t.Fatal("labels after undo")
	}
	s.Undo()
	want(t, l)
	if !s.IsClean() {
		t.Fatal("back at start should be clean")
	}
	s.Redo()
	s.Redo()
	want(t, l, 1, 2)
	s.Undo()
	s.Do(add(l, 3)) // drops redo
	want(t, l, 1, 3)
	if s.CanRedo() {
		t.Fatal("redo kept after new command")
	}
}

func TestDoFailureNotRecorded(t *testing.T) {
	l := &list{}
	s := New(nil)
	c := add(l, 1)
	c.failDo = true
	if err := s.Do(c); err == nil || s.CanUndo() {
		t.Fatal("failed Do was recorded")
	}
	if err := s.Do(nil); err == nil {
		t.Fatal("nil command accepted")
	}
	if err := s.Push(nil); err == nil {
		t.Fatal("nil command accepted by Push")
	}
}

func TestPush(t *testing.T) {
	l := &list{v: []int{7}} // already applied
	s := New(nil)
	s.Push(add(l, 7))
	want(t, l, 7)
	s.Undo()
	want(t, l)
}

func TestUndoFailureKeepsStep(t *testing.T) {
	l := &list{}
	s := New(nil)
	c := add(l, 1)
	s.Do(c)
	c.failUndo = true
	if err := s.Undo(); err == nil {
		t.Fatal("no error")
	}
	if !s.CanUndo() || s.CanRedo() {
		t.Fatal("step moved after failed undo")
	}
	c.failUndo = false
	s.Undo()
	c.failDo = true
	if err := s.Redo(); err == nil || !s.CanRedo() || s.CanUndo() {
		t.Fatal("step moved after failed redo")
	}
}

func TestMerge(t *testing.T) {
	l := &list{}
	s := New(nil)
	for i := 1; i <= 3; i++ {
		c := add(l, i)
		c.mergeable = true
		s.Do(c)
	}
	want(t, l, 1, 2, 3)
	s.Undo()
	want(t, l)
	if s.CanUndo() {
		t.Fatal("merged run is more than one step")
	}
	s.Redo()
	want(t, l, 1, 2, 3)

	// Undo, BreakMerge and SetClean end a run.
	m := func(x int) *appendCmd { c := add(l, x); c.mergeable = true; return c }
	l.v = nil
	s = New(nil)
	s.Do(m(1))
	s.BreakMerge()
	s.Do(m(2))
	s.SetClean()
	s.Do(m(3))
	s.Do(m(4))
	s.Undo()
	want(t, l, 1, 2)
	if !s.IsClean() {
		t.Fatal("not clean at save point")
	}
	s.Do(m(5))
	s.Undo()
	want(t, l, 1, 2)
	s.Undo()
	want(t, l, 1)
	s.Redo()
	s.Do(m(6)) // after a redo: must not merge into 2
	s.Undo()
	want(t, l, 1, 2)
}

func TestGroup(t *testing.T) {
	l := &list{}
	s := New(nil)
	s.Do(add(l, 0))
	s.BeginGroup("Batch")
	s.Do(add(l, 1))
	s.BeginGroup("inner")
	s.Do(add(l, 2))
	s.EndGroup()
	if s.CanUndo() || s.UndoLabel() != "" {
		t.Fatal("CanUndo inside group")
	}
	if err := s.Undo(); !errors.Is(err, ErrGroupOpen) {
		t.Fatalf("Undo in group = %v", err)
	}
	if err := s.Redo(); !errors.Is(err, ErrGroupOpen) {
		t.Fatalf("Redo in group = %v", err)
	}
	s.Do(add(l, 3))
	s.EndGroup()
	want(t, l, 0, 1, 2, 3)
	if s.UndoLabel() != "Batch" {
		t.Fatalf("label %q", s.UndoLabel())
	}
	s.Undo()
	want(t, l, 0)
	s.Redo()
	want(t, l, 0, 1, 2, 3)

	// Empty label takes the first command's; empty groups record nothing.
	s.BeginGroup("")
	s.Do(add(l, 4))
	s.EndGroup()
	if s.UndoLabel() != "Add 4" {
		t.Fatalf("label %q", s.UndoLabel())
	}
	s.BeginGroup("empty")
	s.EndGroup()
	if s.UndoLabel() != "Add 4" {
		t.Fatal("empty group recorded")
	}
}

func TestGroupMerge(t *testing.T) {
	l := &list{}
	s := New(nil)
	m := func(x int) *appendCmd { c := add(l, x); c.mergeable = true; return c }
	s.Do(m(1))
	s.BeginGroup("G")
	s.Do(m(2)) // must not merge into the step before the group
	s.Do(m(3))
	s.EndGroup()
	s.Do(m(4)) // must not merge into the group
	s.Undo()
	want(t, l, 1, 2, 3)
	s.Undo()
	want(t, l, 1)
}

func TestGroupUndoRollback(t *testing.T) {
	l := &list{}
	s := New(nil)
	a, b, c := add(l, 1), add(l, 2), add(l, 3)
	s.BeginGroup("G")
	s.Do(a)
	s.Do(b)
	s.Do(c)
	s.EndGroup()
	a.failUndo = true
	if err := s.Undo(); err == nil || errors.Is(err, ErrHistoryLost) {
		t.Fatalf("Undo = %v", err)
	}
	want(t, l, 1, 2, 3) // rolled back
	if !s.CanUndo() {
		t.Fatal("history lost after rollback")
	}

	// Rollback fails too: the history is cleared.
	c.failDo = true
	if err := s.Undo(); !errors.Is(err, ErrHistoryLost) {
		t.Fatalf("Undo = %v, want ErrHistoryLost", err)
	}
	if s.CanUndo() || s.CanRedo() || s.IsClean() {
		t.Fatal("history kept after failed rollback")
	}
}

func TestGroupRedoRollback(t *testing.T) {
	l := &list{}
	s := New(nil)
	a, b := add(l, 1), add(l, 2)
	s.BeginGroup("G")
	s.Do(a)
	s.Do(b)
	s.EndGroup()
	s.Undo()
	b.failDo = true
	if err := s.Redo(); err == nil {
		t.Fatal("no error")
	}
	want(t, l)
	if !s.CanRedo() {
		t.Fatal("redo lost")
	}
	a.failUndo = true
	if err := s.Redo(); !errors.Is(err, ErrHistoryLost) || s.CanRedo() {
		t.Fatal("history kept after failed rollback")
	}
}

func TestAbortGroup(t *testing.T) {
	l := &list{}
	s := New(nil)
	if err := s.AbortGroup(); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("AbortGroup = %v", err)
	}
	s.Do(add(l, 0))
	s.SetClean()
	s.BeginGroup("G")
	s.Do(add(l, 1))
	s.Do(add(l, 2))
	if err := s.AbortGroup(); err != nil {
		t.Fatal(err)
	}
	want(t, l, 0)
	if !s.IsClean() || s.UndoLabel() != "Add 0" {
		t.Fatal("abort did not restore state")
	}
	if err := s.EndGroup(); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("EndGroup = %v", err)
	}

	s.BeginGroup("G")
	c := add(l, 1)
	s.Do(c)
	s.Do(add(l, 2))
	c.failUndo = true
	if err := s.AbortGroup(); !errors.Is(err, ErrHistoryLost) {
		t.Fatalf("AbortGroup = %v, want ErrHistoryLost", err)
	}
	want(t, l, 0, 1) // the rest was still undone
	if s.CanUndo() || s.IsClean() {
		t.Fatal("history kept after failed abort")
	}
}

func TestAbortNestedGroup(t *testing.T) {
	l := &list{}
	s := New(nil)
	m := func(x int) *appendCmd { c := add(l, x); c.mergeable = true; return c }
	s.BeginGroup("outer")
	s.Do(m(1))
	s.SetClean()
	s.BeginGroup("inner")
	s.Do(m(2)) // must not merge into 1, or the abort could not take it back
	s.Do(m(3))
	if err := s.AbortGroup(); err != nil {
		t.Fatal(err)
	}
	want(t, l, 1)
	if !s.IsClean() {
		t.Fatal("abort did not return to the mark in the outer group")
	}
	s.Do(m(4))
	if err := s.EndGroup(); err != nil {
		t.Fatal(err)
	}
	want(t, l, 1, 4)
	if s.IsClean() || s.UndoLabel() != "outer" {
		t.Fatalf("clean %v label %q", s.IsClean(), s.UndoLabel())
	}
	s.Undo()
	want(t, l)
	s.Redo()
	want(t, l, 1, 4)

	// A mark inside the aborted group is gone, also at the same count.
	s.BeginGroup("outer")
	s.BeginGroup("inner")
	s.Do(add(l, 5))
	s.SetClean()
	s.AbortGroup()
	s.Do(add(l, 6))
	if s.IsClean() {
		t.Fatal("clean at another state")
	}
	// A failed abort leaves the outer group open but empty.
	s.BeginGroup("inner")
	c := add(l, 7)
	s.Do(c)
	c.failUndo = true
	if err := s.AbortGroup(); !errors.Is(err, ErrHistoryLost) {
		t.Fatalf("AbortGroup = %v", err)
	}
	if err := s.EndGroup(); err != nil {
		t.Fatalf("EndGroup after a failed inner abort = %v", err)
	}
	if s.CanUndo() || s.IsClean() {
		t.Fatal("history kept after failed abort")
	}
}

// Aborting a group without commands changes nothing, so a saved state in
// the redo history stays reachable.
func TestAbortEmptyGroupKeepsClean(t *testing.T) {
	for _, saveInGroup := range []bool{false, true} {
		l := &list{}
		s := New(nil)
		s.BeginGroup("saved")
		s.Do(add(l, 1))
		if saveInGroup {
			s.SetClean()
		}
		s.EndGroup()
		if !saveInGroup {
			s.SetClean()
		}
		s.Undo()
		s.BeginGroup("G")
		s.AbortGroup()
		if err := s.Redo(); err != nil {
			t.Fatal(err)
		}
		if !s.IsClean() {
			t.Errorf("save in group %v: clean mark lost", saveInGroup)
		}
	}
}

func TestGroupFunc(t *testing.T) {
	l := &list{}
	s := New(nil)
	fail := errors.New("fail")
	err := s.Group("outer", func() error {
		s.Do(add(l, 1))
		if err := s.Group("inner", func() error {
			s.Do(add(l, 2))
			s.BeginGroup("left open")
			s.Do(add(l, 3))
			return fail
		}); err != fail {
			t.Errorf("inner Group = %v", err)
		}
		s.Do(add(l, 4))
		s.BeginGroup("left open")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want(t, l, 1, 4)
	if s.UndoLabel() != "outer" {
		t.Fatalf("label %q", s.UndoLabel())
	}
	s.Undo()
	want(t, l)

	// A panic aborts the group and goes on.
	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("recovered %v", r)
			}
		}()
		s.Group("G", func() error { s.Do(add(l, 1)); panic("boom") })
	}()
	want(t, l)
	if err := s.EndGroup(); !errors.Is(err, ErrNoGroup) {
		t.Fatal("group left open after a panic")
	}

	c := add(l, 1)
	c.failUndo = true
	err = s.Group("G", func() error { s.Do(c); return fail })
	if !errors.Is(err, fail) || !errors.Is(err, ErrHistoryLost) {
		t.Fatalf("Group = %v", err)
	}
}

// Clear keeps groups open, so that their EndGroup still matches.
func TestClearInGroup(t *testing.T) {
	l := &list{}
	s := New(nil)
	s.BeginGroup("a")
	s.Do(add(l, 1))
	s.BeginGroup("b")
	s.Do(add(l, 2))
	l.v = nil
	s.Clear()
	s.SetClean()
	s.Do(add(l, 3))
	if err := s.AbortGroup(); err != nil {
		t.Fatal(err)
	}
	want(t, l)
	if !s.IsClean() {
		t.Fatal("not clean")
	}
	s.Do(add(l, 4))
	if err := s.EndGroup(); err != nil {
		t.Fatal(err)
	}
	s.Undo()
	want(t, l)
	if s.CanUndo() || !s.IsClean() {
		t.Fatal("steps from before Clear kept")
	}
}

func TestClean(t *testing.T) {
	l := &list{}
	s := New(nil)
	s.Do(add(l, 1))
	s.Do(add(l, 2))
	s.SetClean()
	s.Undo()
	s.Undo()
	if s.IsClean() {
		t.Fatal("clean after undo")
	}
	s.Redo()
	s.Redo()
	if !s.IsClean() {
		t.Fatal("not clean after redo to save point")
	}
	s.Undo()
	s.Do(add(l, 3)) // the saved state leaves the history
	s.Undo()
	if s.IsClean() {
		t.Fatal("clean state unreachable but reported")
	}
	s.Clear()
	if s.IsClean() {
		t.Fatal("Clear made a modified document clean")
	}
	s.SetClean()
	s.Clear()
	if !s.IsClean() {
		t.Fatal("Clear made a clean document modified")
	}
}

func TestCleanInGroup(t *testing.T) {
	l := &list{}
	s := New(nil)
	s.BeginGroup("G")
	if !s.IsClean() {
		t.Fatal("empty group not clean")
	}
	s.Do(add(l, 1))
	if s.IsClean() {
		t.Fatal("clean after a change in a group")
	}
	s.SetClean()
	if !s.IsClean() {
		t.Fatal("SetClean in group")
	}
	s.EndGroup()
	if !s.IsClean() {
		t.Fatal("not clean after group end")
	}
	s.Undo()
	s.Redo()
	if !s.IsClean() {
		t.Fatal("not clean after redo")
	}

	s.BeginGroup("G")
	s.Do(add(l, 2))
	s.SetClean()
	s.Do(add(l, 3))
	if s.IsClean() {
		t.Fatal("clean after change past the mark")
	}
	s.EndGroup()
	s.Undo()
	if s.IsClean() {
		t.Fatal("mid-group mark is not reachable")
	}
}

func TestMaxSteps(t *testing.T) {
	l := &list{}
	s := New(&Options{MaxSteps: 2})
	s.Do(add(l, 1))
	s.Do(add(l, 2))
	s.Do(add(l, 3))
	s.Undo()
	s.Undo()
	if s.CanUndo() {
		t.Fatal("more than MaxSteps kept")
	}
	want(t, l, 1)
	if s.IsClean() {
		t.Fatal("clean mark trimmed away but reported")
	}

	s = New(nil)
	for i := 0; i < DefaultMaxSteps+5; i++ {
		s.Push(add(l, 0))
	}
	if len(s.undo) != DefaultMaxSteps {
		t.Fatalf("kept %d, want %d", len(s.undo), DefaultMaxSteps)
	}
	s = New(&Options{MaxSteps: -1})
	for i := 0; i < DefaultMaxSteps+5; i++ {
		s.Push(add(l, 0))
	}
	if len(s.undo) != DefaultMaxSteps+5 {
		t.Fatal("unlimited stack trimmed")
	}
}

func TestMaxBytes(t *testing.T) {
	l := &list{}
	s := New(&Options{MaxBytes: 10})
	sized := func(x int, n int64) *appendCmd { c := add(l, x); c.size = n; return c }
	s.Do(sized(1, 4))
	s.Do(sized(2, 4))
	s.Do(sized(3, 4)) // 12 > 10: drop 1
	if len(s.undo) != 2 || s.bytes != 8 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
	s.Do(sized(4, 100)) // newest always kept
	if len(s.undo) != 1 || s.bytes != 100 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
	s.Undo()
	if s.bytes != 100 {
		t.Fatal("redo bytes lost")
	}
	s.Do(sized(5, 1))
	if s.bytes != 1 {
		t.Fatalf("bytes %d after dropping redo", s.bytes)
	}

	// Merged commands are measured again.
	s = New(&Options{MaxBytes: 10})
	a := sized(1, 6)
	s.Do(a)
	b := sized(2, 3)
	b.mergeable = true
	a.mergeable = true
	s.Do(b) // a absorbs b: 9 bytes
	if s.bytes != 9 {
		t.Fatalf("bytes %d after merge", s.bytes)
	}
	// Groups count their commands.
	s.BeginGroup("G")
	s.Do(sized(3, 5))
	s.Do(sized(4, 5))
	s.EndGroup()
	if len(s.undo) != 1 || s.bytes != 10 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
}

// Sizes are asked again after Undo and Redo, and limits applied.
func TestSizeChanges(t *testing.T) {
	l := &list{}
	s := New(&Options{MaxBytes: 10})
	for i := 1; i <= 3; i++ {
		c := add(l, i)
		c.size, c.extra = 2, 5
		s.Do(c)
	}
	s.Undo() // 2+2+7 > 10: drops 1
	if len(s.undo) != 1 || s.bytes != 9 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
	s.Redo()
	if len(s.undo) != 2 || s.bytes != 4 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
}

func TestDefaultMaxBytes(t *testing.T) {
	for _, tt := range []struct {
		max  int64
		want int
	}{{0, 2}, {-1, 3}, {DefaultMaxBytes * 2, 3}} {
		l := &list{}
		s := New(&Options{MaxBytes: tt.max})
		for i := 0; i < 3; i++ {
			c := add(l, i)
			c.size = DefaultMaxBytes / 2
			s.Do(c)
		}
		if len(s.undo) != tt.want {
			t.Errorf("MaxBytes %d: kept %d steps, want %d", tt.max, len(s.undo), tt.want)
		}
	}
}

func TestSizeOverflow(t *testing.T) {
	l := &list{}
	s := New(&Options{MaxBytes: 10})
	huge := func(x int) *appendCmd { c := add(l, x); c.size = math.MaxInt64; return c }
	s.Do(huge(1))
	s.Do(huge(2))
	if len(s.undo) != 1 {
		t.Fatalf("kept %d steps", len(s.undo))
	}
	s.BeginGroup("G")
	s.Do(huge(3))
	s.Do(huge(4))
	s.EndGroup()
	if len(s.undo) != 1 || s.bytes <= 10 {
		t.Fatalf("steps %d bytes %d", len(s.undo), s.bytes)
	}
	neg := add(l, 5)
	neg.size = -5
	s.Do(neg)
	if s.bytes < 0 {
		t.Fatalf("bytes %d", s.bytes)
	}
}

// mergeFunc is a command whose Merge calls a function.
type mergeFunc struct {
	Command
	f func()
}

func (m mergeFunc) Merge(Command) bool { m.f(); return false }

func TestBusy(t *testing.T) {
	l := &list{}
	s := New(nil)
	calls := 0
	reenter := func() error {
		s.BreakMerge()
		for i, err := range []error{
			s.Do(add(l, 9)), s.Push(add(l, 9)), s.Undo(), s.Redo(),
			s.BeginGroup("x"), s.EndGroup(), s.AbortGroup(),
			s.Group("x", func() error { t.Error("Group ran f"); return nil }),
			s.SetClean(), s.Clear(),
		} {
			calls++
			if !errors.Is(err, ErrBusy) {
				t.Errorf("call %d inside a command = %v, want ErrBusy", i, err)
			}
		}
		return nil
	}
	s.Do(Func("Re", reenter, reenter))
	if s.IsClean() {
		t.Fatal("SetClean from a running command marked a state")
	}
	s.Undo()
	if s.IsClean() {
		t.Fatal("SetClean from a running command kept the old mark")
	}
	s.Redo()
	s.Do(mergeFunc{Func("M", nil, nil), func() { reenter() }})
	s.Do(Func("N", nil, nil))
	s.BeginGroup("G")
	s.Do(Func("In", nil, reenter))
	s.AbortGroup()
	if calls != 50 {
		t.Errorf("%d calls, want 50", calls)
	}
	want(t, l)

	// BreakMerge from a command does not end a run.
	s = New(nil)
	a, b := add(l, 1), add(l, 2)
	a.mergeable, b.mergeable = true, true
	s.Do(a)
	b.hook = s.BreakMerge
	s.Do(b)
	if len(s.undo) != 1 {
		t.Error("BreakMerge from a running command ended the run")
	}
}

// After a panic the stack still works, but offers no step that may not
// match the half-changed document.
// SetClean from a running command drops the mark, and says so.
func TestSetCleanBusy(t *testing.T) {
	s := New(nil)
	var told []bool
	s.OnChange(func() { told = append(told, s.IsClean()) })
	fail := errors.New("fail")
	if s.Busy() {
		t.Error("Busy with no command running")
	}
	err := s.Do(Func("save", func() error {
		if !s.Busy() {
			t.Error("not Busy in a command")
		}
		if !s.IsClean() {
			t.Error("not clean before SetClean")
		}
		for range 2 {
			if err := s.SetClean(); !errors.Is(err, ErrBusy) {
				t.Errorf("SetClean = %v", err)
			}
		}
		return fail
	}, nil))
	if err != fail || s.IsClean() || s.Busy() || !slices.Equal(told, []bool{false}) {
		t.Fatalf("Do = %v, clean %v, busy %v, told %v", err, s.IsClean(), s.Busy(), told)
	}
	if s.SetClean(); !s.IsClean() {
		t.Fatal("SetClean after the command did not mark")
	}
}

// Once the history is lost inside a group, every abort around it says so,
// until the outermost group closes.
func TestAbortAfterLoss(t *testing.T) {
	for name, lose := range map[string]func(s *Stack){
		"panic": func(s *Stack) {
			defer func() { recover() }()
			s.Do(Func("P", func() error { panic("boom") }, nil))
		},
		"abort": func(s *Stack) {
			s.BeginGroup("inner")
			s.Push(Func("F", nil, func() error { return errors.New("undo failed") }))
			if err := s.AbortGroup(); !errors.Is(err, ErrHistoryLost) {
				t.Errorf("inner abort = %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := &list{}
			s := New(nil)
			s.BeginGroup("1")
			s.BeginGroup("2")
			s.BeginGroup("3")
			lose(s)
			s.Do(add(l, 1))
			for i := range 3 {
				if i == 1 {
					s.Clear() // does not make the loss undone
				}
				if err := s.AbortGroup(); !errors.Is(err, ErrHistoryLost) {
					t.Errorf("abort %d = %v", i, err)
				}
			}
			want(t, l)
			s.BeginGroup("next")
			if err := s.AbortGroup(); err != nil {
				t.Errorf("abort of the next group = %v", err)
			}

			// f may drop the helper's error; Group still reports it.
			fail := errors.New("fail")
			err := s.Group("G", func() error { lose(s); return fail })
			if !errors.Is(err, fail) || !errors.Is(err, ErrHistoryLost) {
				t.Errorf("Group = %v", err)
			}
			if err := s.Group("G", func() error { lose(s); return nil }); err != nil {
				t.Errorf("Group that worked = %v", err)
			}
			if err := s.Group("G", func() error { return fail }); err != fail {
				t.Errorf("next Group = %v", err)
			}
		})
	}
	s := New(nil)
	s.BeginGroup("G")
	s.Clear()
	if err := s.AbortGroup(); err != nil {
		t.Errorf("abort after Clear = %v", err)
	}
}

// A panic in Undo while Group aborts leaves none of its groups open, and
// the caller's open.
func TestGroupAbortPanics(t *testing.T) {
	s := New(nil)
	s.BeginGroup("caller")
	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("recovered %v", r)
			}
		}()
		s.Group("G", func() error {
			s.BeginGroup("left open")
			s.BeginGroup("left open too")
			s.Push(Func("P", nil, func() error { panic("boom") }))
			return errors.New("fail")
		})
	}()
	if len(s.marks) != 1 {
		t.Fatalf("%d groups open, want the caller's", len(s.marks))
	}
	if err := s.AbortGroup(); !errors.Is(err, ErrHistoryLost) {
		t.Errorf("the caller's abort = %v", err)
	}
	if err := s.EndGroup(); err != ErrNoGroup {
		t.Errorf("EndGroup = %v", err)
	}
}

// While a group is reverted, the stack shows the state it goes back to.
func TestStateDuringAbort(t *testing.T) {
	s := New(nil)
	s.Do(Func("A", nil, nil))
	s.SetClean()
	ran := false
	s.BeginGroup("G")
	s.Push(Func("B", nil, func() error {
		ran = true
		if !s.CanUndo() || s.UndoLabel() != "A" || !s.IsClean() {
			t.Errorf("CanUndo %v, label %q, clean %v", s.CanUndo(), s.UndoLabel(), s.IsClean())
		}
		return nil
	}))
	s.AbortGroup()
	if !ran {
		t.Error("Undo not called")
	}
}

func TestCommandPanics(t *testing.T) {
	boom := func() error { panic("boom") }
	try := func(f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("panic swallowed")
			}
		}()
		f()
	}
	for name, f := range map[string]func(s *Stack, l *list){
		"Do": func(s *Stack, l *list) { s.Do(Func("P", boom, nil)) },
		"Undo": func(s *Stack, l *list) {
			s.BeginGroup("G")
			s.Push(Func("P", nil, boom))
			s.Do(add(l, 1))
			s.EndGroup()
			s.Undo()
		},
		"Redo": func(s *Stack, l *list) {
			s.BeginGroup("G")
			s.Do(add(l, 1))
			s.Push(Func("P", boom, nil))
			s.EndGroup()
			s.Undo()
			s.Redo()
		},
		"AbortGroup": func(s *Stack, l *list) {
			s.BeginGroup("G")
			s.Push(Func("P", nil, boom))
			s.Do(add(l, 1))
			s.AbortGroup()
		},
		"Merge": func(s *Stack, l *list) {
			s.Push(mergeFunc{Func("M", nil, nil), func() { boom() }})
			s.Do(add(l, 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := &list{}
			s := New(nil)
			s.Do(add(l, 0))
			s.SetClean()
			told := false
			s.OnChange(func() { told = !s.CanUndo() && !s.CanRedo() && !s.IsClean() })
			try(func() { f(s, l) })
			if s.CanUndo() || s.CanRedo() || s.IsClean() || !told {
				t.Error("history kept, or its loss not reported")
			}
			if err := s.Do(add(l, 1)); err != nil || !s.CanUndo() {
				t.Errorf("stack stuck after panic: %v", err)
			}
		})
	}
}

func TestOnChange(t *testing.T) {
	l := &list{}
	s := New(nil)
	n, m := 0, 0
	s.OnChange(func() { n++; _ = s.CanUndo() })
	remove := s.OnChange(func() { m++ })
	s.Do(add(l, 1))
	s.Undo()
	s.Redo()
	s.SetClean()
	s.BeginGroup("G")
	s.Do(add(l, 2))
	s.EndGroup()
	s.Clear()
	if n < 7 || m != n {
		t.Fatalf("n=%d m=%d", n, m)
	}
	remove()
	remove()
	s.Do(add(l, 3))
	if m == n {
		t.Fatal("removed listener still called")
	}
	s.OnChange(nil)() // harmless

	// BeginGroup turns CanUndo off, and says so.
	can := s.CanUndo()
	remove = s.OnChange(func() { can = s.CanUndo() })
	s.BeginGroup("G")
	if can {
		t.Fatal("BeginGroup did not notify")
	}
	s.EndGroup()
	if !can {
		t.Fatal("EndGroup did not notify")
	}
	remove()
	// A listener may use the stack, even Undo.
	s.OnChange(func() {
		if s.CanUndo() && s.UndoLabel() == "Add 4" {
			s.Undo()
		}
	})
	s.Do(add(l, 4))
	want(t, l, 1, 2, 3)
}

// TestModel runs random operations and checks the stack against a plain
// model. Each document state the model passes through has its own id; the
// document is clean when it is in the state that was marked, whatever the
// route there.
func TestModel(t *testing.T) {
	type state struct {
		id  int
		doc []int
	}
	type step struct {
		from, to    state
		size, extra int64 // extra counts while undone
	}
	seen := map[string]int{}
	for seed := int64(0); seed < 1000; seed++ {
		r := rand.New(rand.NewSource(seed))
		l := &list{}
		maxSteps, maxBytes := r.Intn(8)+1, int64(r.Intn(40)+1)
		s := New(&Options{MaxSteps: maxSteps, MaxBytes: maxBytes})
		var (
			undo, redo []step
			cur        state
			clean, ids int
			open       []state // where each open group began
			grp        step    // the outermost open group
			n          int     // commands in it
			last       bool    // the last command could absorb the next one
		)
		for op := 0; op < 80; op++ {
			what := ""
			switch k := r.Intn(20); {
			case k < 8:
				c := add(l, r.Intn(100))
				c.size, c.extra = int64(r.Intn(8)), int64(r.Intn(5))
				c.mergeable = r.Intn(3) > 0
				size, extra := c.size, c.extra // a merge changes c's
				if k < 6 {
					what = "Do"
					s.Do(c)
				} else {
					what = "Push"
					c.Do()
					s.Push(c)
				}
				ids++
				next := state{ids, slices.Clone(l.v)}
				redo = nil
				merge := last && c.mergeable
				if merge {
					seen["merge"]++
				}
				switch {
				case len(open) > 0:
					grp.size += size
					grp.extra += extra
					if !merge {
						n++
					}
				case merge:
					top := &undo[len(undo)-1]
					top.to = next
					top.size += size
					top.extra += extra
				default:
					undo = append(undo, step{cur, next, size, extra})
				}
				cur, last = next, c.mergeable
			case k < 10:
				what = "Undo"
				err := s.Undo()
				switch {
				case len(open) > 0:
					if err != ErrGroupOpen {
						t.Fatalf("seed %d op %d: Undo in a group = %v", seed, op, err)
					}
				case len(undo) == 0:
					if err != ErrEmpty {
						t.Fatalf("seed %d op %d: Undo = %v", seed, op, err)
					}
				default:
					st := undo[len(undo)-1]
					undo, redo = undo[:len(undo)-1], append(redo, st)
					cur, last = st.from, false
				}
			case k < 12:
				what = "Redo"
				if s.Redo() == nil {
					st := redo[len(redo)-1]
					undo, redo = append(undo, st), redo[:len(redo)-1]
					cur, last = st.to, false
				}
			case k < 14:
				what = "SetClean"
				s.SetClean()
				clean, last = cur.id, false
				if n > 0 {
					seen["clean in group"]++
				}
			case k < 16:
				what = "BeginGroup"
				s.BeginGroup("G")
				if len(open) == 0 {
					grp, n = step{from: cur}, 0
				}
				open = append(open, cur)
				last = false
			case k < 18:
				what = "EndGroup"
				err := s.EndGroup()
				if (err == ErrNoGroup) != (len(open) == 0) {
					t.Fatalf("seed %d op %d: EndGroup = %v", seed, op, err)
				}
				if len(open) == 0 {
					break
				}
				if open = open[:len(open)-1]; len(open) == 0 {
					if n > 0 {
						grp.to = cur
						undo = append(undo, grp)
					}
					n, last = 0, false
				}
			case k < 19:
				what = "AbortGroup"
				err := s.AbortGroup()
				if (err == ErrNoGroup) != (len(open) == 0) {
					t.Fatalf("seed %d op %d: AbortGroup = %v", seed, op, err)
				}
				if len(open) == 0 {
					break
				}
				if len(open) > 1 {
					seen["nested abort"]++
				}
				cur, last = open[len(open)-1], false
				open = open[:len(open)-1]
				n, grp.size, grp.extra = 0, 0, 0
				if len(open) > 0 {
					// Count again what is left of the outer group.
					for _, c := range s.grp.cmds {
						a := c.(*appendCmd)
						n++
						grp.size += a.size
						grp.extra += a.extra
					}
				}
			default:
				what = "BreakMerge"
				s.BreakMerge()
				last = false
			}
			// The limits hold for recorded steps.
			for len(undo) > 0 {
				var total int64
				for _, st := range undo {
					total += st.size
				}
				for _, st := range redo {
					total += st.size + st.extra
				}
				if len(open) == 0 && s.bytes != total && len(undo) == len(s.undo) {
					t.Fatalf("seed %d op %d %s: bytes %d, model %d", seed, op, what, s.bytes, total)
				}
				if len(undo) <= maxSteps && (total <= maxBytes || len(undo) == 1) {
					break
				}
				undo = undo[1:]
				seen["trim"]++
			}
			if !slices.Equal(l.v, cur.doc) {
				t.Fatalf("seed %d op %d %s: doc %v, model %v", seed, op, what, l.v, cur.doc)
			}
			if s.IsClean() != (clean == cur.id) {
				t.Fatalf("seed %d op %d %s: IsClean %v, model %v", seed, op, what, s.IsClean(), clean == cur.id)
			}
			if len(s.undo) != len(undo) || len(s.redo) != len(redo) {
				t.Fatalf("seed %d op %d %s: %d undo and %d redo steps, model %d and %d",
					seed, op, what, len(s.undo), len(s.redo), len(undo), len(redo))
			}
			if s.CanUndo() != (len(open) == 0 && len(undo) > 0) || s.CanRedo() != (len(open) == 0 && len(redo) > 0) {
				t.Fatalf("seed %d op %d %s: CanUndo/CanRedo mismatch", seed, op, what)
			}
		}
	}
	for _, k := range []string{"merge", "clean in group", "nested abort", "trim"} {
		if seen[k] < 100 {
			t.Errorf("%s: only %d times", k, seen[k])
		}
	}
}
