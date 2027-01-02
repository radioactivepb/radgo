package install

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// writer writes files and folders for Install, recording each one before
// it exists (SR0 I9, and the record-first order of DECISIONS #497).
type writer struct {
	d     *dirs.Dirs
	rec   *record
	roots *roots
	// approved are existing files Install may replace though the record
	// does not list them (a desktop file radlib wrote, see checkDesktopFree).
	approved map[string]bool
	// adopt lets a file in the install folder that the record does not
	// list be replaced by the same content, and recorded. Only for a setup
	// program's files in the default folder. A program that installs
	// Files from the folder it runs in could otherwise take the user's
	// data there for its own.
	adopt bool
	// batch, while many files are written, lets saveSoon skip a save when
	// the last one is recent: the record is rewritten whole each time.
	batch bool
	saved time.Time
	// defaultsErr is for Installation.DefaultsErr.
	defaultsErr error
	wait        patience // for files that others have open
}

// hash is hashFile, tried again while another program keeps the file to
// itself: a file that cannot be read for a moment would count as somebody
// else's.
func (w *writer) hash(path string) (sum string, err error) {
	err = w.wait.again(func() (err error) {
		sum, err = hashFile(path)
		return err
	})
	return sum, err
}

// check reports whether Install may write path (SR0 M3: never replace
// what Install did not write). Yes when nothing is there; when the
// record lists the file with its current content; when newSum, the
// content about to be written, equals what is there; when the record
// lists it as the program (Install chose that path itself, and
// app/update replaces the file in place); when it is a shortcut that
// still starts the program (see roots.ourShortcut); or when the record lists it
// as planned (an install stopped between the rename and the hash: plan
// records a path only once check cleared it) and roots.plannedOurs
// says so.
func (w *writer) check(path string, newSum func() (string, error)) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("%w: %s (a folder)", ErrExists, path)
	}
	if w.approved[path] && fi.Mode().IsRegular() {
		return nil
	}
	e, listed := w.rec.entry(path)
	if listed && fi.Mode().IsRegular() && e.Link == "" {
		inDir := within(path, w.roots.dir)
		if inDir && path == w.rec.Target || e.SHA256 == "" && e.Next == "" && w.roots.plannedOurs(path) {
			return nil
		}
		if cur, err := w.hash(path); err == nil {
			if e.has(cur) {
				return nil
			}
		}
	}
	if fi.Mode().IsRegular() && w.ourShortcut(path) {
		return nil
	}
	// The same bytes: nothing of the user's is lost. With adopt that holds
	// for a file the record does not list too: an uninstall left it
	// there, or the record was lost.
	if newSum != nil && fi.Mode().IsRegular() && (listed && e.Link == "" || w.adopt && within(path, w.roots.dir)) {
		if cur, err := w.hash(path); err == nil {
			if want, err := newSum(); err == nil && want == cur {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: %s", ErrExists, path)
}

// ourShortcut is roots.ourShortcut for the file at path.
func (w *writer) ourShortcut(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return w.roots.ourShortcut(path, f, w.rec.Target)
}

// checkLink reports whether Install may replace the link at path: yes
// when nothing is there, or the record lists a link there with the
// target it has now.
func (w *writer) checkLink(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if e, ok := w.rec.entry(path); ok && e.Link != "" && fi.Mode()&fs.ModeSymlink != 0 {
		if t, err := os.Readlink(path); err == nil && t == e.Link {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrExists, path)
}

func (w *writer) save() error {
	err := w.rec.save(w.d)
	w.saved = time.Now()
	return err
}

// saveSoon is save for a change the record can do without for a moment.
func (w *writer) saveSoon() error {
	if w.batch && time.Since(w.saved) < 500*time.Millisecond {
		return nil
	}
	return w.save()
}

// planAll is plan for many files at once, with one save: the folders
// they need and the files with the content to come, which sum returns. A
// stopped install then leaves nothing that the record does not know, and
// a file that somebody else makes at a planned place is not taken for
// Install's.
func (w *writer) planAll(paths []string, sum func(path string) (string, error)) error {
	dirs := map[string]bool{}
	for _, p := range w.rec.Dirs {
		dirs[pathKey(p)] = true
	}
	seen := map[string]bool{}
	for _, p := range paths {
		var add []string
		for d := filepath.Dir(p); !seen[d] && within(d, w.roots.parent); d = filepath.Dir(d) {
			seen[d] = true
			if _, err := os.Lstat(d); errors.Is(err, fs.ErrNotExist) && !dirs[pathKey(d)] {
				dirs[pathKey(d)] = true
				add = append(add, d)
			}
		}
		slices.Reverse(add) // parents first, as mkdirAll makes them
		w.rec.Dirs = append(w.rec.Dirs, add...)
		e, listed := w.rec.entry(p)
		if !listed {
			e = entry{}
		}
		e.Path = p
		// Planned by an earlier radgo, which kept no hash: whatever is
		// there counts as Install's until it is written.
		open := listed && e.SHA256 == "" && e.Next == ""
		if e.Next != "" {
			// From an install that was stopped: which of the two is there?
			if cur, err := hashFile(p); err == nil && cur == e.Next {
				e.SHA256 = cur
			}
			e.Next = ""
		}
		if e.Link == "" && !open {
			next, err := sum(p)
			if err != nil {
				return err
			}
			if next != e.SHA256 {
				e.Next = next
			}
		}
		w.rec.setEntry(e)
	}
	return w.save()
}

// replaceFile moves the finished temporary file tmp to path. Windows
// replaces it with one that first moves a running program aside.
var replaceFile = func(_ *writer, tmp, path string) error { return os.Rename(tmp, path) }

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
		if !slices.ContainsFunc(w.rec.Dirs, func(d string) bool { return samePathName(d, p) }) {
			w.rec.Dirs = append(w.rec.Dirs, p)
			if err := w.save(); err != nil {
				return err
			}
		}
		if err := w.wait.mkdir(p, 0o755); err != nil {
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
// following it, then records the content's hash. Something at path
// that Install did not write gives ErrExists (see check).
func (w *writer) writeFile(path string, src io.Reader, perm fs.FileMode) error {
	if err := w.mkdirAll(filepath.Dir(path)); err != nil {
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
	sum := hex.EncodeToString(h.Sum(nil))
	if err == nil && isDesktop(path) {
		sum, err = sumFile(path, tmp.Name())
	}
	if err == nil {
		err = w.check(path, func() (string, error) { return sum, nil })
	}
	if err == nil {
		err = w.plan(path)
	}
	if err == nil {
		err = w.wait.again(func() error { return replaceFile(w, tmp.Name(), path) })
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	w.rec.setEntry(entry{Path: path, SHA256: sum})
	return w.saveSoon()
}

// rehash records the current content of a file Install wrote and then
// changed (the desktop file after sys/assoc adds its types).
func (w *writer) rehash(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	sum, err := contentSum(path, f)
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
	if err := w.checkLink(path); err != nil {
		return err
	}
	if err := w.plan(path); err != nil {
		return err
	}
	// A new random name each try: never remove a file that is there.
	var tmp string
	for i := 0; ; i++ {
		var b [8]byte
		rand.Read(b[:])
		tmp = filepath.Join(filepath.Dir(path), ".radlib-install-link-"+hex.EncodeToString(b[:]))
		err := os.Symlink(target, tmp)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || i == 9 {
			return err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	w.rec.setEntry(entry{Path: path, Link: target})
	return w.save()
}
