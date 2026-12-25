package filesync

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/text/glob"
)

// Limits and defaults.
const (
	// DefaultMaxEntries is how many files and folders one side may hold
	// when Options.MaxEntries is zero.
	DefaultMaxEntries = 1_000_000
	// DefaultKeepOld is how long replaced and deleted versions are kept
	// when Options.KeepOld is zero.
	DefaultKeepOld = 30 * 24 * time.Hour

	// maxDepth is how deep folders may be nested.
	maxDepth = 1000
)

// Errors returned by a Syncer, usually wrapped; test with errors.Is.
var (
	// ErrTooManyDeletes is matched by *DeleteError, also when it is about
	// files that would be replaced.
	ErrTooManyDeletes = errors.New("filesync: the sync would delete too many files")
	// ErrIncomplete means that some paths could not be synced; the rest
	// were. Result.Failed lists them. Syncing again tries them again.
	ErrIncomplete = errors.New("filesync: some paths could not be synced")
	// ErrStalePlan is returned by Apply for a plan that another Syncer
	// made, or that was made before the last Apply. Make a new plan.
	ErrStalePlan = errors.New("filesync: the plan is out of date")
	// ErrOverlap means the two folders are the same, or one is inside the
	// other, or the state file is inside one of them.
	ErrOverlap = errors.New("filesync: the folders or the state file overlap")
	// ErrOtherPair means the state file belongs to two other folders.
	ErrOtherPair = errors.New("filesync: the state file belongs to other folders")
	// ErrState means the state file is damaged. It can be deleted: the next
	// sync then deletes nothing, and keeps both versions of files that
	// differ. If a sync was interrupted before, see ErrLeftover.
	ErrState = errors.New("filesync: the state file is damaged")
	// ErrTooLarge means a folder holds more than Options.MaxEntries files
	// and folders, or folders nested too deeply.
	ErrTooLarge = errors.New("filesync: folder is too large")
	// ErrKeepOld means that old versions cannot be kept, for example
	// because ".filesync-old" is a file or a link, or because the folder
	// cannot be written to. Nothing was changed.
	ErrKeepOld = errors.New("filesync: old versions cannot be kept")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("filesync: syncer is closed")
)

// Reasons why a path was left alone: the Err of a Problem, possibly
// wrapped.
var (
	// ErrLink: a symbolic link. Links are not followed or copied.
	ErrLink = errors.New("filesync: symbolic link")
	// ErrSpecial: neither a file nor a folder, such as a device, a named
	// pipe or a Windows junction.
	ErrSpecial = errors.New("filesync: not a file or folder")
	// ErrName: the other side cannot hold a file of this name, or this side
	// cannot open it, as Windows with a file named "aux" that another system
	// made. Also a "._" file where macOS uses such names for its own.
	ErrName = errors.New("filesync: name not possible on one of the sides")
	// ErrNameClash: the other side treats this name and that of a
	// neighbour as the same ("Readme" and "README").
	ErrNameClash = errors.New("filesync: name is the same as another one on the other side")
	// ErrNotEmpty: a folder deleted on one side still holds something on
	// the other that is not synced, such as ignored files.
	ErrNotEmpty = errors.New("filesync: deleted folder still holds files that are not synced")
	// ErrDiskFull: there was no room for the file. Smaller ones may have
	// been synced all the same.
	ErrDiskFull = errors.New("filesync: disk is full")
	// ErrKept: a file, or its old version, that was to be deleted here stays
	// for now, with what was to take its place. The other side may have moved
	// it to a file or folder that cannot be read; Result.Failed names that
	// too.
	ErrKept = errors.New("filesync: kept, as it may have been moved to a file that cannot be read")
	// ErrLeftover: a temporary file of another pair of folders, which may
	// be syncing now or was interrupted. If that pair, or its state file,
	// is gone, a file with "-h" in its name may be the only copy of a
	// change: look at it before you delete it.
	ErrLeftover = errors.New("filesync: temporary file of another sync")
	// ErrChanged: the path changed while it was looked at or copied, or
	// since the plan was made. The next sync handles it.
	ErrChanged = errors.New("filesync: changed during the sync")
)

// DeleteError says that a sync was stopped before it changed anything,
// because it would delete or replace suspiciously many files. It matches
// ErrTooManyDeletes. Show the user the plan, set Plan.AllowDeletes if they
// agree, and call Apply.
type DeleteError struct {
	// Side is the folder that would lose files.
	Side Side
	// Emptied means that the other folder is empty now, as when a drive is
	// not mounted, or that 3 or more files are missing there and none of the
	// others is as it was.
	Emptied bool
	// Unmarked means that the other folder lacks the marker that the last
	// sync left at its top. So it may be another folder or an older copy, as
	// when a second drive is mounted at the same path, or was restored from a
	// backup, or somebody deleted the marker. If it is not Emptied too,
	// Deletes and Replaces are what Side would lose because of it, with files
	// that were only moved. An Emptied folder that has its marker was most
	// likely emptied by the user.
	//
	// Unmarked is also false while no marker is expected yet: before the
	// first sync with this version over a state file of 0.4, before the
	// first Apply, and where none could be written. An Emptied folder may
	// then just not be mounted. That first sync cannot check its folders,
	// so run it with the right ones in place.
	//
	// If the user says that it is the right folder, AllowDeletes gives it a
	// new marker. If that cannot be written just then, as when the disk is
	// full, the next sync asks again. If it is not the right folder, but is to
	// be synced from now on, close the Syncer and delete the state file: the
	// next sync then deletes and replaces nothing.
	Unmarked bool
	// Deletes is how many files Side would lose, Known how many files
	// the two folders shared at the last sync.
	Deletes, Known int
	// Replaces is how many files on Side would be replaced, if that is a
	// reason for the stop, else 0.
	Replaces int
	// Limit is the limit that Replaces is over, or Deletes if Replaces is 0.
	// It is 0 when Emptied or Unmarked.
	Limit int
}

// Error returns the error message.
func (e *DeleteError) Error() string {
	if e.Emptied {
		return fmt.Sprintf("filesync: folder %v holds none of its files as they were, so %d of %d files would be deleted from folder %v", e.Side.other(), e.Deletes, e.Known, e.Side)
	}
	if e.Unmarked {
		return fmt.Sprintf("filesync: folder %v is not as the last sync left it, or another one: its marker is missing or old; because of it, of %d files %d would be deleted from folder %v and %d replaced (if it is the right folder and these changes are wanted, set Plan.AllowDeletes)",
			e.Side.other(), e.Known, e.Deletes, e.Side, e.Replaces)
	}
	if e.Replaces > 0 {
		return fmt.Sprintf("filesync: %d of %d files would be replaced in folder %v; the limit is %d", e.Replaces, e.Known, e.Side, e.Limit)
	}
	return fmt.Sprintf("filesync: %d of %d files would be deleted from folder %v; the limit is %d", e.Deletes, e.Known, e.Side, e.Limit)
}

// Unwrap returns ErrTooManyDeletes.
func (e *DeleteError) Unwrap() error { return ErrTooManyDeletes }

// Side names one of the two folders.
type Side int

// The two folders, in the order they were given to New.
const (
	A Side = iota
	B
)

func (s Side) other() Side { return 1 - s }

// String returns "A" or "B".
func (s Side) String() string {
	if s == A {
		return "A"
	}
	return "B"
}

// Op is what an Action does.
type Op int

// The operations. In each, Action.Side is the folder that changes.
const (
	// Mkdir makes the folder Path.
	Mkdir Op = iota
	// Copy copies the file Path from the other side, where there was none.
	Copy
	// Replace replaces the file Path with the other side's newer version.
	Replace
	// Delete deletes the file Path, which was deleted on the other side.
	Delete
	// Rmdir removes the folder Path once it is empty.
	Rmdir
	// Rename gives the file or folder Path the name NewPath, because the
	// other side changed only the spelling of its name (upper and lower
	// case, or composed and decomposed accents).
	Rename
	// Conflict renames the file Path to NewPath, because the other side
	// has a different new version or a folder of that name. Copy actions
	// then bring both versions to both sides.
	Conflict
	// Restore puts back Path, which an interrupted sync had moved aside. It
	// also brings back an old version as the conflict copy NewPath, when a
	// program that still had the file open changed it after it was replaced
	// or deleted.
	Restore
)

// String returns the operation's name in lower case.
func (o Op) String() string {
	names := [...]string{"mkdir", "copy", "replace", "delete", "rmdir", "rename", "conflict", "restore"}
	if o < 0 || int(o) >= len(names) {
		return fmt.Sprintf("op %d", int(o))
	}
	return names[o]
}

// Action is one step of a plan.
type Action struct {
	Op   Op
	Side Side // the folder that changes
	// Path is relative to the folder, with '/' between names.
	Path string
	// NewPath is the new path for Rename and Conflict, and for a Restore
	// that made a conflict copy, otherwise empty.
	// Apply may number a conflict copy differently when the name was taken
	// in the meantime; Result.Done has the name it used.
	NewPath string
	// Size is the file's size in bytes, 0 for folders. For Copy and
	// Replace it is the size of the new version.
	Size int64
}

// String returns the action as readable text, such as "copy A notes/a.txt".
func (a Action) String() string {
	s := fmt.Sprintf("%v %v %s", a.Op, a.Side, a.Path)
	if a.NewPath != "" {
		s += " to " + a.NewPath
	}
	return s
}

// Problem is a path that was left alone, and why.
type Problem struct {
	Side Side
	Path string // relative to the folder, with '/' between names; "" is the folder itself
	Err  error
}

// Error returns the problem as readable text.
func (p Problem) Error() string { return fmt.Sprintf("%v %s: %v", p.Side, p.Path, p.Err) }

// Unwrap returns Err.
func (p Problem) Unwrap() error { return p.Err }

// Plan is what a sync would do, made by Syncer.Plan. It is for one Apply
// of the same Syncer. Apart from AllowDeletes its fields are for reading:
// changing them does not change what Apply does.
type Plan struct {
	// Actions are the changes, in the order Apply makes them.
	Actions []Action
	// Skipped are paths that are left alone by rule (links, special files,
	// names the other side cannot hold), on both sides.
	Skipped []Problem
	// Failed are paths left alone because they could not be read or were
	// changing. Nothing under them is changed on either side.
	Failed []Problem
	// Deletes is how many files each side would lose, indexed by A and B.
	// A file that was moved, so that its content stays, does not count.
	Deletes [2]int
	// Replaces is how many files on each side would be replaced, indexed
	// by A and B. Unlike Deletes, and unlike what Options.MaxReplaces
	// limits, it counts a file whose content moves to another name.
	Replaces [2]int
	// Stop is why Apply will refuse the plan while AllowDeletes is false,
	// or nil.
	Stop *DeleteError
	// AllowDeletes lets Apply go on in spite of Stop, whatever the reason.
	// Set it only after the user has seen what would be deleted or replaced.
	AllowDeletes bool
	// Recovery means that an interrupted sync left files moved aside, or
	// that old versions were changed; see Restore. The plan only puts those
	// back; apply it and plan again. Sync does both.
	Recovery bool

	owner *Syncer
	gen   uint64
	steps []*step
	temps [2][]string // unfinished copies to remove
	over  []aside     // of the journal: the files that are not aside any more
	// elsewhere are the entries about a folder that is not there now.
	elsewhere []aside
	found     [2][]string // markers
	marks     [2]mark     // what the state expects
	marked    [2]bool     // whether the folders have it
	dropped   []string    // paths whose records go first
	spared    []string    // the same, but not if the plan is refused
	// doubted are records that are written first, with dropped; see
	// planner.unconfirmed.
	doubted map[string]*record
	// Moves that the state is to remember, and those that are over.
	addMoved, delMoved []moved
	roots              [2]node
}

// Empty reports whether the plan changes no file or folder.
func (p *Plan) Empty() bool { return len(p.Actions) == 0 }

// Result is what a sync did.
type Result struct {
	// Done are the changes made, in order.
	Done []Action
	// Skipped are the paths left alone by rule, as in Plan.
	Skipped []Problem
	// Failed are the paths that could not be synced this time. When there
	// are any, the error is ErrIncomplete.
	Failed []Problem
	// Bytes is how many bytes of file content were copied.
	Bytes int64
}

// Stage is what a sync is doing, for Progress.
type Stage int

// The stages, in the order they happen.
const (
	Scanning  Stage = iota // listing the folders
	Comparing              // reading files that may have changed
	Applying               // changing the folders
)

// Progress is given to Options.OnProgress.
type Progress struct {
	Stage Stage
	Side  Side
	Path  string // the file or folder being worked on
	// Done and Total count actions while Applying. While Scanning and
	// Comparing, Done counts the paths seen so far and Total is 0.
	Done, Total int
	// Bytes and TotalBytes count content to be copied, while Applying.
	Bytes, TotalBytes int64
}

// Options configure New. A nil *Options means all defaults.
type Options struct {
	// Ignore names files and folders to leave alone on both sides, by the
	// rules of .gitignore files. Paths are relative to the folders. Nil
	// ignores nothing. A file that was synced before and is ignored now
	// stays as it is on both sides. When it is no longer ignored, it is
	// synced like a new one: deletions in between are not brought over. The caller must not add rules while a
	// Syncer uses it.
	Ignore *glob.Ignore
	// MaxDeletes is how many files a sync may delete from one side without
	// asking. Zero means a tenth of the files the folders shared at the
	// last sync, but at least 10 and at most 100. Negative means no limit;
	// a folder that has become empty still stops the sync.
	MaxDeletes int
	// MaxReplaces is how many files a sync may replace on one side without
	// asking. Zero means half of the files the folders shared at the last
	// sync, but at least 20. Negative means no limit. A file does not count
	// if its content goes to another name, as in a row of log files.
	MaxReplaces int
	// KeepOld is how long versions that a sync replaced or deleted are
	// kept, in the folder ".filesync-old" on their side. It takes at least
	// three later syncs before one is removed, so they stay longer where
	// syncs are rare. Zero means DefaultKeepOld. Negative means that they are not kept; then what a
	// program writes to a file it still has open after the file was
	// replaced is lost. As a file could have been moved to a folder that
	// cannot be listed now, deletions then wait until it can, and so do
	// replacements that may be such moves; see ErrKept.
	// Leave out with Ignore what can never be listed. That does not concern
	// "lost+found", trash folders and the like at the top of a drive.
	KeepOld time.Duration
	// Checksum reads every file on every sync, instead of only those whose
	// size or times changed. A file that was damaged on disk then counts as
	// changed and goes to the other side; the good version there is kept as
	// an old version.
	Checksum bool
	// MaxEntries is how many files and folders one side may hold. Zero
	// or negative means DefaultMaxEntries.
	MaxEntries int
	// OnProgress is called on the goroutine of the running Plan, Apply or
	// Sync, at least once per path and megabyte. It must not call methods
	// of the Syncer. Nil means none.
	OnProgress func(Progress)
}

// Folder is one side of a sync. Dir makes one from a local folder. The
// interface cannot be implemented outside this package yet.
//
// What the package documentation says of disks and file systems is about
// folders made by Dir. Other kinds, when added, say what differs.
type Folder interface {
	// id identifies the folder in the state file.
	id() string
	// open starts a run.
	open() (tree, error)
	// overlaps reports whether the folder is, holds, or is inside o, and
	// whether path (a file outside any Folder) is inside it.
	overlaps(o Folder) (bool, error)
	contains(path string) (bool, error)
}

// Syncer keeps two folders in step. Its methods may be called from any
// goroutine; they run one at a time.
type Syncer struct {
	folders [2]Folder
	opt     Options

	mu     sync.Mutex
	st     *state
	gen    uint64
	closed bool
	// stuck are the files that the last Apply was to put back and could
	// not, by side and path.
	stuck map[heldAt]error

	now          func() time.Time      // for tests
	wrap         func(Side, tree) tree // for tests
	beforeCommit func() error          // for tests
	onUnsure     func()                // for tests; see stamp.unsure
	maxBatch     int                   // for tests; 0 is batchFiles
}

// New prepares to sync the folders a and b. statePath is a file where the
// Syncer remembers what the folders had in common after the last sync; it
// is made if it does not exist, and must be outside both folders. Each pair
// of folders needs its own. It is locked while the Syncer is open: New
// returns an error matching kv.ErrLocked when it is in use.
//
// The first sync of a pair deletes nothing: files that are on one side only
// are copied, and both versions of files that differ are kept.
//
// Errors include ErrOverlap, ErrOtherPair and ErrState. Close the Syncer
// after use.
func New(a, b Folder, statePath string, opt *Options) (*Syncer, error) {
	if a == nil || b == nil {
		return nil, errors.New("filesync: nil Folder")
	}
	s := &Syncer{folders: [2]Folder{a, b}, now: time.Now}
	if opt != nil {
		s.opt = *opt
	}
	if s.opt.MaxEntries <= 0 {
		s.opt.MaxEntries = DefaultMaxEntries
	}
	over, err := a.overlaps(b)
	if err != nil {
		return nil, err
	}
	if over {
		return nil, fmt.Errorf("%w: %s and %s", ErrOverlap, a.id(), b.id())
	}
	for _, f := range s.folders {
		in, err := f.contains(statePath)
		if err != nil {
			return nil, err
		}
		if in {
			return nil, fmt.Errorf("%w: %s is inside %s", ErrOverlap, statePath, f.id())
		}
	}
	s.st, err = openState(statePath, a.id(), b.id())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Close closes the state file. It waits for a running Plan, Apply or Sync.
func (s *Syncer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	s.closed = true
	return s.st.close()
}

// Plan compares the folders and returns what Apply would do. It is a dry
// run: it reads the folders and the state file and writes nothing.
//
// When the plan deletes suspiciously many files, Plan.Stop says so; that is
// not an error here. The error is not nil when the folders cannot be
// compared at all: a folder is missing, ctx ended, ErrTooLarge.
func (s *Syncer) Plan(ctx context.Context) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plan(ctx)
}

// Apply does what a plan of this Syncer says. A path that has changed since
// the plan was made is left alone and reported in Result.Failed; Apply never
// does more than the plan shows.
//
// Errors: *DeleteError when the plan has a Stop and AllowDeletes is not
// set, and ErrStalePlan for a plan that was used, is older than the last
// Apply, or came from another Syncer; both before anything was changed.
// ErrIncomplete when some paths could not be synced; it matches ErrDiskFull
// too if that was a reason. When ctx ends, Apply stops with its error; the
// Result has what was done, and the next sync goes on from there.
func (s *Syncer) Apply(ctx context.Context, p *Plan) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apply(ctx, p)
}

// Sync makes a plan and applies it. Errors are those of Plan and Apply;
// after a *DeleteError nothing was changed: call Plan, show it to the user,
// and Apply it with AllowDeletes.
func (s *Syncer) Sync(ctx context.Context) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stuck = nil // try again
	var restored []Action
	for i := 0; ; i++ {
		p, err := s.plan(ctx)
		if err != nil {
			return &Result{Done: restored}, err
		}
		r, err := s.apply(ctx, p)
		if r == nil {
			r = &Result{}
		}
		r.Done = append(restored, r.Done...)
		// What could not be put back is reported by the next plan, which
		// syncs the rest.
		if err != nil && !(p.Recovery && errors.Is(err, ErrIncomplete)) || !p.Recovery || i == 3 {
			return r, err
		}
		restored = r.Done
	}
}
