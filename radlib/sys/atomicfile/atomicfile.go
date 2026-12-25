// Package atomicfile replaces a file's contents so that a crash, a power
// cut or a full disk never leaves it empty or half written: readers see
// either the whole old file or the whole new one.
//
//	// Save settings: one call for data already in memory.
//	err := atomicfile.WriteFile(path, data, nil)
//
//	// Stream into the file, then publish it with Commit.
//	f, err := atomicfile.Create(path, nil)
//	if err != nil {
//		return err
//	}
//	defer f.Abort() // removes the temporary file unless Commit succeeded
//	if err := json.NewEncoder(f).Encode(state); err != nil {
//		return err
//	}
//	return f.Commit()
//
// os.WriteFile truncates the file and then writes it, so a crash in
// between loses the old contents and leaves nothing (or a part) of the
// new. This package instead writes a temporary file in the same folder,
// syncs it to disk, renames it over the target and syncs the folder, so
// the rename (an atomic step on every supported file system) is the only
// moment the file changes, and it is durable when Commit returns.
//
// A file that is written over a longer time and must survive a restart
// first, such as a download's ".part" file, is published with Rename,
// which does the same steps for a file the caller wrote itself.
//
// To move a file or folder to a name only if nothing is there yet, use
// RenameNoReplace, which never overwrites.
//
// # What is kept
//
// When the target exists, the new file gets its permission bits (on
// Windows, only the read-only flag counts and a read-only target cannot be
// replaced) and, on Unix, its owner and group when the process may set
// them (as root, or a group the user belongs to). When the old group
// cannot be kept, the new file's group bits are set from its "other" bits,
// so a file that only its group could read does not become readable by
// the user's own group. The setuid, setgid and sticky bits are dropped.
// Other metadata is not kept: hard links to the old file keep the old contents, and extended
// attributes, ACLs and the creation time belong to the old file. A new
// target gets Options.Perm (0o666 by default), less the umask, as with
// os.WriteFile.
//
// A symbolic link at the target is followed, as os.WriteFile does, so a
// settings file that is a link into a dotfiles folder stays a link and
// the file it points at is replaced. Only a link to a regular file (or to
// nothing) is followed; the temporary file is made in the folder of the
// final file, so the rename stays on one file system.
//
// The exception is a link that another user put into a shared folder, one
// with the sticky bit that others may write to, such as /tmp. Such a link
// is followed only if it belongs to the process's user, the folder's owner
// or root; otherwise the error matches fs.ErrPermission and nothing
// changes. Linux has much the same rule for os.WriteFile where its setting
// fs.protected_symlinks is on. When a link points to another link, each
// one is checked. There is no such check on Windows, where files have no
// numeric owner and the folder's access rules decide.
//
// With Options.Backup the old contents are kept as "name~" next to the
// target (the backup file is itself replaced atomically).
//
// # Platforms
//
// On Unix the rename is rename(2) and the file and folder are synced with
// fsync (on macOS, os.File.Sync is F_FULLFSYNC, which also flushes the
// drive's cache). On Windows the rename is MoveFileEx with
// MOVEFILE_REPLACE_EXISTING and MOVEFILE_WRITE_THROUGH, which returns
// only once the move is on disk; Windows has no folder sync. A rename
// that Windows refuses with a sharing violation or access denied, as it
// does while a virus scanner or the search indexer briefly holds the
// target open, is retried for up to about one second.
//
// RenameNoReplace needs a rename that refuses to replace:
// renameat2(RENAME_NOREPLACE) on Linux, renamex_np(RENAME_EXCL) on macOS
// and MoveFileEx without MOVEFILE_REPLACE_EXISTING on Windows. On other
// systems it returns errors.ErrUnsupported.
//
// Temporary files are named ".name.tmp-" plus random hex in the target's
// folder; only a killed process or a power cut leaves one behind.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tested on Linux, on a
// Windows 11 PC, and by CI on GitHub's Windows and macOS runners.
package atomicfile

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/internal/sharedir"
)

// Options configure WriteFile, Create and Rename. A nil *Options means all
// defaults.
type Options struct {
	// Perm is the permission of a file that does not exist yet, before
	// the umask. Zero means 0o666, as os.WriteFile is usually called
	// with. An existing target keeps its own permissions.
	Perm fs.FileMode

	// Backup keeps the old contents of an existing target as the target's
	// name plus "~" in the same folder, replacing an older backup. The
	// backup is a hard link to the old file where the file system allows
	// one, otherwise a copy, and is in place before the target changes.
	Backup bool
}

// ErrNotRegular is returned when the target (after following symbolic
// links) exists and is not a regular file, such as a folder or a device.
var ErrNotRegular = errors.New("atomicfile: target is not a regular file")

// maxLinks bounds how many symbolic links resolve follows, as the kernel
// does (Linux allows 40).
const maxLinks = 40

// WriteFile writes data to the file name, replacing it atomically: after a
// crash name holds either its old contents or data, never a mix or
// nothing. It returns once the new contents and the rename are on disk.
// A symbolic link at name is followed, except one of another user in a
// shared folder; see "What is kept" in the package documentation.
// On failure name is left as it was and the temporary file is removed.
func WriteFile(name string, data []byte, o *Options) error {
	f, err := Create(name, o)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Abort()
		return err
	}
	return f.Commit()
}

// Rename puts the finished file src in place of the file name
// atomically, as Commit does for a File: it syncs src, gives it the
// permissions (and owner, on Unix, where allowed) of an existing name,
// makes the backup if o asks for one, renames src over name and syncs the
// folder. It is for files that must outlive the process before they are
// published, such as a download's ".part" file that a later run resumes;
// for anything else Create is simpler. src must be a regular file on the
// same file system as name (after following symbolic links at name),
// usually in the same folder; otherwise the rename fails and nothing
// changes; a symbolic link at src is refused. o.Perm is not used: src keeps its own permissions when name
// does not exist.
//
// When Rename returns nil, src is gone and name has its contents, on
// disk. When it returns an error, name is unchanged (unless the error is
// from the final folder sync) and src is left where it was. Rename returns
// ErrNotRegular if name exists and is not a regular file, and an error
// matching fs.ErrPermission if name is a symbolic link of another user in
// a shared folder (see "What is kept" in the package documentation).
func Rename(src, name string, o *Options) error {
	var opt Options
	if o != nil {
		opt = *o
	}
	target, err := resolve(name)
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	old, err := os.Lstat(target) // not Stat: a link that came since is not followed
	switch {
	case err == nil:
		if !old.Mode().IsRegular() {
			return fmt.Errorf("%w: %s", ErrNotRegular, target)
		}
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	default:
		return fmt.Errorf("atomicfile: %w", err)
	}
	fi, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %s", ErrNotRegular, src)
	}
	f, err := os.OpenFile(src, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if old != nil {
		_ = f.Chmod(keepOwner(f, old))
	}
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if opt.Backup && old != nil {
		if err := makeBackup(target, old); err != nil {
			return fmt.Errorf("atomicfile: backup: %w", err)
		}
	}
	if err := replace(src, target); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if err := syncDir(filepath.Dir(target)); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	return nil
}

// File is a replacement for a target file that is being written. Write to
// it, then call Commit to put it in place, or Abort to drop it. Until
// Commit returns, the target is unchanged. A File is not safe for
// concurrent use.
type File struct {
	f      *os.File
	target string // resolved target path
	tmp    string
	old    fs.FileInfo // the existing target, or nil
	backup bool
	err    error // first write error, sticky
	done   bool  // committed or aborted
}

// Create starts replacing the file name. It creates a temporary file in
// the folder of name (after following symbolic links); name itself is not
// touched until Commit. The folder must exist and be writable.
//
// Create returns ErrNotRegular if name exists and is not a regular file,
// and an error matching fs.ErrPermission if name is a symbolic link of
// another user in a shared folder (see "What is kept" in the package
// documentation).
func Create(name string, o *Options) (*File, error) {
	var opt Options
	if o != nil {
		opt = *o
	}
	target, err := resolve(name)
	if err != nil {
		return nil, fmt.Errorf("atomicfile: %w", err)
	}
	old, err := os.Lstat(target) // not Stat: a link that came since is not followed
	switch {
	case err == nil:
		if !old.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrNotRegular, target)
		}
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	default:
		return nil, fmt.Errorf("atomicfile: %w", err)
	}
	perm := opt.Perm.Perm()
	if perm == 0 {
		perm = 0o666
	}
	if old != nil {
		// Only the owner's bits while the data is written: the group
		// may not carry over (see keepOwner). Commit sets the exact
		// bits, past the umask.
		perm = old.Mode().Perm() & 0o700
	}
	dir, base := filepath.Split(target)
	var f *os.File
	var tmp string
	for range 10000 {
		var rnd [8]byte
		rand.Read(rnd[:]) // never fails on Go 1.24 and later
		tmp = filepath.Join(dir, "."+base+".tmp-"+hex.EncodeToString(rnd[:]))
		f, err = os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("atomicfile: %w", err)
	}
	return &File{f: f, target: target, tmp: tmp, old: old, backup: opt.Backup}, nil
}

// errForeignLink is wrapped by the error for a link that another user put
// into a shared folder.
var errForeignLink = fmt.Errorf("symbolic link of another user in a shared folder: %w", fs.ErrPermission)

// resolve follows symbolic links at name until it reaches something that
// is not a link (or does not exist), and returns that path. It refuses a
// link that sharedir.Foreign reports, at every step: the kernel's own
// check does not see links that are read here.
func resolve(name string) (string, error) {
	p := name
	for range maxLinks {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return p, nil
		}
		dir, _ := filepath.Split(p) // not Dir, which cleans ".." lexically
		if sharedir.Foreign(cmp.Or(dir, "."), fi) {
			return "", fmt.Errorf("%s: %w", p, errForeignLink)
		}
		dest, err := os.Readlink(p)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(dest) {
			// Not filepath.Join: it would clean ".." lexically, which
			// goes wrong when a folder on the way is itself a link
			// (a/ld/f -> ../z with a/ld -> x/y names x/z, not a/z).
			dest = dir + dest
		}
		// Resolve the links in the folder part, as the kernel does, so
		// that the next hop and the folder of the result are real.
		if p, err = locate(dest); err != nil {
			return "", err
		}
	}
	return "", &fs.PathError{Op: "open", Path: name, Err: errTooManyLinks}
}

// locate returns p with every link in its folder part resolved; the last
// element is kept as it is (it may be a link). When the last element is
// "." or ".." the whole path is resolved.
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

var errTooManyLinks = errors.New("too many levels of symbolic links")

// Name returns the path of the file that Commit replaces: the name given
// to Create, after following symbolic links.
func (f *File) Name() string { return f.target }

// Write writes p to the temporary file. After a failed Write, Commit
// refuses to publish and returns the same error.
func (f *File) Write(p []byte) (int, error) {
	if f.done {
		return 0, fmt.Errorf("atomicfile: %w", os.ErrClosed)
	}
	if f.err != nil {
		return 0, f.err
	}
	n, err := f.f.Write(p)
	if err != nil {
		f.err = fmt.Errorf("atomicfile: %w", err)
		return n, f.err
	}
	return n, nil
}

// WriteString is like Write but writes the contents of s.
func (f *File) WriteString(s string) (int, error) {
	return f.Write([]byte(s))
}

// ReadFrom copies r into the temporary file until EOF, so io.Copy into a
// File can use the operating system's copy calls.
func (f *File) ReadFrom(r io.Reader) (int64, error) {
	if f.done {
		return 0, fmt.Errorf("atomicfile: %w", os.ErrClosed)
	}
	if f.err != nil {
		return 0, f.err
	}
	n, err := f.f.ReadFrom(r)
	if err != nil {
		f.err = fmt.Errorf("atomicfile: %w", err)
		return n, f.err
	}
	return n, nil
}

// Commit syncs the written data, sets the old file's permissions (and
// owner, on Unix, where allowed), makes the backup if one was asked for,
// renames the temporary file over the target and syncs the folder. When
// Commit returns nil the new contents are in place and on disk. When it
// returns an error the target is unchanged (unless the error is from the
// final folder sync, which only means the rename may not yet be durable)
// and the temporary file is removed.
//
// Commit after a failed Write returns that error. Commit or Abort after
// Commit returns an error matching os.ErrClosed or nil, respectively.
func (f *File) Commit() error {
	if f.done {
		return fmt.Errorf("atomicfile: %w", os.ErrClosed)
	}
	f.done = true
	err := f.commit()
	if err != nil {
		if f.f != nil {
			f.f.Close()
		}
		os.Remove(f.tmp)
		return err
	}
	return nil
}

func (f *File) commit() error {
	if f.err != nil {
		return f.err
	}
	if f.old != nil {
		perm := keepOwner(f.f, f.old)
		// Some file systems (FAT, SMB mounts) refuse; the contents
		// matter more, as for cp.
		_ = f.f.Chmod(perm)
	}
	if err := f.f.Sync(); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	err := f.f.Close()
	f.f = nil
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if f.backup && f.old != nil {
		if err := makeBackup(f.target, f.old); err != nil {
			return fmt.Errorf("atomicfile: backup: %w", err)
		}
	}
	if err := replace(f.tmp, f.target); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if err := syncDir(filepath.Dir(f.target)); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	return nil
}

// Abort drops the replacement: it closes and removes the temporary file,
// leaving the target as it was. Abort after Commit or Abort does nothing
// and returns nil, so it can be deferred.
func (f *File) Abort() error {
	if f.done {
		return nil
	}
	f.done = true
	cerr := f.f.Close()
	f.f = nil
	err := os.Remove(f.tmp)
	if err == nil && cerr != nil && !errors.Is(cerr, os.ErrClosed) {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	return nil
}

// makeBackup puts the current contents of target at target+"~": a hard
// link where possible, otherwise a copy, written to a temporary name and
// renamed so an older backup is replaced atomically too.
func makeBackup(target string, old fs.FileInfo) error {
	dir, base := filepath.Split(target)
	var rnd [8]byte
	rand.Read(rnd[:])
	tmp := filepath.Join(dir, "."+base+"~.tmp-"+hex.EncodeToString(rnd[:]))
	err := os.Link(target, tmp)
	if err == nil {
		err = sameRegular(target, tmp)
	} else {
		err = copyFile(target, tmp, old.Mode().Perm())
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	err = replace(tmp, target+"~")
	// When target+"~" is already a hard link to target, rename(2) does
	// nothing and leaves tmp in place; remove it in every case (after a
	// real rename it is gone and this fails harmlessly).
	os.Remove(tmp)
	return err
}

// sameRegular fails unless a is a regular file itself, not a link, and b is
// the same file. Another user of a shared folder may have put a link at the
// target since it was looked at, and os.Link and os.Open can follow it.
func sameRegular(a, b string) error {
	fa, err := os.Lstat(a)
	if err != nil {
		return err
	}
	fb, err := os.Lstat(b)
	if err != nil {
		return err
	}
	if !fa.Mode().IsRegular() || !os.SameFile(fa, fb) {
		return fmt.Errorf("%w: %s", ErrNotRegular, a)
	}
	return nil
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := regfile.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if li, err := os.Lstat(src); err != nil {
		return err
	} else if !os.SameFile(li, fi) { // a link's own Lstat is another file
		return fmt.Errorf("%w: %s", ErrNotRegular, src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
