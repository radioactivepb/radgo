package filesync

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	s, err := New(memFolder{p.a}, memFolder{p.b}, filepath.Join(t.TempDir(), "state"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.now = clock
	s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if p.hook == nil {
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
