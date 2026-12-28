package update

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radlib/archive/extract"
	"git.radon.win/radon/radgo/radlib/compress/bsdiff"
	"git.radon.win/radon/radgo/radlib/compress/xz"
	"git.radon.win/radon/radgo/radlib/compress/zstd"
)

// Install downloads, verifies and applies the release: Download followed
// by Apply. progress, if not nil, is called as bytes arrive.
//
// A Release knows only the running version. A program that keeps running
// after an install and checks again should use a Checker, which remembers
// the installed version and refuses an older one.
func (r *Release) Install(ctx context.Context, progress func(done, total int64)) error {
	if err := r.Download(ctx, progress); err != nil {
		return err
	}
	if r.private != "" {
		return r.applyElevated(ctx)
	}
	return r.Apply()
}

// Download fetches and verifies the release and stages it next to the
// target, without changing what is installed. Call Apply to swap it in
// (for example when the program quits), or Discard to drop it.
//
// A patch is used when one applies to the installed file; otherwise, or
// if the patch fails, the full download.
func (r *Release) Download(ctx context.Context, progress func(done, total int64)) error {
	if r.u == nil {
		return ErrNoAsset // from a Forge: there is nothing to download
	}
	if m := Managed(); m != "" {
		return fmt.Errorf("%w (%s)", ErrManaged, m)
	}
	target := r.u.Target
	if target == "" {
		var err error
		if target, err = Target(); err != nil {
			return err
		}
	}
	r.Discard()
	r.target = target
	removeAside(target)
	if r.u.Elevate != nil {
		if err := r.prepareElevated(); err != nil {
			return err
		}
	}
	err := r.download(ctx, progress)
	if err == nil && r.private != "" {
		err = r.checkElevated()
	}
	if err != nil {
		r.Discard()
	}
	return err
}

func (r *Release) download(ctx context.Context, progress func(done, total int64)) error {
	if !r.Asset.Archive {
		if err := r.tryPatch(ctx, progress); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return r.full(ctx, progress)
}

// Staged returns the path of the downloaded update waiting for Apply, or
// "" if there is none.
func (r *Release) Staged() string { return r.staged }

// Discard removes a staged update.
func (r *Release) Discard() error {
	var err error
	if r.staged != "" {
		err = os.RemoveAll(r.staged)
	}
	if r.private != "" {
		err = errors.Join(err, os.RemoveAll(r.private))
	}
	r.staged, r.stagedSum, r.private = "", nil, ""
	return err
}

// tempName is where the next temporary file goes: beside the target, or in
// the private folder.
func (r *Release) tempName(tag string) string {
	if r.private != "" {
		return tempName(filepath.Join(r.private, filepath.Base(r.target)), tag)
	}
	return tempName(r.target, tag)
}

// tempName returns a hidden name in the target's directory, so renames
// stay on one file system.
func tempName(target, tag string) string {
	var b [6]byte
	rand.Read(b[:])
	return filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+"."+tag+"-"+hex.EncodeToString(b[:]))
}

type progressReader struct {
	r        io.Reader
	done     int64
	total    int64
	progress func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.progress != nil && n > 0 {
		p.progress(p.done, p.total)
	}
	return n, err
}

// fetch downloads ref to a new temporary file, checking size and hash.
func (r *Release) fetch(ctx context.Context, ref string, size int64, sum string, progress func(done, total int64)) (string, error) {
	u, err := r.resolve(ref)
	if err != nil {
		return "", err
	}
	resp, err := r.u.open(ctx, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	name := r.tempName("download")
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	pr := &progressReader{r: io.LimitReader(resp.Body, size+1), total: size, progress: progress}
	n, err := io.Copy(io.MultiWriter(f, h), pr)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("%w: got %d bytes, want %d", ErrChecksum, n, size)
	}
	if err == nil {
		err = checkHash(h.Sum(nil), sum)
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

func hashFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func (r *Release) fileSum() string {
	if r.Asset.FileSHA256 != "" {
		return r.Asset.FileSHA256
	}
	return r.Asset.SHA256
}

func (r *Release) tryPatch(ctx context.Context, progress func(done, total int64)) error {
	var p *Patch
	for i := range r.Asset.Patches {
		c := &r.Asset.Patches[i]
		if Compare(c.From, r.u.Version) == 0 && (c.Format == Bsdiff || c.Format == Zstd) && c.Size > 0 {
			p = c
			break
		}
	}
	if p == nil {
		return errors.New("no patch")
	}
	cur, err := hashFile(r.target)
	if err != nil {
		return err
	}
	if err := checkHash(cur, p.FromSHA256); err != nil {
		return err // the installed file is not the one the patch is for
	}
	pf, err := r.fetch(ctx, p.URL, p.Size, p.SHA256, progress)
	if err != nil {
		return err
	}
	defer os.Remove(pf)
	patch, err := os.ReadFile(pf)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(r.target)
	if err != nil {
		return err
	}
	var out []byte
	switch p.Format {
	case Bsdiff:
		n, err := bsdiff.NewSize(patch)
		if err != nil {
			return err
		}
		if r.Asset.FileSize > 0 && n != r.Asset.FileSize {
			return ErrChecksum
		}
		out, err = bsdiff.Patch(old, patch)
		if err != nil {
			return err
		}
	case Zstd:
		out, err = zstd.DecodeDict(patch, zstd.RawDict(old))
		if err != nil {
			return err
		}
	}
	sum := sha256.Sum256(out)
	if err := checkHash(sum[:], r.fileSum()); err != nil {
		return err
	}
	return r.stageFile(bytes.NewReader(out), false)
}

func (r *Release) full(ctx context.Context, progress func(done, total int64)) error {
	dl, err := r.fetch(ctx, r.Asset.URL, r.Asset.Size, r.Asset.SHA256, progress)
	if err != nil {
		return err
	}
	if r.Asset.Archive {
		return r.stageArchive(dl)
	}
	defer os.Remove(dl)
	f, err := os.Open(dl)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	head, _ := br.Peek(6)
	var src io.Reader = br
	switch {
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		zr, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		src = zr
	case bytes.HasPrefix(head, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		zr := zstd.NewReader(br)
		defer zr.Close()
		src = zr
	case bytes.HasPrefix(head, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
		zr, err := xz.NewReader(br)
		if err != nil {
			return err
		}
		src = zr
	default:
		return r.stageFile(src, false)
	}
	// A compressed download: the result is checked against FileSHA256
	// (and limited to FileSize) when the manifest gives them.
	if r.Asset.FileSize > 0 {
		src = io.LimitReader(src, r.Asset.FileSize+1)
	}
	return r.stageFile(src, true)
}

// stageFile writes the new executable next to the target. If check is
// set the content is checked against FileSize and FileSHA256. The
// content's SHA-256 is kept for Apply to check again.
func (r *Release) stageFile(src io.Reader, check bool) error {
	mode := fs.FileMode(0o755)
	if st, err := os.Stat(r.target); err == nil {
		mode = st.Mode().Perm()
	}
	name := r.tempName("new")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), src)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && check {
		if r.Asset.FileSize > 0 && n != r.Asset.FileSize {
			err = ErrChecksum
		} else if r.Asset.FileSHA256 != "" {
			err = checkHash(h.Sum(nil), r.Asset.FileSHA256)
		}
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	r.staged, r.stagedSum = name, h.Sum(nil)
	return nil
}

// stageArchive unpacks an archive download into a directory next to the
// target.
func (r *Release) stageArchive(dl string) error {
	defer os.Remove(dl)
	dir := r.tempName("new")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	opt := &extract.Options{Symlinks: true, MaxBytes: 16 << 30, MaxFiles: 1 << 20}
	if err := extract.File(dir, dl, opt); err != nil {
		os.RemoveAll(dir)
		return err
	}
	// The archive may hold the bundle itself (Name.app/...) or its
	// contents.
	root := dir
	if ents, err := os.ReadDir(dir); err == nil && len(ents) == 1 && ents[0].IsDir() &&
		(ents[0].Name() == filepath.Base(r.target) || filepath.Ext(ents[0].Name()) == filepath.Ext(r.target) && filepath.Ext(r.target) != "") {
		root = filepath.Join(dir, ents[0].Name())
		inner := r.tempName("new")
		if err := os.Rename(root, inner); err != nil {
			os.RemoveAll(dir)
			return err
		}
		os.Remove(dir)
		root = inner
	}
	sum, err := treeSum(root)
	if err != nil {
		os.RemoveAll(root)
		return err
	}
	r.staged, r.stagedSum = root, sum
	return nil
}

// errStaged is returned by Apply when the staged update is not what
// Download left.
var errStaged = fmt.Errorf("%w: the staged update changed after Download", ErrChecksum)

// stagedFileSum hashes a staged file, refusing anything but a regular file and
// checking that the file hashed is the one at the path. The path is
// checked before it is opened, so a symlink (to /dev/zero, say) or a FIFO
// put in its place is refused instead of read without end or waited on.
func stagedFileSum(name string) ([]byte, error) {
	lst, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !lst.Mode().IsRegular() {
		return nil, errStaged
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !os.SameFile(st, lst) {
		return nil, errStaged
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// treeSum is a SHA-256 over a directory tree: every entry's path, type
// and permissions, each file's content and each symlink's target.
// Symlinks are not followed.
func treeSum(root string) ([]byte, error) {
	h := sha256.New()
	field := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		field([]byte(filepath.ToSlash(rel)))
		field([]byte(info.Mode().String()))
		switch {
		case info.Mode().IsRegular():
			sum, err := stagedFileSum(p)
			if err != nil {
				return err
			}
			field(sum)
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			field([]byte(l))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// reverify checks that the staged update is still what Download staged.
func (r *Release) reverify() error {
	st, err := os.Lstat(r.staged)
	if err != nil {
		return err
	}
	var sum []byte
	if st.IsDir() {
		sum, err = treeSum(r.staged)
	} else {
		sum, err = stagedFileSum(r.staged)
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(sum, r.stagedSum) {
		return errStaged
	}
	return nil
}

// Apply swaps the staged update into place. A file is replaced with one
// rename, so the target is never missing or half written; the running
// program keeps the old file open and is unaffected until it restarts.
// A directory is moved aside, replaced, and the old one removed.
//
// On Windows, which refuses to replace a running executable but lets it
// be renamed, a file is moved aside first (to ".<name>.old-..."
// next to it; the leading dot hides it on Unix, but Windows shows it), then the new one moved in; if that fails the old one is
// moved back. The aside file cannot be removed while the old program
// runs, so the next Download or Apply for the same target removes it.
//
// Apply first hashes the staged file (or every file, symlink and mode in
// a staged directory) again and compares it with what Download verified
// and wrote, so an update staged long before it is applied cannot have
// been edited or swapped in between. If it was, Apply returns an error
// wrapping ErrChecksum, removes the staged copy and leaves the installed
// program alone; call Download again. The check guards the time between
// Download and Apply, not a process that can write to the target's
// directory while Apply runs (such a process could replace the target
// itself).
//
// With Updater.Elevate, Apply shows the system's prompt for administrator
// rights when the target's directory needs them, and returns when the user
// has answered and the update is in place. Install does the same, and
// gives up when its ctx ends.
func (r *Release) Apply() error { return r.apply("") }

// apply is Apply; if keep is not empty, the replaced target is kept
// there instead of removed (any earlier file or directory at keep is
// removed first). A file target that is not moved aside is hard-linked
// to keep, or copied when the file system has no hard links, so the
// target is still replaced with one rename.
func (r *Release) apply(keep string) error {
	if r.staged == "" {
		return errors.New("update: nothing downloaded")
	}
	if r.private != "" {
		return r.applyElevated(context.Background())
	}
	if err := r.reverify(); err != nil {
		r.Discard()
		return err
	}
	st, err := os.Lstat(r.staged)
	if err != nil {
		return err
	}
	removeAside(r.target)
	if keep != "" {
		if err := os.RemoveAll(keep); err != nil {
			return err
		}
	}
	if !st.IsDir() && !replaceAside {
		if keep != "" {
			if err := linkOrCopy(r.target, keep); err != nil {
				return err
			}
		}
		if err := os.Rename(r.staged, r.target); err != nil {
			if keep != "" {
				os.Remove(keep)
			}
			return err
		}
		r.staged = ""
		syncDir(filepath.Dir(r.target))
		return nil
	}
	old := keep
	if old == "" {
		old = tempName(r.target, asideTag)
	}
	if err := os.Rename(r.target, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(r.staged, r.target); err != nil {
		if back := os.Rename(old, r.target); back != nil && !errors.Is(back, fs.ErrNotExist) {
			err = errors.Join(err, back) // old is where the program is now
		}
		return err
	}
	r.staged = ""
	syncDir(filepath.Dir(r.target))
	if keep == "" {
		os.RemoveAll(old)
	}
	return nil
}

// linkOrCopy makes dst a hard link to the regular file src, or a copy of
// it with the same permissions.
func linkOrCopy(src, dst string) error {
	if err := linkFile(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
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
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// linkFile is os.Link, a variable so that tests can take linkOrCopy's
// copy path.
var linkFile = os.Link

// replaceAside makes Apply move a file target aside before moving the
// update in, as Windows needs for a running executable. A variable so
// that tests can take that path on any system.
var replaceAside = runtime.GOOS == "windows"

// asideTag is the tempName tag of a target moved aside by Apply.
const asideTag = "old"

// removeAside removes what an earlier Apply moved aside from target and
// could not remove then: on Windows the old executable, which was still
// running. Errors are ignored: it may still be running.
func removeAside(target string) { removeTemps(target, asideTag, os.RemoveAll) }

// removeTemps calls remove for what tempName(target, tag) named.
func removeTemps(target, tag string, remove func(name string) error) {
	dir := filepath.Dir(target)
	prefix := "." + filepath.Base(target) + "." + tag + "-"
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || len(rest) != 12 {
			continue
		}
		if _, err := hex.DecodeString(rest); err != nil {
			continue
		}
		remove(filepath.Join(dir, e.Name()))
	}
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
