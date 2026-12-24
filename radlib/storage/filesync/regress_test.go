package filesync

import (
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// Bugs that the random tests found, each in a small test of its own.

// memPair is a pair of simulated folders with a clock that the test moves.
type memPair struct {
	t    *testing.T
	now  time.Time
	a, b *memDisk
	s    *Syncer
	hook func(side Side, op string, paths ...string) error
}

func newMemPair(t *testing.T, tick time.Duration) *memPair {
	p := &memPair{t: t, now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return p.now }
	p.a, p.b = newMemDisk("A", clock), newMemDisk("B", clock)
	p.a.tick, p.b.tick = tick, tick
	// The disks lose power in some tests, the state file never does.
	old := stateOptions
	stateOptions = &kv.Options{NoSync: true}
	s, err := New(memFolder{p.a}, memFolder{p.b}, filepath.Join(t.TempDir(), "state"), nil)
	stateOptions = old
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.now = clock
	s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			// The tests are about the user's files, not the marker.
			if _, _, ok := cutMark(path.Base(paths[0])); ok || p.hook == nil {
				return nil
			}
			return p.hook(side, op, paths...)
		}}
	}
	p.s = s
	return p
}

func (p *memPair) save(d *memDisk, path, data string) {
	p.t.Helper()
	if err := d.write(path, data, true); err != nil {
		p.t.Fatal(err)
	}
}

func (p *memPair) sync() {
	p.t.Helper()
	if _, err := p.s.Sync(ctx); err != nil {
		p.t.Fatalf("Sync: %v", err)
	}
}

func (p *memPair) want(path, data string) {
	p.t.Helper()
	for i, d := range []*memDisk{p.a, p.b} {
		if got, ok := d.files(false)[path]; !ok || got != data {
			p.t.Errorf("%v: %s = %q, %v; want %q", Side(i), path, got, ok, data)
		}
	}
}

// A file changes while it is read, in the clock tick of its last change and
// after the part that changes was read, and reading it takes long.
func TestEditDuringSlowRead(t *testing.T) {
	p := newMemPair(t, 2*time.Second)
	p.save(p.a, "x", "1111")
	p.sync()
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "unchanged" && side == A {
			p.hook = nil
			p.save(p.a, "x", "2222")
			p.now = p.now.Add(5 * time.Second)
		}
		return nil
	}
	p.sync()
	if p.hook != nil {
		t.Fatal("x was not read again")
	}
	p.now = p.now.Add(10 * time.Second)
	p.sync()
	p.want("x", "2222")
}

// A's clock is an hour ahead and copying takes an hour. So the copy on B has
// a time that is neither old nor in the future, but now.
func TestEditOfCopyFromTheFuture(t *testing.T) {
	p := newMemPair(t, 2*time.Second)
	p.a.skew = time.Hour
	p.save(p.a, "x", "1111")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "read" && side == A {
			p.hook = nil
			p.now = p.now.Add(time.Hour)
		}
		return nil
	}
	p.sync()
	p.save(p.b, "x", "2222")
	p.now = p.now.Add(10 * time.Second)
	p.sync()
	p.want("x", "2222")
}

// Two files have the same size and times, and their folders change places.
func TestSwappedFolders(t *testing.T) {
	p := newMemPair(t, 2*time.Second)
	for _, dir := range []string{"v1", "v2"} {
		if err := p.a.mkdir(dir); err != nil {
			t.Fatal(err)
		}
		p.save(p.a, dir+"/version", dir)
	}
	p.sync()
	p.now = p.now.Add(time.Hour)
	p.sync()
	for _, r := range [][2]string{{"v1", "x"}, {"v2", "v1"}, {"x", "v2"}} {
		if err := p.a.rename(r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	p.sync()
	p.want("v1/version", "v2")
	p.want("v2/version", "v1")
}

// The name of a conflict copy is not one of which the state still has a
// record: were the sync interrupted, the copy would look like a file that
// the other side deleted.
func TestConflictNameWithRecord(t *testing.T) {
	const c = "x (conflict 2026-12-22)"
	p := newMemPair(t, 1)
	p.save(p.a, "x", "0000")
	p.save(p.a, c, "1111")
	p.sync()
	p.now = p.now.Add(time.Hour)
	p.a.removeAll(c)
	p.b.removeAll(c)
	p.save(p.a, "x", "2222")
	p.save(p.b, "x", "1111")
	cut := errors.New("cut")
	p.s.beforeCommit = func() error {
		if len(p.b.files(false)) > 1 {
			return cut
		}
		return nil
	}
	if _, err := p.s.Sync(ctx); !errors.Is(err, cut) {
		t.Fatalf("Sync: %v", err)
	}
	p.s.beforeCommit = nil
	p.sync()
	p.want("x", "2222")
	p.want("x (conflict 2026-12-22 2)", "1111")
}

// On a side that ignores case, a name changes from "X" to "x" in two steps.
// Between them the user takes the name for a folder, twice.
func TestInterruptedCaseRename(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.fold = true
	p.save(p.a, "x", "1111")
	p.save(p.b, "X", "2222")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "move" && side == B && isReserved(paths[0]) && paths[1] == "x" {
			p.hook = nil
			if err := p.b.mkdir("X"); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if _, err := p.s.Sync(ctx); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("Sync: %v", err)
	}
	if p.hook != nil {
		t.Fatal("no rename in two steps")
	}
	for range 3 {
		p.now = p.now.Add(10 * time.Second)
		p.s.Sync(ctx)
	}
	for _, d := range []*memDisk{p.a, p.b} {
		found := false
		for q, c := range d.files(false) {
			found = found || c == "2222" && q != "x"
		}
		if !found {
			t.Errorf("%s: the file is not there:\n%s", d.name, show(d.files(true)))
		}
	}
}

// A deletion was cut off with the file moved aside, and the user gives its
// name to another file with the same content. That is not the one to delete.
func TestNameOfStuckFileTaken(t *testing.T) {
	for _, crash := range []bool{false, true} {
		p := newMemPair(t, 1)
		p.s.opt.KeepOld = -1
		p.save(p.a, "other", "o")
		p.save(p.a, "x", "one")
		p.later()
		// The user moves x to y on A. B gets y, but its x is stuck aside.
		if err := p.a.rename("x", "y"); err != nil {
			t.Fatal(err)
		}
		cut := false
		p.hook = func(side Side, op string, paths ...string) error {
			if cut = cut || side == B && op == "move" && paths[0] == "x"; cut && op == "remove" {
				return errCrash
			}
			return nil
		}
		if _, err := p.later(); !cut || !errors.Is(err, ErrIncomplete) {
			t.Fatalf("Sync: %v", err)
		}
		p.hook = nil
		// And back again on B.
		if err := p.b.rename("y", "x"); err != nil {
			t.Fatal(err)
		}
		if crash {
			// What is aside goes, and the power with it.
			gone := false
			p.hook = func(side Side, op string, paths ...string) error {
				if gone {
					return errCrash
				}
				gone = side == B && op == "remove" && strings.Contains(paths[0], "-h")
				return nil
			}
			p.s.beforeCommit = func() error {
				if gone {
					return errCrash
				}
				return nil
			}
			p.later()
			if !gone {
				t.Error("nothing was removed")
			}
			p.hook, p.s.beforeCommit = nil, nil
		}
		for range 3 {
			p.later()
		}
		p.want("x", "one")
		if got := p.a.files(false); len(got) != 2 {
			t.Errorf("A:\n%s", show(got))
		}
	}
}

// macOS keeps "._" files on drives that cannot store attributes. They are no
// files of the user, and they come and go with the file beside them.
func TestSidecars(t *testing.T) {
	for _, both := range []bool{false, true} {
		p := newMemPair(t, 1)
		p.b.sidecars, p.a.sidecars = true, both
		p.s.opt.MaxEntries = 4 // x, z, d, d/y
		p.save(p.a, "x", "one")
		p.mkdir(p.a, "d")
		p.save(p.a, "d/y", "two")
		p.save(p.b, "z", "three")
		p.save(p.b, "._Z", "attributes") // macOS may write it so
		p.sync()
		r, err := p.later()
		if err != nil || len(r.Done) != 0 || len(r.Skipped) != 0 {
			t.Errorf("both %v: second Sync: %+v, %v", both, r, err)
		}
		p.save(p.b, "x", "one, edited")
		p.a.removeAll("d")
		if r, err = p.later(); err != nil || len(r.Skipped) != 0 {
			t.Errorf("both %v: Sync: %+v, %v", both, r, err)
		}
		for _, d := range []*memDisk{p.a, p.b} {
			got := d.files(false)
			delete(got, "._Z")
			if len(got) != 2 || got["x"] != "one, edited" || got["z"] != "three" {
				t.Errorf("both %v: got\n%s", both, show(got))
			}
		}
	}
}

// macOS leaves the "._" file of one of our unfinished copies behind now and
// then. The next sync removes it, so that its folder can go too.
func TestLeftSidecar(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.sidecars = true
	p.save(p.a, "x", "one")
	p.mkdir(p.a, "d")
	p.save(p.a, "d/y", "two")
	p.sync()
	pre := "._" + reserved + p.s.st.pair
	for _, name := range []string{pre + "-t0-1", pre + "-h0-2", "d/" + pre + "-t0-3"} {
		p.save(p.b, name, "attributes")
	}
	p.save(p.b, "._"+reserved+"0123456789ab-t0-1", "of another pair")
	p.a.removeAll("d")
	r, err := p.later()
	if err != nil || len(r.Skipped) != 1 || !has(r.Skipped, B, "._"+reserved+"0123456789ab-t0-1", ErrName) {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(true); len(got) != 2+4 { // and the old version of d/y with its folders
		t.Errorf("left on B:\n%s", show(got))
	}
}

// A user's own file with such a name cannot be on such a drive. It is
// reported, and never deleted for its absence there.
func TestOwnSidecarName(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "._x", "mine")
	p.sync() // where nothing is special, it is a file like any other
	p.want("._x", "mine")
	p.b.removeAll("._x")
	p.save(p.b, "._alone", "left over")
	p.b.sidecars = true
	for range 2 {
		r, err := p.later()
		if err != nil || len(r.Done) != 0 || !has(r.Skipped, A, "._x", ErrName) || !has(r.Skipped, B, "._alone", ErrName) {
			t.Errorf("Sync: %+v, %v", r, err)
		}
	}
	if a, b := p.a.files(false), p.b.files(false); a["._x"] != "mine" || len(a) != 2 || b["._alone"] != "left over" || len(b) != 2 {
		t.Errorf("A:\n%sB:\n%s", show(a), show(b))
	}
}

// heldTree has a file that cannot be looked at, with a name that its side
// does not like.
type heldTree struct {
	refuseTree
	name string
	err  error
}

func (h heldTree) list(dir string) ([]node, error) {
	list, err := h.refuseTree.list(dir)
	for i, n := range list {
		if n.name == h.name {
			list[i] = node{name: n.name, err: h.err}
		}
	}
	return list, err
}

// A file is skipped for its name only if that is why it cannot be opened.
func TestHeldBadName(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "nul.txt", "1")
	p.save(p.b, "nul.txt", "1")
	p.sync()
	p.save(p.a, "nul.txt", "2")
	wrap := p.s.wrap
	hold := func(err error) {
		p.s.wrap = func(side Side, tr tree) tree {
			if tr = wrap(side, tr); side == A && err != nil {
				return heldTree{refuseTree{tr}, "nul.txt", err}
			}
			return refuseTree{tr}
		}
	}
	hold(fs.ErrPermission)
	if r, err := p.later(); !has(r.Failed, A, "nul.txt", fs.ErrPermission) || len(r.Skipped) != 0 {
		t.Errorf("held: %+v, %v", r, err)
	}
	hold(nil)
	if r, err := p.later(); err != nil || len(r.Done) != 1 || r.Done[0].Op != Replace {
		t.Errorf("free again: %+v, %v", r, err)
	}
	p.want("nul.txt", "2")
	hold(errors.New("no such device"))
	if r, err := p.later(); err != nil || !has(r.Skipped, A, "nul.txt", ErrName) {
		t.Errorf("a device: %+v, %v", r, err)
	}
}

// A run is killed after it deleted a file, alone or with its folder, and the
// power fails during the next one, once that has forgotten the file. It must
// not come back.
func TestKilledThenPowerCut(t *testing.T) {
	cut := errors.New("cut")
	for _, gone := range []string{"d/x", "d"} {
		for seed := range int64(200) {
			p := newMemPair(t, 1)
			p.save(p.a, "other", "o")
			p.mkdir(p.a, "d")
			p.save(p.a, "d/x", "one")
			p.sync()
			p.a.settle()
			p.b.settle()
			p.now = p.now.Add(time.Hour)
			p.a.removeAll(gone)
			p.a.settle()
			killed := false
			p.hook = func(_ Side, op string, paths ...string) error {
				if killed {
					return cut
				}
				if gone == "d" {
					killed = op == "rmdir" && paths[0] == "d"
				} else {
					killed = op == "move" && strings.Contains(paths[0], "-h")
				}
				return nil
			}
			if _, err := p.s.Sync(ctx); err == nil || !killed {
				t.Fatalf("Sync: %v", err)
			}
			p.hook = nil
			p.sync()
			p.b.powerCut(rand.New(rand.NewSource(seed)))
			p.sync()
			for _, d := range []*memDisk{p.a, p.b} {
				for f := range d.files(false) {
					if f != "other" && f != "d/" && !strings.HasPrefix(f, oldName+"/") {
						t.Fatalf("%s, seed %d: %s came back", gone, seed, f)
					}
				}
			}
		}
	}
}

// A synced folder with another one in it is a link now. Its files are
// forgotten, and the rest is synced.
func TestFolderBecomesLink(t *testing.T) {
	p := newPair(t, nil)
	if err := os.MkdirAll(filepath.Join(p.a.dir, "d", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := p.a.write("d/sub/x", "one", false); err != nil {
		t.Fatal(err)
	}
	if err := p.a.write("o", "one", false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(tempDir(t), "d")
	if err := os.Rename(filepath.Join(p.a.dir, "d"), other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(p.a.dir, "d")); err != nil {
		t.Skip(err)
	}
	if err := p.a.write("new", "one", false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.Sync(ctx); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(p.b.dir, "new")); err != nil {
		t.Error(err)
	}
}
