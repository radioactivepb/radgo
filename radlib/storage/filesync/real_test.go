package filesync

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// realDisk is a folder below the test's temporary folder.
type realDisk struct {
	dir string
	// saves gives each version that is saved a modification time of its own
	// if it is not nil. See newRealWorld.
	saves *atomic.Int64
}

// setTime is called for each version that is saved.
func (d realDisk) setTime(path string) error {
	if d.saves == nil {
		return nil
	}
	t := time.Unix(1.6e9+2*d.saves.Add(1), 0)
	return os.Chtimes(path, t, t)
}

// coarseTimes reports whether file times in dir have steps of 10 ms, as on
// exFAT, or more, as on HFS+ and FAT.
func coarseTimes(t testing.TB, dir string) bool {
	t.Helper()
	p := filepath.Join(dir, "times")
	defer os.Remove(p)
	for range 3 {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.ModTime().Nanosecond()%1e7 != 0 {
			return false
		}
		time.Sleep(7 * time.Millisecond)
	}
	return true
}

// realChangeTimes reports whether this system tells a file's change time.
func realChangeTimes(d any) bool {
	fi, err := os.Stat(d.(realDisk).dir)
	return err == nil && changeTime(fi) != 0
}

func (d realDisk) p(p string) string { return filepath.Join(d.dir, filepath.FromSlash(p)) }

func (d realDisk) write(p, data string, inPlace bool) error {
	fi, err := os.Lstat(d.p(p))
	if err == nil && fi.IsDir() {
		return fs.ErrExist
	}
	if inPlace {
		if err := os.WriteFile(d.p(p), []byte(data), 0o644); err != nil {
			return err
		}
		return d.setTime(d.p(p))
	}
	tmp := d.p(p) + ".saving"
	if err := os.WriteFile(tmp, []byte(data), 0o644); err != nil {
		return err
	}
	if err := d.setTime(tmp); err != nil {
		return err
	}
	err = os.Rename(tmp, d.p(p))
	if err != nil {
		// On Windows a sync that reads p stops it. Programs take their
		// temporary file away then.
		os.Remove(tmp)
	}
	return err
}

func (d realDisk) mkdir(p string) error     { return os.Mkdir(d.p(p), 0o755) }
func (d realDisk) removeAll(p string) error { return os.RemoveAll(d.p(p)) }

func (d realDisk) rename(p, q string) error {
	if _, err := os.Lstat(d.p(q)); err == nil {
		return fs.ErrExist
	}
	return os.Rename(d.p(p), d.p(q))
}

func (d realDisk) files(all bool) map[string]string {
	out := map[string]string{}
	filepath.WalkDir(d.dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || path == d.dir {
			return nil
		}
		rel, _ := filepath.Rel(d.dir, path)
		rel = filepath.ToSlash(rel)
		if isReserved(e.Name()) && !all {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if isSidecar(path) {
			return nil
		}
		switch {
		case e.IsDir():
			out[rel+"/"] = ""
		case e.Type().IsRegular():
			b, _ := os.ReadFile(path)
			out[rel] = string(b)
		default:
			out[rel] = "(" + e.Type().String() + ")"
		}
		return nil
	})
	return out
}

// isSidecar reports whether a file is one that macOS keeps beside another one
// on some drives, see tree.sidecars.
func isSidecar(path string) bool {
	owner, ok := strings.CutPrefix(filepath.Base(path), "._")
	if !ok || runtime.GOOS != "darwin" {
		return false
	}
	_, err := os.Lstat(filepath.Join(filepath.Dir(path), owner))
	return err == nil
}

// matches is filepath.Glob without the files of macOS.
func matches(t testing.TB, elem ...string) []string {
	t.Helper()
	list, err := filepath.Glob(filepath.Join(elem...))
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(list, isSidecar)
}

// tempDir is t.TempDir, checked to be where tests may delete files.
func tempDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Go puts the folders of tests in GOTMPDIR if that is set.
	tmp := os.Getenv("GOTMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(real, tmp+string(filepath.Separator)) {
		t.Fatalf("%s is not below %s", real, tmp)
	}
	if runtime.GOOS == "darwin" {
		// On an exFAT disk, the deepest folder of TestLongNames was once "not
		// empty" when Go removed it after the test. It is not known what was
		// in it; macOS makes files of its own there. So this tries again, and
		// says what it was.
		t.Cleanup(func() {
			for range 10 {
				err := os.RemoveAll(real)
				if err == nil {
					return
				}
				var pe *fs.PathError
				if errors.As(err, &pe) {
					left, _ := os.ReadDir(pe.Path)
					t.Logf("%v; there are %v", err, left)
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
	return real
}

// noSwapTree is a side without an exchange, like all of Windows.
type noSwapTree struct{ tree }

func (noSwapTree) swap(a, b string) error { return errUnsupportedSwap }

// newRealWorld is newWorld with two real folders and the real clock.
func newRealWorld(t testing.TB, seed int64) *world {
	w := newWorld(t, seed)
	w.now = time.Now()
	w.names = []string{"a", "b", "c.txt", "d", "e"} // the system may ignore case
	dir := tempDir(t)
	// The sync gets a clock that jumps ahead, so it may take the last step
	// of the disk's clock for over when it is not. Where the steps are long,
	// two saves of the same size would then look the same. And where nothing
	// but the size and that time is known of a file, as on exFAT and FAT, one
	// file moved over another would too, which is among the known limits.
	var saves *atomic.Int64
	if coarseTimes(t, dir) {
		saves = new(atomic.Int64)
	}
	var f [2]Folder
	for i, name := range []string{"A", "B"} {
		d := realDisk{dir: filepath.Join(dir, name), saves: saves}
		if err := os.Mkdir(d.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		w.disks[i], w.mem[i] = d, nil
		var err error
		if f[i], err = Dir(d.dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	opt := &Options{MaxDeletes: -1}
	if w.r.Intn(4) == 0 {
		opt.KeepOld = -1
	}
	w.noSwap = w.r.Intn(2) == 0
	w.open = func() (*Syncer, error) { return New(f[A], f[B], filepath.Join(dir, "state"), opt) }
	return w
}

// TestRealCrash stops syncs of real folders at random steps, while the user
// works on. The process lives on, so nothing written is lost.
func TestRealCrash(t *testing.T) {
	eachWorld(t, 60, func(t *testing.T, seed int64) {
		w := newRealWorld(t, seed)
		for range 3 {
			for range w.r.Intn(8) {
				w.act(Side(w.r.Intn(2)), "")
			}
			for range 1 + w.r.Intn(2) {
				var user func(Side, string, []string)
				if w.r.Intn(2) == 0 {
					user = w.meddle
				}
				crashed := w.crashAfter(w.r.Intn(1+w.r.Intn(250)), user)
				w.sync()
				w.hook = nil
				if *crashed {
					w.s.Close()
					w.s = nil
				} else {
					w.s.beforeCommit = nil
				}
			}
			w.settle()
			w.check()
		}
	})
}

// TestRealEdits lets the user work in real folders while syncs run.
func TestRealEdits(t *testing.T) {
	eachWorld(t, 60, func(t *testing.T, seed int64) {
		w := newRealWorld(t, seed)
		for range 3 {
			for range w.r.Intn(8) {
				w.act(Side(w.r.Intn(2)), "")
			}
			w.hook = func(side Side, op string, paths ...string) error {
				w.meddle(side, op, paths)
				return nil
			}
			w.sync()
			w.settle()
			w.check()
		}
	})
}

// unsureTree makes it happen that an original cannot be flushed, as on
// Windows while its owner deletes it.
type unsureTree struct {
	tree
	every int64 // fail each time after so many, 0 for never
	n     *atomic.Int64
}

func (t unsureTree) flush(files []io.Closer) []error {
	errs := t.tree.flush(files)
	for i, f := range files {
		if _, ok := f.(hookSource); !ok {
			continue
		}
		if t.every > 0 && t.n.Add(1)%t.every == 0 {
			errs[i] = errors.New("not flushed")
		}
	}
	return errs
}

// TestRealParallel has users who really work at the same time.
func TestRealParallel(t *testing.T) {
	eachWorld(t, 6, func(t *testing.T, seed int64) {
		w := newRealWorld(t, seed)
		s := w.syncer()
		s.now = time.Now
		unsure, n, every, wrap := new(atomic.Bool), new(atomic.Int64), int64(0), s.wrap
		if seed%3 == 0 {
			every = 7
		}
		s.onUnsure = func() { unsure.Store(true) }
		s.wrap = func(side Side, t tree) tree {
			return unsureTree{wrap(side, t), every, n}
		}
		// Each user has files of their own, so that it is known who saved
		// what last.
		stop, done := make(chan bool), make(chan map[string]string, 2)
		for i, d := range w.disks {
			go func() {
				r := rand.New(rand.NewSource(seed*2 + int64(i)))
				last := map[string]string{}
				defer func() { done <- last }()
				for n := 0; ; n++ {
					select {
					case <-stop:
						return
					default:
					}
					p := Side(i).String() + string(rune('0'+r.Intn(5)))
					if r.Intn(5) == 0 {
						if d.removeAll(p) == nil {
							delete(last, p)
						}
					} else {
						c := time.Now().Format("150405.000000000") + p
						// In place, so that a sync can meet a file half
						// written.
						if d.write(p, c, r.Intn(2) == 0) == nil {
							last[p] = c
						}
					}
					time.Sleep(time.Duration(r.Intn(300)) * time.Microsecond)
				}
			}()
		}
		for range 25 {
			w.plainSync(context.Background())
		}
		close(stop)
		want := <-done
		for p, c := range <-done {
			want[p] = c
		}
		s.now = func() time.Time { return w.now }
		w.now = time.Now().Add(time.Hour)
		w.settle()
		got := w.disks[A].files(false)
		for p, c := range want {
			if got[p] == c {
				continue
			}
			// What could not be flushed may be damaged by a power cut. So
			// without old versions the sync then keeps both.
			both := false
			for q, d := range got {
				both = both || d == c && strings.HasPrefix(q, p+" (conflict ")
			}
			if !both || !unsure.Load() || s.opt.KeepOld >= 0 {
				w.fatalf("%s is %q, last saved as %q", p, got[p], c)
			}
		}
		for p := range got {
			// Nor does its absence count as a deletion at first.
			if _, ok := want[p]; !ok && !strings.Contains(p, "conflict") && !unsure.Load() {
				w.fatalf("%s came back", p)
			}
		}
		w.check()
	})
}
