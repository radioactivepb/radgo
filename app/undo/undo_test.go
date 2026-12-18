package undo

import (
	"errors"
	"fmt"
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
	failDo, failUndo bool
	mergeable        bool
	merged           []int
}

func (c *appendCmd) Label() string { return fmt.Sprintf("Add %d", c.x) }
func (c *appendCmd) Size() int64   { return c.size }

func (c *appendCmd) Do() error {
	if c.failDo {
		return errors.New("do failed")
	}
	c.l.v = append(c.l.v, c.x)
	c.l.v = append(c.l.v, c.merged...)
	return nil
}

func (c *appendCmd) Undo() error {
	if c.failUndo {
		return errors.New("undo failed")
	}
	c.l.v = c.l.v[:len(c.l.v)-1-len(c.merged)]
	return nil
}

func (c *appendCmd) Merge(next Command) bool {
	n, ok := next.(*appendCmd)
	if !c.mergeable || !ok || !n.mergeable {
		return false
	}
	c.merged = append(c.merged, n.x)
	c.size += n.size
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
	if err := s.Undo(); err == nil {
		t.Fatal("no error")
	}
	want(t, l, 1, 2, 3) // rolled back
	if !s.CanUndo() {
		t.Fatal("history lost after rollback")
	}

	// Rollback fails too: the history is cleared.
	c.failDo = true
	if err := s.Undo(); err == nil {
		t.Fatal("no error")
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
	if err := s.Redo(); err == nil || s.CanRedo() {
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
	s.BeginGroup("H")
	s.Do(add(l, 1))
	s.Do(add(l, 2))
	if err := s.AbortGroup(); err != nil {
		t.Fatal(err)
	}
	want(t, l, 0)
	if !s.IsClean() || s.UndoLabel() != "Add 0" {
		t.Fatal("abort did not restore state")
	}
	s.BeginGroup("G") // the old group is fully closed
	s.EndGroup()

	s.BeginGroup("G")
	c := add(l, 1)
	s.Do(c)
	s.Do(add(l, 2))
	c.failUndo = true
	if err := s.AbortGroup(); err == nil {
		t.Fatal("no error")
	}
	want(t, l, 0, 1) // the rest was still undone
	if s.CanUndo() || s.IsClean() {
		t.Fatal("history kept after failed abort")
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

func TestBusy(t *testing.T) {
	l := &list{}
	s := New(nil)
	var inner []error
	reenter := Func("Re", func() error {
		inner = append(inner, s.Do(add(l, 9)), s.Push(add(l, 9)), s.Undo(), s.Redo())
		return nil
	}, func() error {
		inner = append(inner, s.Push(add(l, 9)), s.AbortGroup())
		return nil
	})
	s.Do(reenter)
	s.Undo()
	for i, err := range inner {
		if !errors.Is(err, ErrBusy) {
			t.Errorf("call %d inside a command = %v, want ErrBusy", i, err)
		}
	}
	want(t, l)

	// A panicking command does not leave the stack busy.
	func() {
		defer func() { recover() }()
		s.Do(Func("P", func() error { panic("boom") }, nil))
	}()
	if err := s.Do(add(l, 1)); err != nil {
		t.Fatalf("stack stuck after panic: %v", err)
	}
}

func TestPanics(t *testing.T) {
	mustPanic := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		f()
	}
	mustPanic("EndGroup", func() { New(nil).EndGroup() })
	s := New(nil)
	for _, f := range []func(){s.Clear, func() { s.BeginGroup("") }, s.EndGroup} {
		mustPanic("in command", func() { s.Do(Func("x", func() error { f(); return nil }, nil)) })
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
	// A listener may use the stack, even Undo.
	s.OnChange(func() {
		if s.CanUndo() && s.UndoLabel() == "Add 4" {
			s.Undo()
		}
	})
	s.Do(add(l, 4))
	want(t, l, 1, 2, 3)
}

// TestModel runs random operations and checks the document against
// the snapshot the model says it should match.
func TestModel(t *testing.T) {
	for seed := int64(0); seed < 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		l := &list{}
		maxSteps := r.Intn(6) + 1
		s := New(&Options{MaxSteps: maxSteps})
		// Model: states[i] is the document after i undo steps; pos is
		// the current state; clean is the saved state index or -1.
		states := [][]int{nil}
		pos, clean := 0, 0
		inGroup := false
		snapshot := func() []int { return slices.Clone(l.v) }
		for op := 0; op < 60; op++ {
			switch r.Intn(7) {
			case 0, 1:
				s.Do(add(l, r.Intn(100)))
				if !inGroup {
					states = append(states[:pos+1], snapshot())
					pos++
					if clean > pos-1 {
						clean = -1
					}
				}
			case 2:
				if s.Undo() == nil {
					pos--
				}
			case 3:
				if s.Redo() == nil {
					pos++
				}
			case 4:
				if !inGroup {
					s.SetClean()
					clean = pos
				}
			case 5:
				if !inGroup {
					s.BeginGroup("G")
					inGroup = true
					// Applying the first command drops redo; model it at end.
				}
			case 6:
				if inGroup {
					s.EndGroup()
					inGroup = false
					if cur := snapshot(); !slices.Equal(cur, states[pos]) {
						states = append(states[:pos+1], cur)
						pos++
						if clean > pos-1 {
							clean = -1
						}
					}
				}
			}
			// Trim the model like the stack.
			if !inGroup && pos > maxSteps {
				d := pos - maxSteps
				states = states[d:]
				pos -= d
				clean -= d
				if clean < 0 {
					clean = -1
				}
			}
			if !inGroup {
				if !slices.Equal(l.v, states[pos]) {
					t.Fatalf("seed %d op %d: doc %v, model %v", seed, op, l.v, states[pos])
				}
				if s.IsClean() != (clean == pos) {
					t.Fatalf("seed %d op %d: IsClean %v, model clean=%d pos=%d", seed, op, s.IsClean(), clean, pos)
				}
				if s.CanUndo() != (pos > 0) || s.CanRedo() != (pos < len(states)-1) {
					t.Fatalf("seed %d op %d: CanUndo/CanRedo mismatch", seed, op)
				}
			}
		}
	}
}
