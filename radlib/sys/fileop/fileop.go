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
// writable for the owner) and modification time, where the destination
// file system allows setting them, and folders (made
// readable, writable and searchable for the owner; their modification
// time is not kept). Symbolic links to files are followed
// and the target's content is copied; symbolic links to folders and
// dangling links are skipped, so link loops cannot make a copy endless.
// Sockets, devices, named pipes and Windows junctions or other reparse
// points are skipped. Ownership, extended attributes, ACLs and sparse
// regions are not copied, nor Windows alternate data streams; so a copy
// loses the "downloaded from the internet" mark (Mark of the Web, the
// Zone.Identifier stream on Windows, the quarantine attribute on macOS)
// and the warning the system shows before opening such a file. When Move has to copy, it recreates symbolic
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
// Options.BufferSize bytes) or between entries of a folder being counted
// or checked, and removes the partly written file. Files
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
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// It is what iCloud Mount's file manager copies and moves with. Tested on
// Linux, macOS and Windows (the last two on GitHub's machines, macOS on a
// real Mac with Apple silicon too), with cross-device moves simulated. The
// cross-device fallback across real drives on Windows
// (ERROR_NOT_SAME_DEVICE) and macOS, Windows rename rules (read-only or
// open files, junctions) and real removable or network file systems have
// not been checked. A cross-device Move drops what a copy does not carry
// (ownership, extended attributes, ACLs, Windows alternate data streams
// including the Mark of the Web; on macOS also Finder tags, quarantine
// flags and resource forks) before it removes the source.
package fileop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
	//
	// Replace never removes or merges into an item that the same call
	// wrote: two sources with the same name, or names that the destination
	// file system treats as the same ("README" and "Readme" on a
	// case-insensitive drive), are both kept, the later one written next to
	// the first as with KeepBoth, without asking.
	Replace Resolution = iota
	// KeepBoth writes the new item as "name (2).ext" (see UniqueName; a
	// folder is numbered at the end, whatever kind the existing item is).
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
	// BufferSize is the copy buffer size in bytes. Zero or negative means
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

// chmod is os.Chmod; tests replace it to simulate a file system that
// refuses it.
var chmod = os.Chmod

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
// A source inside an earlier source (or named twice) is moved with that
// source and not again.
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
	// made holds, by destination folder, the names of the items this
	// call wrote there, so a later conflict with one of them is never
	// resolved by replacing it (see Replace). The entry of a folder this
	// call created is dropped once the folder is complete: nothing is
	// placed there again.
	made map[string]*madeIn
}

// madeIn is what this call wrote in one destination folder. Names are
// kept; identities are checked when a conflict needs them, except those of
// ids.
type madeIn struct {
	// names are the names written here, by foldKey, so the names that
	// differ only by letter case are found without a scan; more names
	// with one key (only on a case-sensitive destination) are in more.
	names map[string]string
	more  map[string][]string
	// ids are the items written under a name with letters outside ASCII:
	// a file system may list such a name otherwise than it was given
	// (HFS+ decomposes accents), so the name alone does not find them
	// again (#597).
	ids map[[2]uint64]bool
	// listing is the folder's entry names, read the first time a check
	// needs it and kept up to date by record.
	listing map[string]bool
	// merged are the existing folders here that this call merged into,
	// by the name first used and their Lstat.
	merged []mergedDir
}

type mergedDir struct {
	name string
	info fs.FileInfo
}

// lstatDest is os.Lstat for looking up destination entries; tests
// replace it to simulate a case-insensitive file system.
var lstatDest = os.Lstat

// in returns what this call wrote in the folder dir, creating the entry.
func (o *op) in(dir string) *madeIn {
	if o.made == nil {
		o.made = map[string]*madeIn{}
	}
	m := o.made[dir]
	if m == nil {
		m = &madeIn{names: map[string]string{}}
		o.made[dir] = m
	}
	return m
}

// listed reports whether the folder dir has an entry named exactly name.
// When the folder cannot be read it reports false.
func (m *madeIn) listed(dir, name string) bool {
	if m.listing == nil {
		m.listing = listNames(dir)
	}
	return m.listing != nil && m.listing[name]
}

// mergeTarget returns the path to merge into for the existing folder d at
// dst: the name it is listed under in its folder, or the name this call
// first merged into it by. On a case-insensitive file system "Sub" and
// "sub" so give one path, and what this call wrote inside the folder is
// found again by that path.
func (o *op) mergeTarget(dst string, d fs.FileInfo) string {
	dir, name := filepath.Dir(dst), filepath.Base(dst)
	m := o.in(dir)
	for _, md := range m.merged {
		if md.name == name || os.SameFile(md.info, d) {
			return filepath.Join(dir, md.name)
		}
	}
	if !m.listed(dir, name) && m.listing != nil {
		// Found under another name; some FUSE file systems number items
		// per name, so take the listed name that folds to it.
		for n := range m.listing {
			if strings.EqualFold(n, name) {
				name = n
				break
			}
		}
	}
	for _, md := range m.merged {
		if md.name == name {
			return filepath.Join(dir, name)
		}
	}
	m.merged = append(m.merged, mergedDir{name, d})
	return filepath.Join(dir, name)
}

// record notes that this call wrote dst.
func (o *op) record(dst string) {
	m := o.in(filepath.Dir(dst))
	name := strings.Clone(filepath.Base(dst)) // not the whole path
	k := foldKey(name)
	if first, ok := m.names[k]; !ok {
		m.names[k] = name
	} else if first != name {
		if m.more == nil {
			m.more = map[string][]string{}
		}
		m.more[k] = append(m.more[k], name)
	}
	if m.listing != nil {
		m.listing[name] = true
	}
	if !isASCII(name) {
		if fi, err := lstatDest(dst); err == nil {
			if id, ok := fileID(fi); ok {
				if m.ids == nil {
					m.ids = map[[2]uint64]bool{}
				}
				m.ids[id] = true
			}
		}
	}
}

// ours reports whether the existing item d at dst is one this call wrote:
// by name, or by identity (os.SameFile) when the destination file system
// maps the name to an item this call wrote under another letter case or
// another Unicode normalisation or case table.
//
// Some FUSE file systems number items per name, so an item looked up by
// another name has another identity. As a fallback, d counts as ours when
// this call wrote a name in the same folder that differs from dst's only
// by letter case (strings.EqualFold), the item under that name looks like
// d (same mode; for files also size and modification time), and the
// folder has no entry named exactly like dst, so the file system found d
// under another name. An item that existed before the call and was not
// replaced by it is never taken for ours: its name is not one this call
// wrote, and an item listed exactly under dst's name is checked by
// identity only, and against those written under a name with letters
// outside ASCII.
func (o *op) ours(dst string, d fs.FileInfo) bool {
	dir := filepath.Dir(dst)
	m := o.made[dir]
	if m == nil {
		return false
	}
	name := filepath.Base(dst)
	folded := m.folded(foldKey(name))
	for _, n := range folded {
		if n == name {
			return true
		}
	}
	infos := make([]fs.FileInfo, 0, len(folded))
	for _, n := range folded {
		if a, err := lstatDest(filepath.Join(dir, n)); err == nil {
			if os.SameFile(a, d) {
				return true
			}
			infos = append(infos, a)
		}
	}
	if m.listed(dir, name) {
		// There before, unless the file system stored a name of ours
		// this way.
		id, ok := fileID(d)
		return ok && m.ids[id]
	}
	// The file system found dst under a name it does not list, so it
	// folds names by a table of its own (another Unicode normalisation,
	// as on macOS, or NTFS mapping U+0131 to I, which simple folding
	// does not). Compare identities with every other name written here.
	// This runs only at such a conflict, which is rare.
	for fk := range m.names {
		if fk == foldKey(name) {
			continue // compared above
		}
		for _, n := range m.folded(fk) {
			if a, err := lstatDest(filepath.Join(dir, n)); err == nil && os.SameFile(a, d) {
				return true
			}
		}
	}
	for _, a := range infos {
		if keyOf(a) == keyOf(d) {
			return true
		}
	}
	return false
}

// folded returns the names written here whose foldKey is k.
func (m *madeIn) folded(k string) []string {
	first, ok := m.names[k]
	if !ok {
		return nil
	}
	return append([]string{first}, m.more[k]...)
}

// metaKey is the metadata that an item seen under two names shares.
type metaKey struct {
	mode  fs.FileMode
	size  int64
	mtime int64 // Unix nanoseconds
}

func keyOf(fi fs.FileInfo) metaKey {
	if realDir(fi.Mode()) {
		return metaKey{mode: fi.Mode()} // a folder's size and time change as it fills
	}
	return metaKey{fi.Mode(), fi.Size(), fi.ModTime().UnixNano()}
}

// foldKey returns a key that is the same for two names exactly when
// strings.EqualFold reports them equal: each rune is replaced by one
// member of its Unicode simple folding orbit (the ASCII lower-case
// letter when the orbit has one, else the smallest). A name that is
// already its own key is returned as is, so it shares its storage.
func foldKey(s string) string {
	same := true
	for _, r := range s {
		if foldRune(r) != r {
			same = false
			break
		}
	}
	if same {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(foldRune(r))
	}
	return b.String()
}

func foldRune(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < m {
			m = f
		}
	}
	if 'A' <= m && m <= 'Z' {
		m += 'a' - 'A'
	}
	return m
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// listNames returns the entry names of the folder dir, or nil when it
// cannot be read.
func listNames(dir string) map[string]bool {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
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
srcLoop:
	for _, s := range srcs {
		a, err := filepath.Abs(s)
		if err != nil {
			return err
		}
		if move {
			// Moving an earlier source moves this one too, but only
			// when it lies inside that source through real folders: a
			// link is moved as a link, so what is reached through it
			// stays where it is.
			for _, e := range abs {
				if a == e || (within(a, e) && insideRealFolders(a, e)) {
					continue srcLoop
				}
			}
		}
		if err := intoItself(a, dest, realDest); err != nil {
			return err
		}
		abs = append(abs, a)
	}
	for _, s := range abs {
		n, b, err := measure(ctx, s, destInfo)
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
			return o.skip(ctx, src) // moving onto itself: nothing to do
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
	if o.move {
		// removeCopied compares li with what is at src after the copy. On
		// Windows, os.Lstat notes only the path, and the first os.SameFile
		// looks which file is there: have it look now.
		os.SameFile(li, li)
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
	d, lerr := lstatDest(dst)
	switch {
	case lerr == nil:
		dDir := realDir(d.Mode())
		if srcDir && dDir && os.SameFile(li, d) {
			return fmt.Errorf("fileop: %s: %w", src, ErrIntoItself) // a bind mount or similar
		}
		// Below a merged folder Replace applies without asking.
		res, remembered := Replace, false
		switch {
		case o.ours(dst, d):
			// This call wrote dst a moment ago, from another source: it
			// did not exist when the caller started, and replacing it
			// would lose that source (see Replace).
			res = KeepBoth
		case top:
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
			return o.skip(ctx, src)
		case KeepBoth:
			dst = uniqueName(dst, srcDir)
		case Replace:
			switch {
			case o.move && os.SameFile(li, d):
				// dst is another hard link to the source: renaming one
				// link over another does nothing (POSIX), so the move
				// is done by removing the source's name.
				if err := o.skip(ctx, src); err != nil {
					return err
				}
				return os.Remove(src)
			case srcDir && dDir:
				merge = true
				dst = o.mergeTarget(dst, d)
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

// lexicalDotDot makes linkLeadsTo also apply ".." in a link's target
// lexically, against the link's path as named. Windows is believed to
// resolve relative targets that way (and cleans absolute ones when the
// link is made); not confirmed on a real machine, so both models are
// checked there. A variable so tests can check the union on any system.
var lexicalDotDot = runtime.GOOS == "windows"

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
// With lexicalDotDot each hop also follows the lexically cleaned target
// (data/y in that example), and reaching d by either counts.
func linkLeadsTo(src string, d fs.FileInfo) bool {
	if st, err := os.Stat(src); err == nil && os.SameFile(st, d) {
		return true
	}
	// With two models a chain can fork at each hop; seen keeps the walk
	// to the distinct links reached, at most maxLinkHops per model.
	seen := map[string]bool{}
	links := []string{src}
	for hop := 0; hop < maxLinkHops && len(links) > 0 && len(seen) < 2*maxLinkHops; hop++ {
		var next []string
		for _, p := range links {
			t, err := os.Readlink(p)
			if err != nil {
				continue
			}
			for _, loc := range hopTargets(p, t) {
				if seen[loc] {
					continue
				}
				seen[loc] = true
				// loc's folder part has no links left, so filepath.Dir
				// walks its real parents.
				for a := loc; ; a = filepath.Dir(a) {
					if ai, err := os.Lstat(a); err == nil && os.SameFile(ai, d) {
						return true
					}
					if a == filepath.Dir(a) {
						break
					}
				}
				if li, err := os.Lstat(loc); err == nil && li.Mode()&fs.ModeSymlink != 0 {
					next = append(next, loc)
				}
			}
		}
		links = next
	}
	return false
}

// windowsPaths makes rootTarget use Windows rules; a variable so tests
// can check them on any system.
var windowsPaths = runtime.GOOS == "windows"

// rootTarget reports whether the link target t is absolute, and returns it
// ready to use as a path when it is. With Windows rules a target with a
// volume name (C:\x, C:x, \\server\share\x) is used as it is, and one
// that starts with a separator but has no volume (\foo) is rooted on the
// drive of the link, vol (filepath.VolumeName of its path), as Windows
// resolves it (#455): neither may be joined onto the link's folder. The
// Windows rules are pure string logic, not filepath.VolumeName, so that
// they give the same answer on every system (#562).
func rootTarget(t, vol string, windows bool) (string, bool) {
	if !windows {
		return t, filepath.IsAbs(t)
	}
	sep := func(c byte) bool { return c == '\\' || c == '/' }
	switch {
	case len(t) >= 2 && t[1] == ':' && ('a' <= t[0]|0x20 && t[0]|0x20 <= 'z'), // C:\x, C:x
		len(t) >= 2 && sep(t[0]) && sep(t[1]): // \\server\share\x, \\?\C:\x
		return t, true
	case t != "" && sep(t[0]):
		return vol + t, true
	}
	return t, false
}

// hopTargets returns where the link p with target t leads, with the
// folder part's links resolved: the file system's placement and, with
// lexicalDotDot, the lexical one when it differs.
func hopTargets(p, t string) []string {
	var out []string
	t, abs := rootTarget(t, filepath.VolumeName(p), windowsPaths)
	walked := t
	if !abs {
		dir, _ := filepath.Split(p)
		walked = dir + t // not Join: it would clean ".." lexically
	}
	if loc, err := locate(walked); err == nil {
		out = append(out, loc)
	}
	if lexicalDotDot {
		lex := filepath.Clean(t)
		if !abs {
			lex = filepath.Join(filepath.Dir(p), t)
		}
		if loc, err := locate(lex); err == nil && !slices.Contains(out, loc) {
			out = append(out, loc)
		}
	}
	return out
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
		n, b, err := measure(ctx, src, nil)
		if err != nil && ctx.Err() != nil {
			return false, err
		}
		err = rename(src, dst)
		if err == nil {
			o.record(dst)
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
		if err := checkMovable(ctx, src); err != nil {
			return false, err
		}
		canRename = false
	}

	switch {
	case isLink && o.move:
		if err := o.copyLink(src, dst); err != nil {
			return false, err
		}
		o.record(dst)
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
			o.record(dst)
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
		if !merge {
			delete(o.made, dst) // a folder this call created is not placed into again
		}
	case info.Mode().IsRegular():
		if err := o.copyFile(ctx, src, dst, info); err != nil {
			return false, err
		}
		o.record(dst)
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
func checkMovable(ctx context.Context, src string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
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

func (o *op) skip(ctx context.Context, src string) error {
	n, b, err := measure(ctx, src, nil)
	if err != nil && ctx.Err() != nil {
		return err
	}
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
	// Some file systems refuse both (MTP phones and SMB through gvfs,
	// some sshfs servers); the content matters more, as for cp.
	_ = chmod(tmp, info.Mode().Perm()|0o200)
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
// same folder as dest, it returns ErrIntoItself. It stops with an error
// wrapping ctx.Err() when ctx is cancelled.
func measure(ctx context.Context, p string, dest fs.FileInfo) (files int, bytes int64, err error) {
	err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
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
	info, err := os.Stat(p)
	return uniqueName(p, err == nil && info.IsDir())
}

// uniqueName is UniqueName for a new item that is a folder when isDir is
// true, whatever the item at p is.
func uniqueName(p string, isDir bool) string {
	dir, base := filepath.Split(p)
	ext := ""
	if !isDir {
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

// insideRealFolders reports whether every folder from dir down to the
// parent of p (p strictly inside dir) is a real folder, not a symbolic
// link or junction, so moving dir carries p with it.
func insideRealFolders(p, dir string) bool {
	for q := filepath.Dir(p); ; q = filepath.Dir(q) {
		li, err := os.Lstat(q)
		if err != nil || !realDir(li.Mode()) {
			return false
		}
		if q == dir || len(q) <= len(dir) {
			return q == dir
		}
	}
}

// within reports whether p is strictly inside dir.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
