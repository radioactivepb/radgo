package filesync

import (
	"context"
	"io"
	"io/fs"
	"math"
	"path"
	"strings"
	"time"
)

type kind uint8

const (
	kindNone kind = iota
	kindFile
	kindDir
	kindLink
	kindSpecial
)

// node is what a side says about one path, without following links.
type node struct {
	name  string
	kind  kind
	size  int64
	mtime int64 // Unix nanoseconds
	ctime int64 // change time in Unix nanoseconds, or 0 where there is none
	// id is the file's number on its file system, or 0 where there is none
	// that stays the same. It tells apart two files with the same size and
	// times, say after their folders were swapped.
	id uint64
	// loose means that the file system makes up its file numbers as it goes,
	// so that same may not know a file by another spelling of its name.
	loose bool
	perm  fs.FileMode
	ref   any   // the tree's own handle for same
	err   error // for a list entry of no kind: why it could not be looked at; for a folder: why not listed
}

// sameStamp reports whether the file looks untouched.
func (n node) sameStamp(m node) bool {
	return n.kind == m.kind && n.size == m.size && n.mtime == m.mtime && n.ctime == m.ctime && n.id == m.id
}

// tree is one side during a run. Paths are relative to the top folder,
// slash-separated, "" for the top itself. No method follows a symbolic
// link. A path that does not exist gives an error matching fs.ErrNotExist.
type tree interface {
	// list returns every entry of a folder, or an error: never a part of
	// them without one.
	list(dir string) ([]node, error)
	lstat(p string) (node, error)
	// same reports whether two nodes are one file or folder on disk.
	same(a, b node) bool
	// open opens the file p for reading if it still is want, else returns
	// ErrChanged.
	open(p string, want node) (source, error)
	// warm is called with files that are about to be read. Some systems let
	// the first one who reads a file wait, and many at once wait hardly
	// longer. Files that cannot be opened are left out, and so are those that
	// are left when ctx is done.
	warm(ctx context.Context, files []string)
	// create makes a new file and fails with fs.ErrExist if there is
	// something. With exact, the file gets perm; without, perm less the
	// umask.
	create(p string, perm fs.FileMode, exact bool) (sink, error)
	// move renames, and fails with fs.ErrExist rather than replace.
	move(from, to string) error
	// swap exchanges two files in one step, or returns an error matching
	// errors.ErrUnsupported and does nothing.
	swap(a, b string) error
	// remove removes a file, never a folder.
	remove(p string) error
	mkdir(p string, perm fs.FileMode) error
	// rmdir removes an empty folder, never a file.
	rmdir(p string) error
	// flush makes the content of open files durable: of sinks after their
	// finish, and of sources. The errors are in the order of the files. For
	// a source, an error means that it may not be durable.
	flush(files []io.Closer) []error
	// syncDirs makes the names in folders durable.
	syncDirs(dirs []string) []error
	// volume tells the file systems of folders apart, where it can.
	volume(dir string) uint64
	// clock returns the file system's time in Unix nanoseconds, which may be
	// far from ours. It makes and removes the file name to find out.
	clock(name string) (int64, error)
	// checkName returns an error matching ErrName for a name that this
	// side cannot hold.
	checkName(name string) error
	// sidecars reports whether the system keeps what the file system has no
	// place for, such as extended attributes, in files of its own: macOS
	// makes a "._x" beside x, and moves and removes it with x.
	sidecars() bool
	close() error
}

// source is a file being read.
type source interface {
	io.ReadCloser
	// unchanged returns ErrChanged unless the open file still has the size
	// and times it was opened with and is still the file at its path.
	unchanged() error
}

// sink is a file being written.
type sink interface {
	io.WriteCloser
	// finish sets the permissions and the time.
	finish(mtime int64) error
	// done closes the file and returns its node. It comes after flush.
	done() (node, error)
}

// Names of our own files. Everything that starts with reserved is left out
// of the sync.
const (
	reserved = ".filesync-"
	oldName  = ".filesync-old"
)

func isReserved(name string) bool { return strings.HasPrefix(name, reserved) }

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

// stamp is how a synced file looked on one side when its content was known.
type stamp struct {
	size, mtime, ctime int64
	id                 uint64
	// seen is 0 when the file is settled: any later change is sure to change
	// its times too. Until then a change may go unnoticed, because it can
	// fall in the same clock tick as the one before it, and the file is read
	// again on the next run. Then seen is a time (Unix nanoseconds, our
	// clock) at which the file already looked like this and reading its
	// content had not begun; for a file we wrote, when it was in place. Or it
	// is readAgain.
	seen int64
	// unsure means that the file could not be made durable, so a power cut
	// may still take it away or damage it. Until it is settled, its absence
	// is then not taken for a deletion, nor a change for an edit that may
	// replace the only good copy.
	unsure bool
}

const (
	// settleAfter is longer than the coarsest time step of a file system
	// (2 seconds on FAT). A file that still looks the same this long after
	// it was read has not been changed in the tick in which it was read.
	settleAfter = 3 * time.Second
	// oldEnough is how old a file must be, by its file system's clock, for
	// its last tick to be over for sure.
	oldEnough = time.Minute
)

// newStamp returns the stamp of a file whose content was read from the time
// seen on. It is not settled; see executor.settle.
func newStamp(n node, seen time.Time) stamp {
	return stamp{size: n.size, mtime: n.mtime, ctime: n.ctime, id: n.id, seen: seen.UnixNano()}
}

// readAgain is a stamp.seen for a file whose content is not known to be that
// of the record, though its size and time are. Unlike doubt, it keeps them:
// they tell which files may have been moved over this one.
const readAgain = -1

// noTime is a time that no file has.
const noTime = math.MinInt64

// doubt makes s look like no file, so that the next run reads the file. It
// is for when another file may have come to the place of the one that s is
// about, because times and size alone need not tell the two apart.
func (s *stamp) doubt() { s.mtime = noTime }

// looksLike reports whether a file still has the stamp's size and times.
func (s stamp) looksLike(n node) bool {
	return s.size == n.size && s.mtime == n.mtime && s.ctime == n.ctime && s.id == n.id
}
