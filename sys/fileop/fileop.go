// Package fileop copies, moves and removes files and folders the way a
// file manager does: with progress, cancellation and a choice when the
// destination already exists.
//
//	err := fileop.Copy(ctx, []string{"/home/me/a.txt", "/home/me/Photos"}, "/mnt/backup", &fileop.Options{
//		OnConflict: func(dst string, isDir bool) (fileop.Resolution, bool) {
//			return fileop.KeepBoth, true // "a (2).txt", for this and every later conflict
//		},
//		OnProgress: func(p fileop.Progress) {
//			fmt.Printf("%s %d/%d bytes\n", p.Name, p.BytesDone, p.BytesTotal)
//		},
//	})
//
// Copy and Move take several sources and one destination folder; each
// source keeps its base name there. Before any work they count the files
// and bytes so progress has a total. When a destination already exists
// Options.OnConflict picks a Resolution: Replace (overwrite a file, merge
// into a folder), KeepBoth (write "name (2).ext"), Skip or Cancel.
// Copying or moving into the source's own folder makes a duplicate named
// like KeepBoth (Copy) or does nothing (Move), as Dolphin and Nautilus do.
//
// Move renames when it can. When the rename fails because source and
// destination are on different file systems it copies and then removes
// the source. Merging a folder into an existing one renames entry by
// entry, copying only what has to cross file systems.
//
// What Copy copies: regular files with their permission bits (made
// writable for the owner) and modification time, and folders (made
// readable, writable and searchable for the owner; their modification
// time is not kept). Symbolic links to files are followed
// and the target's content is copied; symbolic links to folders and
// dangling links are skipped, so link loops cannot make a copy endless.
// Sockets, devices, named pipes and Windows junctions or other reparse
// points are skipped. Ownership, extended attributes, ACLs and sparse
// regions are not copied. When Move has to copy, it recreates symbolic
// links as links instead, and refuses (ErrNotMovable) a source holding a
// socket, named pipe, device or reparse point, so removing the source
// never loses anything.
//
// How data is kept safe:
//   - Each file is written to a temporary file in the destination folder
//     and renamed into place, so replacing a file keeps the old one
//     until the new one is complete, and a link at the destination is
//     replaced, never written through.
//   - Replacing an item of another type (a file with a folder, or a
//     link) first moves the old item into a hidden folder next to it;
//     it is removed once the new item is complete and put back if the
//     operation fails or is cancelled.
//   - Merging never writes through a link inside the destination: a
//     folder or file meeting such a link is written next to it as with
//     KeepBoth, and a link meeting it replaces it (see Replace).
//   - A destination that is the source itself (through a linked folder
//     or a hard link) is treated as the source's own folder.
//     ErrIntoItself is checked on paths and then by file identity over
//     the whole source tree, so a destination reached through a bind
//     mount, a macOS firmlink, another letter case or a Windows subst
//     drive is refused too.
//   - When Move has to copy, it syncs each copied file and (except on
//     Windows) each destination folder it wrote to disk, and removes the
//     sources only after the whole top-level source is in place. A source
//     file changed since it was copied is kept (ErrSourceChanged), and so
//     is a folder that gained new entries.
//
// Cancelling the context stops the operation between chunks (at most
// Options.BufferSize bytes) and removes the partly written file. Files
// already finished stay where they are (a folder copied part-way stays
// too, so a retry meets it as a conflict); a Move that is cancelled
// leaves each source either moved or still in place, never both missing.
// A panic or runtime.Goexit in a callback is treated like a failure: the
// partly written file is removed and a replaced item is put back.
//
// Temporary names: files are written as ".fileop-N" and items being
// replaced are kept in a ".fileop-old-N" folder, both next to the
// destination. Only a killed process, a power cut, or a restore that
// fails after a panic in a callback leaves them behind; a
// ".fileop-old-N/old" then holds the user's old item.
//
// Known limits: the standard library has no rename that refuses to
// replace, so a destination created by another process between the
// existence check and the rename can be replaced. Every step works on
// paths, so the package is not safe against hostile changes made to
// either tree while it runs: do not run it with more privilege than the
// owners of both trees. Copy follows links to files by design, so
// copying an untrusted tree can read any file the caller can read.
//
// # Status
//
// Experimental: tested on Linux only (cross-device moves are simulated
// there). The cross-device fallback on Windows (ERROR_NOT_SAME_DEVICE)
// and macOS, Windows rename rules (read-only or open files, junctions)
// and real removable or network file systems have not been checked on a
// real system. A cross-device Move drops what a copy does not carry
// (ownership, extended attributes, ACLs; on macOS also Finder tags,
// quarantine flags and resource forks) before it removes the source.
package fileop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Resolution is the answer to "the destination already exists".
type Resolution int

// Resolutions, as returned by Options.OnConflict.
const (
	// Replace overwrites an existing file, or merges into an existing
	// folder. A file replacing a folder, or a folder replacing a file,
	// takes the place of what was there, which is kept until the new item
	// is complete (see the package doc).
	//
	// Replace removes only what the caller was asked about. Inside a
	// merged folder, items of the same kind (file over file, link over
	// link) are overwritten without asking again, but an item of another
	// kind (a file, folder or link against one of the other two) is
	// written next to it as with KeepBoth. The same holds for a
	// remembered answer (applyAll true): a later conflict between items
	// of different kinds is resolved as KeepBoth without asking, so a
	// "Replace all" given for files never removes a folder, nor the other
	// way round.
	Replace Resolution = iota
	// KeepBoth writes the new item as "name (2).ext" (see UniqueName).
	KeepBoth
	// Skip leaves the destination alone and goes on with the next source.
	Skip
	// Cancel stops the whole operation; Copy and Move return an error
	// wrapping context.Canceled.
	Cancel
)

// Progress is reported through Options.OnProgress after each chunk and
// each finished file.
type Progress struct {
	// Name is the base name of the file being processed.
	Name string
	// FilesDone and FilesTotal count regular files. For Remove they
	// count the paths given instead.
	FilesDone, FilesTotal int
	// BytesDone and BytesTotal are in bytes of file content. Skipped and
	// renamed files count as done. Remove reports no bytes.
	BytesDone, BytesTotal int64
}

// DefaultBufferSize is the copy buffer size in bytes used when
// Options.BufferSize is zero. It is also how much is copied between
// progress reports and cancellation checks.
const DefaultBufferSize = 1 << 20

// Options configures Copy, Move and Remove. A nil *Options means all
// defaults.
type Options struct {
	// OnConflict is called when a destination exists. Returning
	// applyAll true reuses the resolution for every later conflict of
	// the same kind (file or folder) in this operation. Nil means
	// KeepBoth for every conflict.
	OnConflict func(dst string, isDir bool) (res Resolution, applyAll bool)
	// OnProgress is called with the running totals. Nil means none.
	OnProgress func(Progress)
	// BufferSize is the copy buffer size in bytes. Zero means
	// DefaultBufferSize.
	BufferSize int
}

// ErrIntoItself is returned when the destination folder is a source
// folder or lies inside one.
var ErrIntoItself = errors.New("fileop: cannot copy or move a folder into itself")

// ErrNotMovable is returned by Move when a source has to be copied to
// another file system and holds a socket, named pipe, device or Windows
// reparse point. Nothing is removed for that source; when it is a folder
// merged into an existing one, entries before it may already be copied.
var ErrNotMovable = errors.New("fileop: cannot move a special file to another file system")

// ErrLinkToReplaced is returned by Move when Replace would put a
// symbolic link in place of an item its chain of links leads to (the
// item itself, a link on the way, or something inside it), which would
// leave a link to itself and lose the item or the old link's target.
// Nothing is changed for that source.
var ErrLinkToReplaced = errors.New("fileop: cannot replace an item with a link to it")

// ErrSourceChanged is returned by Move when a source that had to be
// copied to another file system changed while it was copied. The source
// is kept, next to its copy.
var ErrSourceChanged = errors.New("fileop: source changed while it was moved")

// rename is os.Rename; tests replace it to simulate EXDEV.
var rename = os.Rename

// syncFolder is syncDir; tests replace it to see when folders are synced.
var syncFolder = syncDir

// Copy copies each source (a file or a folder tree) into the folder
// destDir, which must exist. It returns ErrIntoItself (wrapped, naming
// the source) when destDir is inside a source folder, an error wrapping
// ctx.Err() when ctx is cancelled, an error wrapping context.Canceled
// when OnConflict returns Cancel, and otherwise the first file system
// error, as an *fs.PathError or *os.LinkError. Callbacks run on the
// calling goroutine.
func Copy(ctx context.Context, srcs []string, destDir string, opt *Options) error {
	return run(ctx, false, srcs, destDir, opt)
}

// Move moves each source into the folder destDir, which must exist. It
// renames where it can and otherwise copies and then removes the source.
// Errors and callbacks are as for Copy; in addition it returns an error
// wrapping ErrNotMovable or ErrSourceChanged as described in the package
// doc.
func Move(ctx context.Context, srcs []string, destDir string, opt *Options) error {
	return run(ctx, true, srcs, destDir, opt)
}

// Remove removes each path and everything under it, like os.RemoveAll.
// A path that does not exist is not an error. OnProgress counts paths:
// it is called before each one and once at the end; OnConflict and
// BufferSize are not used. It stops between paths when ctx is
// cancelled, returning an error wrapping ctx.Err().
func Remove(ctx context.Context, paths []string, opt *Options) error {
	var o Options
	if opt != nil {
		o = *opt
	}
	report := func(i int, name string) {
		if o.OnProgress != nil {
			o.OnProgress(Progress{Name: name, FilesDone: i, FilesTotal: len(paths)})
		}
	}
	for i, p := range paths {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
		}
		report(i, filepath.Base(p))
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	report(len(paths), "")
	return nil
}

type op struct {
	move bool
	opt  Options
	prog Progress
	all  map[bool]Resolution // isDir -> remembered answer
	buf  []byte
	// destInfo is the Stat of the destination folder. A source folder
	// that is the same folder is never descended into.
	destInfo fs.FileInfo
	// syncDirs are the destination folders a cross-device Move wrote
	// into; they are synced before the sources are removed.
	syncDirs map[string]bool
	// pending lists, in the order to remove them (children before
	// their folder), the sources a Move copied instead of renaming. They
	// are removed only after the whole top-level source is in place.
	pending []copied
}

// copied is a Move source that was copied, with its Lstat from before
// the copy, so a source changed meanwhile is not removed.
type copied struct {
	path string
	info fs.FileInfo
}

func run(ctx context.Context, move bool, srcs []string, destDir string, opt *Options) error {
	o := &op{move: move, all: map[bool]Resolution{}}
	if opt != nil {
		o.opt = *opt
	}
	if o.opt.BufferSize <= 0 {
		o.opt.BufferSize = DefaultBufferSize
	}
	dest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	realDest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	destInfo, err := os.Stat(realDest)
	if err != nil {
		return err
	}
	o.destInfo = destInfo
	abs := make([]string, 0, len(srcs))
	for _, s := range srcs {
		a, err := filepath.Abs(s)
		if err != nil {
			return err
		}
		if err := intoItself(a, dest, realDest); err != nil {
			return err
		}
		abs = append(abs, a)
	}
	for _, s := range abs {
		n, b, err := measure(s, destInfo)
		if err != nil {
			if errors.Is(err, ErrIntoItself) {
				return fmt.Errorf("fileop: %s: %w", s, ErrIntoItself)
			}
			return err
		}
		o.prog.FilesTotal += n
		o.prog.BytesTotal += b
	}
	o.report()
	for _, s := range abs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
		}
		o.pending = o.pending[:0]
		if err := o.one(ctx, s, dest); err != nil {
			return err
		}
		if err := o.removeCopied(); err != nil {
			return err
		}
	}
	return nil
}

// intoItself returns an error wrapping ErrIntoItself when the folder
// dest (resolved: realDest) is the source a or lies inside it, comparing
// paths. This is the fast check; measure then compares file identities
// over the whole source tree, which also catches aliases that are not
// symbolic links (bind mounts, macOS firmlinks, case variants of a path
// on a case-insensitive volume, Windows subst drives).
//
// A source that is a symbolic link is never a folder to Copy or Move:
// Copy skips a link to a folder and Move moves the link itself, so a link
// source is never refused.
func intoItself(a, dest, realDest string) error {
	li, err := os.Lstat(a)
	if err != nil {
		return err
	}
	if li.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	// Compare resolved paths too, so a link to a folder inside the source
	// given as destination cannot make the copy recurse into itself.
	realSrc, err := filepath.EvalSymlinks(a)
	if err != nil {
		return err
	}
	if dest == a || within(dest, a) || realDest == realSrc || within(realDest, realSrc) {
		return fmt.Errorf("fileop: %s: %w", a, ErrIntoItself)
	}
	return nil
}

func (o *op) one(ctx context.Context, src, destDir string) error {
	li, err := os.Lstat(src)
	if err != nil {
		return err
	}
	dst := filepath.Join(destDir, filepath.Base(src))
	same := filepath.Dir(src) == destDir
	if d, err := os.Lstat(dst); err == nil && os.SameFile(li, d) {
		// The destination is the source itself, reached through a
		// linked folder or a hard link: never copy a file onto itself.
		same = true
	}
	if same {
		if o.move {
			return o.skip(src) // moving onto itself: nothing to do
		}
		dst = UniqueName(dst) // duplicate in place
	}
	return o.place(ctx, src, dst, li, true, o.move)
}

// realDir reports whether m is a plain folder: not a link, and not a
// Windows junction or other reparse point (ModeIrregular).
func realDir(m fs.FileMode) bool {
	return m.IsDir() && m&(fs.ModeSymlink|fs.ModeIrregular) == 0
}

// place puts the entry src, whose Lstat is li, at dst. top is true for a
// source the caller named: only there is OnConflict asked; below a
// merged folder Replace applies. canRename is false below a folder whose
// rename already failed across file systems.
func (o *op) place(ctx context.Context, src, dst string, li fs.FileInfo, top, canRename bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fileop: %w", err)
	}
	info := li
	isLink := li.Mode()&fs.ModeSymlink != 0
	if !o.move {
		// Copy follows links to files and skips links to folders,
		// dangling links, special files and reparse points.
		if isLink {
			st, err := os.Stat(src)
			if err != nil || st.IsDir() {
				return nil
			}
			info = st
		}
		if !info.Mode().IsRegular() && !realDir(info.Mode()) {
			return nil
		}
	}
	srcDir := realDir(info.Mode())

	merge := false
	d, lerr := os.Lstat(dst)
	switch {
	case lerr == nil:
		dDir := realDir(d.Mode())
		if srcDir && dDir && os.SameFile(li, d) {
			return fmt.Errorf("fileop: %s: %w", src, ErrIntoItself) // a bind mount or similar
		}
		// Below a merged folder Replace applies without asking.
		res, remembered := Replace, false
		if top {
			res, remembered = o.resolve(dst, srcDir)
		}
		if res == Replace && (!top || remembered) && kind(info.Mode()) != kind(d.Mode()) {
			// Never remove an item of another kind the user was not
			// asked about (see Replace).
			res = KeepBoth
		}
		switch res {
		case Cancel:
			return fmt.Errorf("fileop: %w", context.Canceled)
		case Skip:
			return o.skip(src)
		case KeepBoth:
			dst = UniqueName(dst)
		case Replace:
			switch {
			case srcDir && dDir:
				merge = true
			case d.Mode().IsRegular() && info.Mode().IsRegular():
				// A file over a file: the final rename replaces it in
				// one step, so the old file stays until the new one is
				// complete.
			default:
				if isLink && o.move && linkLeadsTo(src, d) {
					// Moving a link over an item its chain leads to
					// would leave a link to itself and lose that item
					// (or the old link's target).
					return fmt.Errorf("fileop: %s: %w", src, ErrLinkToReplaced)
				}
				// Anything else (a type change, or a link that must not be
				// written through) is set aside, removed once the new item
				// is in place and put back if that fails.
				return o.replaceAside(ctx, src, dst, li, info, canRename)
			}
		}
	case !errors.Is(lerr, fs.ErrNotExist):
		return lerr
	}
	renamed, err := o.put(ctx, src, dst, li, info, merge, canRename)
	if renamed {
		o.report()
	}
	return err
}

// kind sorts a file mode into the kinds Replace distinguishes: folder,
// regular file, symbolic link, and anything else.
func kind(m fs.FileMode) int {
	switch {
	case realDir(m):
		return 0
	case m.IsRegular():
		return 1
	case m&fs.ModeSymlink != 0:
		return 2
	}
	return 3
}

// maxLinkHops bounds linkLeadsTo; it matches Linux's MAXSYMLINKS.
const maxLinkHops = 40

// linkLeadsTo reports whether following the symbolic link src, one hop at
// a time, reaches the item d or something inside it (compared by
// identity, links included).
//
// The kernel check (os.Stat) catches a chain that ends at d. The hop walk
// catches d being a link inside the chain, and a hop that lies inside d
// (which Replace would remove). Each hop is placed by the file system:
// its target is appended to its link's folder without cleaning, and every
// link in the folder part is resolved before ".." is applied, because
// lexical cleaning goes wrong when a folder on the way is a link
// (data/a/y -> ../q/../y with data/q -> data/b/sub names data/b/y).
func linkLeadsTo(src string, d fs.FileInfo) bool {
	if st, err := os.Stat(src); err == nil && os.SameFile(st, d) {
		return true
	}
	p := src
	for range maxLinkHops {
		t, err := os.Readlink(p)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(t) {
			dir, _ := filepath.Split(p)
			t = dir + t // not Join: it would clean ".." lexically
		}
		loc, err := locate(t)
		if err != nil {
			return false
		}
		// loc's folder part has no links left, so filepath.Dir walks
		// its real parents.
		for a := loc; ; a = filepath.Dir(a) {
			if ai, err := os.Lstat(a); err == nil && os.SameFile(ai, d) {
				return true
			}
			if a == filepath.Dir(a) {
				break
			}
		}
		li, err := os.Lstat(loc)
		if err != nil || li.Mode()&fs.ModeSymlink == 0 {
			return false
		}
		p = loc
	}
	return false
}

// locate returns p with every link in its folder part resolved by the
// file system; the last element is kept as it is (it may be a link).
// When the last element is "." or ".." the whole path is resolved.
func locate(p string) (string, error) {
	vol := len(filepath.VolumeName(p))
	for len(p) > vol+1 && os.IsPathSeparator(p[len(p)-1]) {
		p = p[:len(p)-1]
	}
	dir, base := filepath.Split(p)
	if base == "" || base == "." || base == ".." {
		return filepath.EvalSymlinks(p)
	}
	if dir == "" {
		dir = "."
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, base), nil
}

// replaceAside sets the existing dst aside, puts src there and then
// removes the old item, or puts it back if that did not complete. The
// restore runs from a defer that checks a completion flag, not the error,
// so a panic or runtime.Goexit in a callback also restores the old item.
func (o *op) replaceAside(ctx context.Context, src, dst string, li, info fs.FileInfo, canRename bool) error {
	aside, err := setAside(dst)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			finishAside(aside, dst, errAborted)
		}
	}()
	renamed, err := o.put(ctx, src, dst, li, info, false, canRename)
	done = true
	err = finishAside(aside, dst, err)
	if renamed {
		// Reported only now: once the source is renamed into place,
		// dst holds the only copy and must never be "restored" away.
		o.report()
	}
	return err
}

// errAborted stands for an operation left by a panic or runtime.Goexit.
var errAborted = errors.New("fileop: aborted")

// put writes src at dst: a rename where possible for Move, otherwise a
// copy. merge is true when dst is an existing folder to merge into. It
// reports renamed true when src was renamed to dst; the caller then
// reports progress, which put does not do for a rename.
func (o *op) put(ctx context.Context, src, dst string, li, info fs.FileInfo, merge, canRename bool) (renamed bool, err error) {
	isLink := li.Mode()&fs.ModeSymlink != 0
	srcDir := realDir(info.Mode())
	if o.move && canRename && !merge {
		n, b, _ := measure(src, nil)
		err := rename(src, dst)
		if err == nil {
			o.prog.FilesDone += n
			o.prog.BytesDone += b
			o.prog.Name = filepath.Base(src)
			return true, nil
		}
		if !crossDevice(err) {
			return false, err
		}
		// Copy instead. Refuse up front a tree holding anything a copy
		// cannot carry, so nothing is copied or removed for it.
		if err := checkMovable(src); err != nil {
			return false, err
		}
		canRename = false
	}

	switch {
	case isLink && o.move:
		if err := o.copyLink(src, dst); err != nil {
			return false, err
		}
	case srcDir:
		// Second line of defence against copying a folder into itself
		// (run checks the whole tree first): never descend into the
		// destination folder.
		if o.destInfo != nil && os.SameFile(info, o.destInfo) {
			return false, fmt.Errorf("fileop: %s: %w", src, ErrIntoItself)
		}
		if !merge {
			if err := os.Mkdir(dst, info.Mode().Perm()|0o700); err != nil {
				return false, err
			}
		}
		ents, err := os.ReadDir(src)
		if err != nil {
			return false, err
		}
		for _, e := range ents {
			ei, err := e.Info()
			if err != nil {
				return false, err
			}
			name := e.Name()
			if err := o.place(ctx, filepath.Join(src, name), filepath.Join(dst, name), ei, false, canRename); err != nil {
				return false, err
			}
		}
	case info.Mode().IsRegular():
		if err := o.copyFile(ctx, src, dst, info); err != nil {
			return false, err
		}
	default:
		return false, fmt.Errorf("fileop: %s: %w", src, ErrNotMovable)
	}
	if o.move {
		o.pending = append(o.pending, copied{src, li})
		if o.syncDirs == nil {
			o.syncDirs = map[string]bool{}
		}
		o.syncDirs[filepath.Dir(dst)] = true
		if srcDir {
			o.syncDirs[dst] = true
		}
	}
	return false, nil
}

// setAside moves the existing dst into a new hidden folder next to it
// and returns that folder.
func setAside(dst string) (string, error) {
	aside, err := os.MkdirTemp(filepath.Dir(dst), ".fileop-old-*")
	if err != nil {
		return "", err
	}
	if err := os.Rename(dst, filepath.Join(aside, "old")); err != nil {
		os.Remove(aside)
		return "", err
	}
	return aside, nil
}

// finishAside removes the item set aside when err is nil. Otherwise it
// removes what was written at dst (a copy whose sources are untouched)
// and puts the old item back.
func finishAside(aside, dst string, err error) error {
	old := filepath.Join(aside, "old")
	if err == nil {
		if rerr := os.RemoveAll(aside); rerr != nil {
			return fmt.Errorf("fileop: removing the replaced item, left at %s: %w", aside, rerr)
		}
		return nil
	}
	rerr := os.RemoveAll(dst)
	if rerr == nil {
		rerr = os.Rename(old, dst)
	}
	if rerr != nil {
		return errors.Join(err, fmt.Errorf("fileop: the replaced item is kept at %s: %w", old, rerr))
	}
	os.Remove(aside)
	return err
}

// removeCopied removes the sources a Move copied, once all of them are
// in place. A folder that is not empty (something was added meanwhile)
// is kept; a file or link that changed since it was copied is kept and
// reported with ErrSourceChanged.
func (o *op) removeCopied() error {
	// The copies' names live in destination folders on another file
	// system: make them durable before the sources go.
	for dir := range o.syncDirs {
		if err := syncFolder(dir); err != nil {
			return err
		}
	}
	clear(o.syncDirs)
	for _, c := range o.pending {
		if c.info.IsDir() {
			if err := os.Remove(c.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				if ents, rerr := os.ReadDir(c.path); rerr == nil && len(ents) > 0 {
					continue
				}
				return err
			}
			continue
		}
		now, err := os.Lstat(c.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed by someone else meanwhile
		}
		if err != nil {
			return err
		}
		if !os.SameFile(c.info, now) || c.info.Mode() != now.Mode() || c.info.Size() != now.Size() ||
			!c.info.ModTime().Equal(now.ModTime()) {
			return fmt.Errorf("fileop: %s: %w", c.path, ErrSourceChanged)
		}
		if err := os.Remove(c.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	o.pending = o.pending[:0]
	return nil
}

// checkMovable returns an error wrapping ErrNotMovable if the tree at
// src holds a socket, named pipe, device or reparse point, which a copy
// cannot carry.
func checkMovable(src string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		t := d.Type()
		if t&fs.ModeSymlink == 0 && (t&fs.ModeIrregular != 0 || !(t.IsDir() || t.IsRegular())) {
			return fmt.Errorf("fileop: %s: %w", p, ErrNotMovable)
		}
		return nil
	})
}

// resolve asks OnConflict, or reuses a remembered answer; remembered
// reports the latter.
func (o *op) resolve(dst string, isDir bool) (r Resolution, remembered bool) {
	if r, ok := o.all[isDir]; ok {
		return r, true
	}
	if o.opt.OnConflict == nil {
		return KeepBoth, false
	}
	r, all := o.opt.OnConflict(dst, isDir)
	if r < Replace || r > Cancel {
		r = Cancel // unknown answers never overwrite anything
	}
	if all && r != Cancel {
		o.all[isDir] = r
	}
	return r, false
}

func (o *op) skip(src string) error {
	n, b, _ := measure(src, nil)
	o.prog.FilesDone += n
	o.prog.BytesDone += b
	o.prog.Name = filepath.Base(src)
	o.report()
	return nil
}

func (o *op) copyFile(ctx context.Context, src, dst string, info fs.FileInfo) (err error) {
	o.prog.Name = filepath.Base(src)
	o.report()

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Write a temporary file next to dst and rename it into place, so a
	// failure or cancel leaves any existing dst as it was, and a link at
	// dst is replaced rather than written through.
	out, err := os.CreateTemp(filepath.Dir(dst), ".fileop-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	placed := false
	defer func() {
		// A flag, not err: a panic or runtime.Goexit in OnProgress must
		// not leave the temporary file behind either.
		if out != nil {
			out.Close()
		}
		if !placed {
			os.Remove(tmp) // never leave half a file behind
		}
	}()

	if o.buf == nil {
		o.buf = make([]byte, o.opt.BufferSize)
	}
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
		}
		n, rerr := in.Read(o.buf)
		if n > 0 {
			if _, werr := out.Write(o.buf[:n]); werr != nil {
				return werr
			}
			o.prog.BytesDone += int64(n)
			o.report()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if o.move {
		// The source will be removed: make sure the copy is on disk.
		if err := out.Sync(); err != nil {
			return err
		}
	}
	err = out.Close()
	out = nil
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, info.Mode().Perm()|0o200); err != nil {
		return err
	}
	_ = os.Chtimes(tmp, info.ModTime(), info.ModTime())
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	placed = true
	o.prog.FilesDone++
	o.report()
	return nil
}

// copyLink recreates the symbolic link src at dst, which must not exist.
func (o *op) copyLink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return err
	}
	if err := os.Symlink(target, dst); err != nil {
		return err
	}
	if info, err := os.Stat(src); err == nil && info.Mode().IsRegular() {
		o.prog.FilesDone++
		o.prog.BytesDone += info.Size()
		o.prog.Name = filepath.Base(src)
		o.report()
	}
	return nil
}

func (o *op) report() {
	if o.opt.OnProgress != nil {
		o.opt.OnProgress(o.prog)
	}
}

// measure counts regular files and their bytes under p, following links
// to files but not to folders. Dangling links are ignored. When dest is
// not nil and a folder in the tree (not reached through a link) is the
// same folder as dest, it returns ErrIntoItself.
func measure(p string, dest fs.FileInfo) (files int, bytes int64, err error) {
	err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Stat(q)
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if info.IsDir() {
				return nil
			}
		} else if d.IsDir() && dest != nil && os.SameFile(info, dest) {
			return ErrIntoItself
		}
		if info.Mode().IsRegular() {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return
}

// UniqueName returns a path next to p that does not exist yet:
// "name (2).ext", "name (3).ext", and so on. A name that already ends in
// " (N)" is continued ("a (2).txt" gives "a (3).txt") rather than nested.
// Folders and dot files (".bashrc") get the number at the end. If p
// itself does not exist it is still numbered, starting at 2. The result
// can be taken by another process before it is used.
func UniqueName(p string) string {
	dir, base := filepath.Split(p)
	ext := ""
	if info, err := os.Stat(p); err != nil || !info.IsDir() {
		ext = filepath.Ext(base)
		if ext == base {
			ext = ""
		}
	}
	stem := strings.TrimSuffix(base, ext)
	n := 2
	if i := strings.LastIndex(stem, " ("); i >= 0 && strings.HasSuffix(stem, ")") {
		if v, err := strconv.Atoi(stem[i+2 : len(stem)-1]); err == nil && v >= 1 {
			stem, n = stem[:i], v+1
		}
	}
	for ; ; n++ {
		c := filepath.Join(dir, stem+" ("+strconv.Itoa(n)+")"+ext)
		if !exists(c) {
			return c
		}
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// within reports whether p is strictly inside dir.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
