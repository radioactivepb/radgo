// Package undo keeps an undo and redo history for an app's documents:
// the Edit menu's Undo and Redo for a drawing, an image, a file manager's
// moves and renames, a settings page or any table or tree editor. It has
// no UI code; a UI binds its menu items and toolbar buttons to it.
//
// Every change is a [Command] that can apply itself (Do, also used for
// Redo) and reverse itself (Undo), and has a short label for the menu.
// [Stack.Do] runs a command and records it; [Stack.Push] records one the
// program has already applied:
//
//	hist := undo.New(nil)
//	hist.Do(undo.Func("Rename",
//		func() error { return os.Rename(oldPath, newPath) },
//		func() error { return os.Rename(newPath, oldPath) }))
//	...
//	undoItem.SetEnabled(hist.CanUndo())
//	undoItem.SetText("Undo " + hist.UndoLabel()) // "Undo Rename"
//
// The stack also covers what Edit menus need beyond a plain list:
//
//   - Merging: a command that implements [Merger] can absorb the next
//     one, so a run of keystrokes becomes one "Typing" step. Undo, Redo,
//     [Stack.SetClean] and [Stack.BreakMerge] end a run.
//   - Grouping: commands between [Stack.BeginGroup] and [Stack.EndGroup]
//     become one step ("Undo Move 12 Files"). [Stack.AbortGroup] reverts
//     a group that failed half way.
//   - The clean mark: [Stack.SetClean] after a save, and [Stack.IsClean]
//     reports whether the document matches what was saved, even after
//     undoing past the save and redoing back to it.
//   - Limits: [Options.MaxSteps] and [Options.MaxBytes] (for commands that
//     implement [Sizer]) drop the oldest steps.
//   - Change notification: [Stack.OnChange] calls a function after every
//     change, so menu items can be enabled and relabelled.
//
// A Stack is not safe for concurrent use; use it from one goroutine,
// usually the UI's. Commands run on the caller's goroutine. While a
// command runs, the stack refuses to record or run another one
// ([ErrBusy]), so a document's own change hook that records edits does
// not record the stack's undo and redo as new edits.
//
// Text widgets keep their own undo history; this package is for
// everything else.
//
// # Status
//
// Experimental: new in 0.3 and not yet used by an app; the API may change
// before it is marked stable. It is pure logic with no platform code.
package undo

import (
	"errors"
	"fmt"
)

// A Command is one undoable change to a document.
//
// Do applies the change. The stack calls it from [Stack.Do] and again
// for each [Stack.Redo], always from the state Undo left. Undo reverses
// it, from the state Do left. When either returns an error the command
// should leave the document as it was before the call.
//
// Label names the change for menus, in the user's language and without
// the word "Undo": "Typing", "Rename", "Delete Layer".
type Command interface {
	Do() error
	Undo() error
	Label() string
}

// A Merger is a [Command] that can absorb the command recorded after it,
// so that a run of small edits (keystrokes, the steps of a drag) undoes as
// one step.
//
// The stack calls Merge on the newest recorded command with the next one,
// after next has been applied. Merge returns true when the receiver has
// absorbed next: from then on, the receiver's Undo must reverse both
// changes and its Do must apply both. It returns false to keep them as
// separate steps. Merge may check the time between the two edits, or
// whether they touch the same place.
type Merger interface {
	Merge(next Command) bool
}

// A Sizer is a [Command] that reports roughly how much memory it holds,
// in bytes, for [Options.MaxBytes]. A command that is not a Sizer counts
// as 0 bytes. After a merge the stack asks again.
type Sizer interface {
	Size() int64
}

// DefaultMaxSteps is the number of undo steps kept when
// [Options.MaxSteps] is 0.
const DefaultMaxSteps = 1000

// Options configure a [Stack]. The zero value (or a nil *Options) keeps
// [DefaultMaxSteps] steps and has no byte limit.
type Options struct {
	// MaxSteps is the most undo steps kept; when there are more the
	// oldest are dropped. 0 means DefaultMaxSteps; a negative value
	// means no limit.
	MaxSteps int

	// MaxBytes is the most memory, in bytes as the commands' [Sizer]
	// reports it, kept for undo steps; when there is more the oldest steps
	// are dropped. The newest step is always kept, however large. 0 or
	// a negative value means no limit.
	MaxBytes int64
}

// Errors returned by a [Stack].
var (
	// ErrEmpty is returned by Undo or Redo when there is nothing to
	// undo or redo.
	ErrEmpty = errors.New("undo: nothing to undo or redo")

	// ErrBusy is returned when the stack is asked to record or run a
	// command while it is already running one (from a command's Do or
	// Undo, or from code they call).
	ErrBusy = errors.New("undo: stack is running a command")

	// ErrGroupOpen is returned by Undo and Redo between BeginGroup and
	// EndGroup.
	ErrGroupOpen = errors.New("undo: group is open")

	// ErrNoGroup is returned by AbortGroup when no group is open.
	ErrNoGroup = errors.New("undo: no group is open")
)

// Func returns a [Command] made of two functions and a label. Either
// function may be nil, meaning there is nothing to do.
func Func(label string, do, undo func() error) Command {
	return funcCommand{label, do, undo}
}

type funcCommand struct {
	label    string
	do, undo func() error
}

func (f funcCommand) Label() string { return f.label }

func (f funcCommand) Do() error {
	if f.do == nil {
		return nil
	}
	return f.do()
}

func (f funcCommand) Undo() error {
	if f.undo == nil {
		return nil
	}
	return f.undo()
}

// group is the step that BeginGroup and EndGroup record.
type group struct {
	label string
	cmds  []Command
}

func (g *group) Label() string {
	if g.label == "" && len(g.cmds) > 0 {
		return g.cmds[0].Label()
	}
	return g.label
}

// Do redoes the commands in order. If one fails, those already redone
// are undone again; rollback reports whether that worked.
func (g *group) do() (rolledBack bool, err error) {
	for i, c := range g.cmds {
		if err := c.Do(); err != nil {
			for j := i - 1; j >= 0; j-- {
				if uerr := g.cmds[j].Undo(); uerr != nil {
					return false, errors.Join(err, uerr)
				}
			}
			return true, err
		}
	}
	return true, nil
}

// undo is do in reverse.
func (g *group) undo() (rolledBack bool, err error) {
	for i := len(g.cmds) - 1; i >= 0; i-- {
		if err := g.cmds[i].Undo(); err != nil {
			for j := i + 1; j < len(g.cmds); j++ {
				if derr := g.cmds[j].Do(); derr != nil {
					return false, errors.Join(err, derr)
				}
			}
			return true, err
		}
	}
	return true, nil
}

func (g *group) Do() error {
	_, err := g.do()
	return err
}

func (g *group) Undo() error {
	_, err := g.undo()
	return err
}

func (g *group) Size() int64 {
	var n int64
	for _, c := range g.cmds {
		n += sizeOf(c)
	}
	return n
}

func sizeOf(c Command) int64 {
	if s, ok := c.(Sizer); ok {
		if n := s.Size(); n > 0 {
			return n
		}
	}
	return 0
}

type step struct {
	cmd  Command
	size int64
}

// A Stack is an undo and redo history. Make one with [New].
type Stack struct {
	opts Options

	undo  []step // oldest first; the last is undone next
	redo  []step // the last is redone next
	bytes int64  // sum of sizes in undo and redo

	// clean is the len(undo) at which the document matches the saved
	// state, or -1 when no reachable state does. While a group is open,
	// len(undo)+1 means "once the group's first cleanKids commands are
	// recorded", that is, SetClean was called inside the group.
	clean     int
	cleanKids int

	noMerge bool   // the next recorded command must not merge
	grp     *group // the open group, or nil
	depth   int    // BeginGroup nesting
	busy    bool

	listeners []*func()
}

// New returns an empty Stack that is clean (an unmodified document).
// opts may be nil.
func New(opts *Options) *Stack {
	s := &Stack{clean: 0, noMerge: true}
	if opts != nil {
		s.opts = *opts
	}
	return s
}

func (s *Stack) maxSteps() int {
	switch {
	case s.opts.MaxSteps == 0:
		return DefaultMaxSteps
	case s.opts.MaxSteps < 0:
		return -1
	}
	return s.opts.MaxSteps
}

// Do runs c and records it as the newest undo step (or, inside a group,
// as part of the group), discarding the redo history. If c.Do fails,
// nothing is recorded and the error is returned.
func (s *Stack) Do(c Command) error {
	if c == nil {
		return errors.New("undo: nil Command")
	}
	if s.busy {
		return ErrBusy
	}
	if err := s.call(c.Do); err != nil {
		return err
	}
	s.record(c)
	return nil
}

// Push records c, a change the program has already applied, as the
// newest undo step (or, inside a group, as part of the group), discarding
// the redo history. It does not call c.Do.
func (s *Stack) Push(c Command) error {
	if c == nil {
		return errors.New("undo: nil Command")
	}
	if s.busy {
		return ErrBusy
	}
	s.record(c)
	return nil
}

func (s *Stack) record(c Command) {
	s.dropRedo()
	if s.grp != nil {
		if s.clean == len(s.undo)+1 {
			s.clean = -1 // changed after a save inside the group
		}
		n := len(s.grp.cmds)
		if !s.noMerge && n > 0 && s.merge(s.grp.cmds[n-1], c) {
			s.notify()
			return
		}
		s.grp.cmds = append(s.grp.cmds, c)
		s.noMerge = false
		s.notify()
		return
	}
	if n := len(s.undo); !s.noMerge && n > 0 && s.clean != n && s.merge(s.undo[n-1].cmd, c) {
		top := &s.undo[n-1]
		s.bytes -= top.size
		top.size = sizeOf(top.cmd)
		s.bytes += top.size
		s.trim()
		s.notify()
		return
	}
	s.pushStep(c)
	s.noMerge = false
	s.notify()
}

// call runs f with the stack marked busy, even if f panics.
func (s *Stack) call(f func() error) error {
	s.busy = true
	defer func() { s.busy = false }()
	return f()
}

func (s *Stack) merge(prev, next Command) bool {
	m, ok := prev.(Merger)
	return ok && m.Merge(next)
}

func (s *Stack) pushStep(c Command) {
	st := step{c, sizeOf(c)}
	s.undo = append(s.undo, st)
	s.bytes += st.size
	s.trim()
}

func (s *Stack) dropRedo() {
	if len(s.redo) == 0 {
		return
	}
	if s.clean > len(s.undo) {
		s.clean = -1 // the saved state was in the redo history
	}
	for i := range s.redo {
		s.bytes -= s.redo[i].size
		s.redo[i] = step{}
	}
	s.redo = s.redo[:0]
}

// trim drops the oldest undo steps beyond the limits, keeping the newest.
func (s *Stack) trim() {
	max := s.maxSteps()
	drop := 0
	if max >= 0 && len(s.undo) > max {
		drop = len(s.undo) - max
	}
	if s.opts.MaxBytes > 0 {
		b := s.bytes
		for i := 0; i < drop; i++ {
			b -= s.undo[i].size
		}
		for b > s.opts.MaxBytes && drop < len(s.undo)-1 {
			b -= s.undo[drop].size
			drop++
		}
	}
	if drop == 0 {
		return
	}
	for i := 0; i < drop; i++ {
		s.bytes -= s.undo[i].size
	}
	n := copy(s.undo, s.undo[drop:])
	for i := n; i < len(s.undo); i++ {
		s.undo[i] = step{}
	}
	s.undo = s.undo[:n]
	if s.clean >= 0 {
		s.clean -= drop
		if s.clean < 0 {
			s.clean = -1
		}
	}
}

// Undo reverses the newest undo step and moves it to the redo history.
//
// If the step's Undo fails, the step stays where it was and the error is
// returned. For a group, the commands already undone are redone first so
// that the document is back where it was; if that fails as well the
// document matches no step, so the whole history is cleared, and the
// error returned joins both failures.
func (s *Stack) Undo() error {
	if err := s.ready(); err != nil {
		return err
	}
	if len(s.undo) == 0 {
		return ErrEmpty
	}
	st := s.undo[len(s.undo)-1]
	if err := s.run(st.cmd, true); err != nil {
		return err
	}
	s.undo[len(s.undo)-1] = step{}
	s.undo = s.undo[:len(s.undo)-1]
	s.redo = append(s.redo, st)
	s.noMerge = true
	s.notify()
	return nil
}

// Redo applies the newest redo step again and moves it back to the undo
// history. Failures are handled as for [Stack.Undo].
func (s *Stack) Redo() error {
	if err := s.ready(); err != nil {
		return err
	}
	if len(s.redo) == 0 {
		return ErrEmpty
	}
	st := s.redo[len(s.redo)-1]
	if err := s.run(st.cmd, false); err != nil {
		return err
	}
	s.redo[len(s.redo)-1] = step{}
	s.redo = s.redo[:len(s.redo)-1]
	s.undo = append(s.undo, st)
	s.noMerge = true
	s.notify()
	return nil
}

func (s *Stack) ready() error {
	if s.busy {
		return ErrBusy
	}
	if s.grp != nil {
		return ErrGroupOpen
	}
	return nil
}

// run undoes (or redoes) c. A group whose rollback failed clears the
// history.
func (s *Stack) run(c Command, undo bool) error {
	rolledBack := true
	err := s.call(func() (err error) {
		if g, ok := c.(*group); ok {
			if undo {
				rolledBack, err = g.undo()
			} else {
				rolledBack, err = g.do()
			}
			return err
		}
		if undo {
			return c.Undo()
		}
		return c.Do()
	})
	if err != nil && !rolledBack {
		s.reset()
		s.clean = -1
		s.notify()
	}
	return err
}

// CanUndo reports whether there is a step to undo. It is false while a
// group is open.
func (s *Stack) CanUndo() bool { return s.grp == nil && len(s.undo) > 0 }

// CanRedo reports whether there is a step to redo. It is false while a
// group is open.
func (s *Stack) CanRedo() bool { return s.grp == nil && len(s.redo) > 0 }

// UndoLabel returns the label of the step Undo would reverse, or "" when
// there is none. A menu shows it as "Undo " + label.
func (s *Stack) UndoLabel() string {
	if !s.CanUndo() {
		return ""
	}
	return s.undo[len(s.undo)-1].cmd.Label()
}

// RedoLabel returns the label of the step Redo would apply, or "" when
// there is none.
func (s *Stack) RedoLabel() string {
	if !s.CanRedo() {
		return ""
	}
	return s.redo[len(s.redo)-1].cmd.Label()
}

// BreakMerge stops the next recorded command from merging with the one
// before it: call it when the user moves the cursor, changes tool or
// pauses, so that the next edit undoes on its own.
func (s *Stack) BreakMerge() { s.noMerge = true }

// SetClean marks the current state as the saved one: call it after
// saving the document. IsClean then reports true until the document
// changes and again whenever undo or redo returns to this state.
// Commands recorded later do not merge into the one before the mark.
func (s *Stack) SetClean() {
	if s.grp != nil && len(s.grp.cmds) > 0 {
		s.clean = len(s.undo) + 1
		s.cleanKids = len(s.grp.cmds)
	} else {
		s.clean = len(s.undo)
	}
	s.noMerge = true
	s.notify()
}

// IsClean reports whether the document is in the state last marked with
// SetClean (a new Stack is clean). It is false when that state has left
// the history, through the limits or through new changes after undoing
// past it. Show a document as modified when IsClean is false.
func (s *Stack) IsClean() bool {
	if s.grp != nil && len(s.grp.cmds) > 0 {
		return s.clean == len(s.undo)+1 && s.cleanKids == len(s.grp.cmds)
	}
	return s.clean == len(s.undo)
}

// BeginGroup starts a group: the commands recorded until the matching
// EndGroup become one undo step labelled label. An empty label uses the
// label of the group's first command. Groups nest; only the outermost
// one makes a step, with the outermost label.
//
// Inside a group, commands are applied as they are recorded, may merge
// with each other, and Undo and Redo return [ErrGroupOpen].
func (s *Stack) BeginGroup(label string) {
	if s.busy {
		panic("undo: BeginGroup called from a running command")
	}
	s.depth++
	if s.depth == 1 {
		s.grp = &group{label: label}
		s.noMerge = true
	}
}

// EndGroup ends the group begun by the matching BeginGroup. The outermost
// EndGroup records the group as one undo step, or nothing if no command
// was recorded in it. It panics if no group is open.
func (s *Stack) EndGroup() {
	if s.busy {
		panic("undo: EndGroup called from a running command")
	}
	if s.depth == 0 {
		panic("undo: EndGroup without BeginGroup")
	}
	s.depth--
	if s.depth > 0 {
		return
	}
	g := s.grp
	s.grp = nil
	s.noMerge = true
	if len(g.cmds) > 0 {
		// A clean mark set inside the group (clean == len(undo)+1) now
		// points just after the group, as intended.
		s.pushStep(g)
	}
	s.notify()
}

// AbortGroup ends every open group and undoes the commands recorded in
// it, newest first, recording nothing: use it when an operation fails
// half way. If one of those Undo calls fails, AbortGroup still undoes
// the rest, drops the whole history (the document now matches no step
// in it) and returns the errors joined. It returns [ErrNoGroup] when no
// group is open.
func (s *Stack) AbortGroup() error {
	if s.busy {
		return ErrBusy
	}
	if s.grp == nil {
		return ErrNoGroup
	}
	g := s.grp
	s.grp, s.depth = nil, 0
	s.noMerge = true
	if s.clean == len(s.undo)+1 {
		s.clean = -1
	}
	var errs []error
	s.call(func() error {
		for i := len(g.cmds) - 1; i >= 0; i-- {
			if err := g.cmds[i].Undo(); err != nil {
				errs = append(errs, fmt.Errorf("undo %q: %w", g.cmds[i].Label(), err))
			}
		}
		return nil
	})
	if len(errs) > 0 {
		s.reset()
		s.clean = -1
	}
	s.notify()
	return errors.Join(errs...)
}

// Clear drops the whole undo and redo history and closes any open group
// without undoing it. The document keeps its clean state: if it was
// clean it stays clean; if it was modified it stays modified until the
// next SetClean.
func (s *Stack) Clear() {
	if s.busy {
		panic("undo: Clear called from a running command")
	}
	wasClean := s.IsClean()
	s.reset()
	if wasClean {
		s.clean = 0
	} else {
		s.clean = -1
	}
	s.notify()
}

func (s *Stack) reset() {
	clear(s.undo)
	clear(s.redo)
	s.undo, s.redo = s.undo[:0], s.redo[:0]
	s.bytes = 0
	s.grp, s.depth = nil, 0
	s.noMerge = true
}

// OnChange registers f to be called after anything that can change what
// CanUndo, CanRedo, UndoLabel, RedoLabel or IsClean report, so menu items
// and a window's "modified" mark can be updated. f may be called when
// nothing visible changed. Calls happen on the goroutine that changed
// the stack, after the change; f may use the stack. The returned
// function removes f.
func (s *Stack) OnChange(f func()) (remove func()) {
	if f == nil {
		return func() {}
	}
	p := &f
	s.listeners = append(s.listeners, p)
	return func() {
		for i, q := range s.listeners {
			if q == p {
				s.listeners = append(s.listeners[:i:i], s.listeners[i+1:]...)
				return
			}
		}
	}
}

func (s *Stack) notify() {
	for _, f := range s.listeners {
		(*f)()
	}
}
