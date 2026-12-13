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
// destination are on different file systems, or when it merges into an
// existing folder, it copies and then removes the source.
//
// What Copy copies: regular files with their permission bits and
// modification time, and folders. Symbolic links to files are followed
// and the target's content is copied; symbolic links to folders are
// skipped, so link loops cannot make a copy endless. Sockets, devices and
// named pipes are skipped. Ownership, extended attributes, ACLs and
// sparse regions are not copied. When Move has to copy, it recreates
// symbolic links as links instead, and refuses (ErrNotMovable) a source
// holding a socket, named pipe or device, so removing the source never
// loses anything.
//
// Each file is written to a temporary file in the destination folder
// and renamed into place, so replacing a file keeps the old one until
// the new one is complete. A destination that is the source itself
// (through a linked folder or a hard link) is treated as the source's
// own folder, and ErrIntoItself is checked on the resolved paths too.
//
// Cancelling the context stops the operation between chunks (at most
// Options.BufferSize bytes) and removes the partly written file. Files
// already finished stay where they are; a Move that is cancelled leaves
// each source either moved or still in place, never both missing.
//
// # Status
//
// Experimental: tested on Linux only. The cross-device fallback on
// Windows (ERROR_NOT_SAME_DEVICE) and macOS has not been checked on a
// real system.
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
	// folder (files inside it with the same names are overwritten
	// without asking again). A file replacing a folder, or a folder
	// replacing a file, removes what was there first.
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
// another file system and holds a socket, named pipe or device. Nothing
// is copied or removed for that source.
var ErrNotMovable = errors.New("fileop: cannot move a special file to another file system")

// rename is os.Rename; tests replace it to simulate EXDEV.
var rename = os.Rename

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
// wrapping ErrNotMovable as described in the package doc.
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
	move      bool
	keepLinks bool // recreate symbolic links instead of following them
	opt       Options
	prog      Progress
	all       map[bool]Resolution // isDir -> remembered answer
	buf       []byte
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
	abs := make([]string, 0, len(srcs))
	for _, s := range srcs {
		a, err := filepath.Abs(s)
		if err != nil {
			return err
		}
		// Compare resolved paths too, so a link to the source (or to a
		// folder inside it) cannot make the copy recurse into itself.
		realSrc, err := filepath.EvalSymlinks(a)
		if err != nil {
			return err
		}
		if dest == a || within(dest, a) || realDest == realSrc || within(realDest, realSrc) {
			return fmt.Errorf("fileop: %s: %w", a, ErrIntoItself)
		}
		abs = append(abs, a)
	}
	for _, s := range abs {
		n, b, err := measure(s)
		if err != nil {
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
		if err := o.one(ctx, s, dest); err != nil {
			return err
		}
	}
	return nil
}

func (o *op) one(ctx context.Context, src, destDir string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	dst := filepath.Join(destDir, filepath.Base(src))
	sameDir := filepath.Dir(src) == destDir
	if d, err := os.Stat(dst); err == nil && os.SameFile(info, d) {
		// The destination is the source itself, reached through a
		// linked folder or a hard link: never copy a file onto itself.
		sameDir = true
	}

	switch {
	case sameDir && o.move:
		return o.skip(src) // moving onto itself: nothing to do
	case sameDir:
		dst = UniqueName(dst) // duplicate in place
	case exists(dst):
		switch o.resolve(dst, info.IsDir()) {
		case Cancel:
			return fmt.Errorf("fileop: %w", context.Canceled)
		case Skip:
			return o.skip(src)
		case KeepBoth:
			dst = UniqueName(dst)
		case Replace:
			d, err := os.Lstat(dst)
			if err != nil {
				return err
			}
			// Only a real folder over a folder merges; anything else
			// (a type change, or a symbolic link we would otherwise
			// write through) is removed first.
			if !(d.IsDir() && info.IsDir()) && (d.IsDir() || info.IsDir() || d.Mode()&fs.ModeSymlink != 0) {
				if err := os.RemoveAll(dst); err != nil {
					return err
				}
			}
		}
	}

	if o.move {
		// A rename, unless a folder has to be merged into an existing one.
		if !exists(dst) || !info.IsDir() {
			n, b, _ := measure(src)
			err := rename(src, dst)
			if err == nil {
				o.prog.FilesDone += n
				o.prog.BytesDone += b
				o.prog.Name = filepath.Base(src)
				o.report()
				return nil
			}
			if !crossDevice(err) {
				return err
			}
		}
		// Copy, then remove the source. Links are recreated rather than
		// followed, and a tree holding anything that cannot be copied
		// is refused up front, so nothing is lost with the source.
		if err := checkMovable(src); err != nil {
			return err
		}
		o.keepLinks = true
		err := o.copyTree(ctx, src, dst)
		o.keepLinks = false
		if err != nil {
			return err
		}
		return os.RemoveAll(src)
	}
	return o.copyTree(ctx, src, dst)
}

// checkMovable returns an error wrapping ErrNotMovable if the tree at
// src holds a socket, named pipe or device, which a copy cannot carry.
func checkMovable(src string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		t := d.Type()
		if t&fs.ModeSymlink == 0 && !t.IsDir() && !t.IsRegular() {
			return fmt.Errorf("fileop: %s: %w", p, ErrNotMovable)
		}
		return nil
	})
}

func (o *op) resolve(dst string, isDir bool) Resolution {
	if r, ok := o.all[isDir]; ok {
		return r
	}
	if o.opt.OnConflict == nil {
		return KeepBoth
	}
	r, all := o.opt.OnConflict(dst, isDir)
	if r < Replace || r > Cancel {
		r = Cancel // unknown answers never overwrite anything
	}
	if all && r != Cancel {
		o.all[isDir] = r
	}
	return r
}

func (o *op) skip(src string) error {
	n, b, _ := measure(src)
	o.prog.FilesDone += n
	o.prog.BytesDone += b
	o.prog.Name = filepath.Base(src)
	o.report()
	return nil
}

func (o *op) copyTree(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("fileop: %w", err)
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if o.keepLinks && d.Type()&fs.ModeSymlink != 0 {
			return o.copyLink(p, target)
		}
		info, err := os.Stat(p) // follow links to files
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 && info.IsDir() {
			return nil // never follow folder links
		}
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return o.copyFile(ctx, p, target, info)
	})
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
	out, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".fileop-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer func() {
		if out != nil {
			out.Close()
		}
		if err != nil {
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
	o.prog.FilesDone++
	o.report()
	return nil
}

// copyLink recreates the symbolic link src at dst, replacing a file or
// link already there.
func (o *op) copyLink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return err
	}
	if d, err := os.Lstat(dst); err == nil && !d.IsDir() {
		if err := os.Remove(dst); err != nil {
			return err
		}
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
// to files but not to folders. Dangling links are ignored.
func measure(p string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Stat(q)
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 && info.IsDir() {
			return nil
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
