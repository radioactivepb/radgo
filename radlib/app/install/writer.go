package install

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// writer writes files and folders for Install, recording each one before
// it exists (SR0 I9, and the record-first order of DECISIONS #497).
type writer struct {
	d     *dirs.Dirs
	rec   *record
	roots *roots
}

func (w *writer) save() error { return w.rec.save(w.d) }

// mkdirAll makes dir and any missing parents up to its root, recording
// each folder it creates. A root itself (or the install folder's parent)
// is made with os.MkdirAll and not recorded: those are the user's
// standard folders. An existing component must be a folder, not a link.
func (w *writer) mkdirAll(dir string) error {
	var root string
	if dir == w.roots.dir || within(dir, w.roots.dir) {
		root = w.roots.parent
	} else {
		r, _, ok := w.roots.locate(dir)
		if !ok && !slices.Contains(w.roots.others, dir) {
			return fmt.Errorf("install: %s is outside the install folders", dir)
		}
		if !ok {
			r = dir
		}
		root = r
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if dir == root {
		return nil
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	p := root
	for _, c := range splitPath(rel) {
		p = filepath.Join(p, c)
		fi, err := os.Lstat(p)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("install: %s is in the way (not a folder)", p)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !slices.Contains(w.rec.Dirs, p) {
			w.rec.Dirs = append(w.rec.Dirs, p)
			if err := w.save(); err != nil {
				return err
			}
		}
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func splitPath(rel string) []string {
	var parts []string
	for rel != "." && rel != "" {
		dir, base := filepath.Split(rel)
		parts = append([]string{base}, parts...)
		rel = filepath.Clean(dir)
		if dir == "" {
			break
		}
	}
	return parts
}

// plan records path as being written (no hash yet), unless the record
// already lists it.
func (w *writer) plan(path string) error {
	if _, ok := w.rec.entry(path); ok {
		return nil
	}
	w.rec.setEntry(entry{Path: path})
	return w.save()
}

// writeFile writes path from src through a temporary file in the same
// folder and a rename, which replaces a link at path instead of
// following it, then records the content's hash.
func (w *writer) writeFile(path string, src io.Reader, perm fs.FileMode) error {
	if err := w.mkdirAll(filepath.Dir(path)); err != nil {
		return err
	}
	if fi, err := os.Lstat(path); err == nil && fi.IsDir() {
		return fmt.Errorf("install: %s is in the way (a folder)", path)
	}
	if err := w.plan(path); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".radlib-install-*")
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), src)
	if err == nil {
		err = tmp.Chmod(perm)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	w.rec.setEntry(entry{Path: path, SHA256: hex.EncodeToString(h.Sum(nil))})
	return w.save()
}

// rehash records the current content of a file Install wrote and then
// changed (the desktop file after sys/assoc adds its types).
func (w *writer) rehash(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	sum, err := hashReader(f)
	f.Close()
	if err != nil {
		return err
	}
	w.rec.setEntry(entry{Path: path, SHA256: sum})
	return w.save()
}

// symlink makes path a link to target, replacing a link the record
// lists; anything else at path gives ErrExists.
func (w *writer) symlink(target, path string) error {
	if err := w.mkdirAll(filepath.Dir(path)); err != nil {
		return err
	}
	if fi, err := os.Lstat(path); err == nil {
		e, ours := w.rec.entry(path)
		if !ours || e.Link == "" || fi.Mode()&fs.ModeSymlink == 0 {
			return fmt.Errorf("%w: %s", ErrExists, path)
		}
	}
	if err := w.plan(path); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".radlib-install-link-"+filepath.Base(path))
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	w.rec.setEntry(entry{Path: path, Link: target})
	return w.save()
}
