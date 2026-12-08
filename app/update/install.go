package update

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/archive/extract"
	"git.radon.win/radon/radlib-go/compress/bsdiff"
	"git.radon.win/radon/radlib-go/compress/xz"
	"git.radon.win/radon/radlib-go/compress/zstd"
)

// Install downloads, verifies and applies the release: Download followed
// by Apply. progress, if not nil, is called as bytes arrive.
func (r *Release) Install(ctx context.Context, progress func(done, total int64)) error {
	if err := r.Download(ctx, progress); err != nil {
		return err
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
	if r.staged == "" {
		return nil
	}
	err := os.RemoveAll(r.staged)
	r.staged = ""
	return err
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
	name := tempName(r.target, "download")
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
	return r.stageFile(bytes.NewReader(out), nil)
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
		return r.stageFile(src, nil)
	}
	// A compressed download: the result is checked against FileSHA256
	// (and limited to FileSize) when the manifest gives them.
	if r.Asset.FileSize > 0 {
		src = io.LimitReader(src, r.Asset.FileSize+1)
	}
	h := sha256.New()
	return r.stageFile(src, h)
}

// stageFile writes the new executable next to the target. If h is not
// nil the content is hashed and checked against FileSHA256.
func (r *Release) stageFile(src io.Reader, h hash.Hash) error {
	mode := fs.FileMode(0o755)
	if st, err := os.Stat(r.target); err == nil {
		mode = st.Mode().Perm()
	}
	name := tempName(r.target, "new")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	w := io.Writer(f)
	if h != nil {
		w = io.MultiWriter(f, h)
	}
	n, err := io.Copy(w, src)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && h != nil {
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
	r.staged = name
	return nil
}

// stageArchive unpacks an archive download into a directory next to the
// target.
func (r *Release) stageArchive(dl string) error {
	defer os.Remove(dl)
	dir := tempName(r.target, "new")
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
		inner := tempName(r.target, "new")
		if err := os.Rename(root, inner); err != nil {
			os.RemoveAll(dir)
			return err
		}
		os.Remove(dir)
		root = inner
	}
	r.staged = root
	return nil
}

// Apply swaps the staged update into place. A file is replaced with one
// rename, so the target is never missing or half written; the running
// program keeps the old file open and is unaffected until it restarts.
// A directory is moved aside, replaced, and the old one removed.
func (r *Release) Apply() error {
	if r.staged == "" {
		return errors.New("update: nothing downloaded")
	}
	st, err := os.Stat(r.staged)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		if err := os.Rename(r.staged, r.target); err != nil {
			return err
		}
		r.staged = ""
		syncDir(filepath.Dir(r.target))
		return nil
	}
	old := tempName(r.target, "old")
	if err := os.Rename(r.target, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(r.staged, r.target); err != nil {
		os.Rename(old, r.target)
		return err
	}
	r.staged = ""
	syncDir(filepath.Dir(r.target))
	os.RemoveAll(old)
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
