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
//     a group that failed half way. [Stack.Group] does both around a
//     function. Groups nest.
//   - The clean mark: [Stack.SetClean] after a save, and [Stack.IsClean]
//     reports whether the document matches what was saved, even after
//     undoing past the save and redoing back to it.
//   - Limits: [Options.MaxSteps] and [Options.MaxBytes] (for commands that
//     implement [Sizer]) drop the oldest steps. Both have defaults.
//   - Change notification: [Stack.OnChange] calls a function after every
//     change, so menu items can be enabled and relabelled.
//
// A Stack is not safe for concurrent use; use it from one goroutine,
// usually the UI's. Commands run on the caller's goroutine. While a
// command runs, every method that would change the stack does nothing
// and returns [ErrBusy], so a document's own change hook that records
// edits, in groups or not, does not record the stack's undo and redo as
// new edits. The exception is [Stack.SetClean], which then drops the
// clean mark. [Stack.Busy] tells whether a command runs. CanUndo, IsClean
// and the like still describe the state before that command; while
// [Stack.AbortGroup] reverts a group, they describe the state it is
// going back to, with that group closed.
//
// When the document may no longer match any recorded step, because
// taking back a half-done group failed or a command panicked, the stack
// drops the whole history rather than offer steps that would damage the
// document; see [ErrHistoryLost].
//
// Text widgets keep their own undo history; this package is for
// everything else.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). It is pure logic with no platform code.
package undo

import (
	"errors"
	"fmt"
	"slices"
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
	// Do applies the change.
	Do() error
	// Undo reverses it.
	Undo() error
	// Label names the change for menus.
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
	// Merge reports whether the receiver has absorbed next.
	Merge(next Command) bool
}

// A Sizer is a [Command] that reports roughly how much memory it holds,
// in bytes, for [Options.MaxBytes]. A command that is not a Sizer counts
// as 0 bytes. The stack asks when it records the command, and again after
// each merge, Undo and Redo, so the size may change with them.
type Sizer interface {
	// Size returns the memory held, in bytes.
	Size() int64
}

// DefaultMaxSteps is the number of undo steps kept when
// [Options.MaxSteps] is 0.
const DefaultMaxSteps = 1000

// DefaultMaxBytes is the number of bytes kept when [Options.MaxBytes]
// is 0: 256 MiB.
const DefaultMaxBytes = 256 << 20

// Options configure a [Stack]. The zero value (or a nil *Options) means
// [DefaultMaxSteps] and [DefaultMaxBytes].
//
// The limits apply to whole steps. A group is one step, counted when its
// outermost EndGroup records it: while it is open its commands count
// towards neither limit, and nothing is dropped.
type Options struct {
	// MaxSteps is the most undo steps kept; when there are more the
	// oldest are dropped. 0 means DefaultMaxSteps; a negative value
	// means no limit.
	MaxSteps int

	// MaxBytes is the most memory, in bytes as the commands' [Sizer]
	// reports it, kept for undo and redo steps together; when there is
	// more the oldest undo steps are dropped. The newest undo step and
	// the redo steps are always kept, however large. Commands that are
	// not Sizers count as 0, so only MaxSteps limits those. 0 means
	// DefaultMaxBytes; a negative value means no limit.
	MaxBytes int64
}

// Errors returned by a [Stack].
var (
	// ErrEmpty is returned by Undo or Redo when there is nothing to
	// undo or redo.
	ErrEmpty = errors.New("undo: nothing to undo or redo")

	// ErrBusy is returned by every method that would change the stack
	// while the stack is running a command (when called from a command's
	// Do, Undo or Merge, or from code they call). The call did nothing,
	// except that SetClean dropped the clean mark.
	ErrBusy = errors.New("undo: stack is running a command")

	// ErrGroupOpen is returned by Undo and Redo between BeginGroup and
	// EndGroup.
	ErrGroupOpen = errors.New("undo: group is open")

	// ErrNoGroup is returned by EndGroup and AbortGroup when no group
	// is open.
	ErrNoGroup = errors.New("undo: no group is open")

	// ErrHistoryLost is wrapped by the error of Undo, Redo, AbortGroup
	// or Group when a command failed and the document could not be
	// brought back to a recorded state. The whole undo and redo history
	// has been dropped and IsClean is false until the next SetClean. The
	// error also wraps the commands' own errors. When this happens in a
	// group, or a command panics there, every AbortGroup of a group
	// around it returns such an error too.
	ErrHistoryLost = errors.New("undo: document matches no step, history dropped")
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
		if n += sizeOf(c); n >= maxSize {
			break
		}
	}
	return n
}

// maxSize is the most that one step counts, 1 TiB: more than a command
// can hold, and small enough that sums of wrong sizes do not overflow.
const maxSize = 1 << 40

func sizeOf(c Command) int64 {
	if s, ok := c.(Sizer); ok {
		return min(max(s.Size(), 0), maxSize)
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
	// state, or -1 when no reachable state does. While a group with
	// commands is open, len(undo)+1 means "when the group has cleanKids
	// commands", that is, SetClean was called inside the group.
	clean     int
	cleanKids int

	noMerge bool   // the next recorded command must not merge
	grp     *group // the open group, or nil
	marks   []int  // for each open BeginGroup, len(grp.cmds) at that time
	lost    bool   // the history was lost since the outermost open BeginGroup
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

func (s *Stack) maxBytes() int64 {
	if s.opts.MaxBytes == 0 {
		return DefaultMaxBytes
	}
	return s.opts.MaxBytes
}

// Busy reports whether the stack is running a command, so that a method
// that would change it returns [ErrBusy].
func (s *Stack) Busy() bool { return s.busy }

// Do runs c and records it as the newest undo step (or, inside a group,
// as part of the group), discarding the redo history. If c.Do fails,
// nothing is recorded and the error is returned. If it panics, the
// document may be half changed, so the history is dropped as well, and
// the panic continues.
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
		s.measure(&s.undo[n-1])
		s.trim()
		s.notify()
		return
	}
	s.pushStep(c)
	s.noMerge = false
	s.notify()
}

// call runs f, which calls commands, with the stack marked busy. If f
// panics the document may be half changed, so the history is dropped.
func (s *Stack) call(f func() error) error {
	s.busy = true
	returned := false
	defer func() {
		s.busy = false
		if !returned {
			s.lose()
		}
	}()
	err := f()
	returned = true
	return err
}

func (s *Stack) merge(prev, next Command) (merged bool) {
	m, ok := prev.(Merger)
	if !ok {
		return false
	}
	s.call(func() error {
		merged = m.Merge(next)
		return nil
	})
	return merged
}

// measure asks for the size of st, a step in the history, again.
func (s *Stack) measure(st *step) {
	s.bytes -= st.size
	st.size = sizeOf(st.cmd)
	s.bytes += st.size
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
	if maxBytes := s.maxBytes(); maxBytes > 0 {
		b := s.bytes
		for i := 0; i < drop; i++ {
			b -= s.undo[i].size
		}
		for b > maxBytes && drop < len(s.undo)-1 {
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
// history is dropped and the error wraps [ErrHistoryLost] and both
// failures. If a command panics the history is dropped too, and the
// panic continues.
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
	s.measure(&s.redo[len(s.redo)-1])
	s.trim()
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
	s.measure(&s.undo[len(s.undo)-1])
	s.trim()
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

// run undoes (or redoes) c. A group whose rollback failed loses the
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
		s.lose()
		err = fmt.Errorf("%w: %w", ErrHistoryLost, err)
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
// pauses, so that the next edit undoes on its own. It does nothing while
// a command runs, so a cursor that the command itself moves does not end
// the run.
func (s *Stack) BreakMerge() {
	if !s.busy {
		s.noMerge = true
	}
}

// SetClean marks the current state as the saved one: call it after
// saving the document. IsClean then reports true until the document
// changes and again whenever undo or redo returns to this state.
// Commands recorded later do not merge into the one before the mark.
// Inside a group it marks the state half way through the group, which
// stays reachable only if nothing more is recorded in the group, or what
// is gets aborted.
//
// While a command runs the document is between two states, which cannot
// be marked. SetClean then returns [ErrBusy] and drops the mark there was,
// as what was saved is no longer the state it stands for: IsClean is false
// until the next SetClean that succeeds. If that changes IsClean, the
// functions registered with OnChange are called while the command runs.
func (s *Stack) SetClean() error {
	if s.busy {
		wasClean := s.IsClean()
		s.clean = -1
		if wasClean {
			s.notify()
		}
		return ErrBusy
	}
	if s.grp != nil && len(s.grp.cmds) > 0 {
		s.clean = len(s.undo) + 1
		s.cleanKids = len(s.grp.cmds)
	} else {
		s.clean = len(s.undo)
	}
	s.noMerge = true
	s.notify()
	return nil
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
// Every BeginGroup needs exactly one EndGroup or AbortGroup, which closes
// the innermost open group. When the whole group is made in one function,
// [Stack.Group] sees to that.
//
// Inside a group, commands are applied as they are recorded and may merge
// with each other, but not with one from before the BeginGroup. Undo and
// Redo return [ErrGroupOpen].
//
// BeginGroup returns [ErrBusy], and opens no group, while a command runs.
// It has no other error.
func (s *Stack) BeginGroup(label string) error {
	if s.busy {
		return ErrBusy
	}
	s.noMerge = true
	if s.grp != nil {
		s.marks = append(s.marks, len(s.grp.cmds))
		return nil
	}
	s.grp = &group{label: label}
	s.lost = false
	s.marks = append(s.marks[:0], 0)
	s.notify() // CanUndo and CanRedo are false now
	return nil
}

// EndGroup ends the innermost open group, keeping its commands. The
// outermost EndGroup records the group as one undo step, or nothing if no
// command was recorded in it. It returns [ErrNoGroup] when no group is
// open and [ErrBusy] while a command runs. It does not report a history
// lost inside the group, as it has nothing to revert.
func (s *Stack) EndGroup() error {
	if s.busy {
		return ErrBusy
	}
	if s.grp == nil {
		return ErrNoGroup
	}
	s.marks = s.marks[:len(s.marks)-1]
	if len(s.marks) > 0 {
		return nil
	}
	g := s.grp
	s.grp = nil
	s.noMerge = true
	if len(g.cmds) > 0 {
		// A clean mark at the group's last command (len(undo)+1) now
		// points just after the group, as intended. One further inside
		// can no longer be reached.
		if s.clean == len(s.undo)+1 && s.cleanKids != len(g.cmds) {
			s.clean = -1
		}
		s.pushStep(g)
	}
	s.notify()
	return nil
}

// AbortGroup ends the innermost open group and undoes the commands
// recorded since its BeginGroup, newest first: use it instead of EndGroup
// when an operation fails half way. The document is then as it was at
// the BeginGroup. Groups around it stay open with their commands, so a
// helper can abort its own group whatever its caller has open.
//
// The redo history does not come back: the first command recorded in the
// group discarded it.
//
// Do not defer AbortGroup to run after an EndGroup too: it would abort
// the caller's group, if there is one. Use [Stack.Group] for that.
//
// If one of the Undo calls fails, AbortGroup still undoes the rest of
// the group, drops the whole history, with what the groups around it
// hold, and returns an error that wraps [ErrHistoryLost] and the
// failures. If the history was already lost inside the outermost open
// group, by such a failure or a panic in a command, AbortGroup can only
// undo what was recorded since; the document is not as it was at the
// BeginGroup, and the error wraps ErrHistoryLost as well, for every
// AbortGroup until the outermost group closes. It returns [ErrNoGroup] when no group is open and [ErrBusy]
// while a command runs.
func (s *Stack) AbortGroup() error {
	if s.busy {
		return ErrBusy
	}
	if s.grp == nil {
		return ErrNoGroup
	}
	g, last := s.grp, len(s.marks)-1
	from := s.marks[last]
	cmds := g.cmds[from:]
	g.cmds = g.cmds[:from:from]
	s.marks = s.marks[:last]
	lost := s.lost
	if last == 0 {
		s.grp = nil
	}
	s.noMerge = true
	// With no commands, len(undo)+1 can be a state in the redo history.
	if len(cmds) > 0 && s.clean == len(s.undo)+1 && s.cleanKids > from {
		s.clean = -1
	}
	var errs []error
	s.call(func() error {
		for _, c := range slices.Backward(cmds) {
			if err := c.Undo(); err != nil {
				errs = append(errs, fmt.Errorf("undo %q: %w", c.Label(), err))
			}
		}
		return nil
	})
	clear(cmds)
	if len(errs) > 0 {
		s.lose()
		return fmt.Errorf("%w: %w", ErrHistoryLost, errors.Join(errs...))
	}
	s.notify()
	if lost {
		return fmt.Errorf("%w earlier in the group", ErrHistoryLost)
	}
	return nil
}

// Group calls f between BeginGroup(label) and EndGroup, so that what f
// records becomes one undo step. If f returns an error or panics, the
// group is aborted as by [Stack.AbortGroup], and Group returns f's error,
// joined with AbortGroup's if that fails as well, or lets the panic
// continue. The redo history is lost then too. Groups nest, so f may call helpers that use Group themselves;
// an error that f handles reverts only the helper's part. Groups that f
// leaves open are closed in the same way as f's; f must not end more
// groups than it begins. All of them are closed even if a command panics
// while they are aborted.
//
// Group returns [ErrBusy] without calling f while a command runs.
func (s *Stack) Group(label string, f func() error) (err error) {
	outer := len(s.marks)
	if err := s.BeginGroup(label); err != nil {
		return err
	}
	keep := false
	defer func() {
		if aerr := s.closeGroups(outer, keep); aerr != nil {
			err = errors.Join(err, aerr)
		}
	}()
	err = f()
	keep = err == nil
	return err
}

// closeGroups ends (keep) or aborts the innermost groups until n are
// open, also when closing one of them panics.
func (s *Stack) closeGroups(n int, keep bool) (err error) {
	if len(s.marks) <= n {
		return nil
	}
	// EndGroup and AbortGroup take their group off s.marks before they
	// call anything that can panic.
	defer func() {
		if rest := s.closeGroups(n, keep); rest != nil {
			err = errors.Join(err, rest)
		}
	}()
	if keep {
		return s.EndGroup()
	}
	return s.AbortGroup()
}

// Clear drops the whole undo and redo history without undoing anything:
// call it when the program replaces the document. The clean state stays:
// a clean document stays clean, and a modified one stays modified until
// the next SetClean. An open group stays open, now empty, so its EndGroup
// or AbortGroup still matches.
//
// Clear returns [ErrBusy], and drops nothing, while a command runs. It
// has no other error.
func (s *Stack) Clear() error {
	if s.busy {
		return ErrBusy
	}
	clean := -1
	if s.IsClean() {
		clean = 0
	}
	s.reset()
	s.clean = clean
	s.notify()
	return nil
}

// lose drops the history because the document may match no step in it.
func (s *Stack) lose() {
	s.reset()
	s.clean = -1
	s.lost = s.grp != nil
	s.notify()
}

// reset drops all steps and the commands of the open groups, which stay
// open.
func (s *Stack) reset() {
	clear(s.undo)
	clear(s.redo)
	s.undo, s.redo = s.undo[:0], s.redo[:0]
	s.bytes = 0
	if s.grp != nil {
		s.grp.cmds = nil
		clear(s.marks)
	}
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
