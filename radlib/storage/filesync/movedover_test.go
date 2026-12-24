package filesync

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// settledPair has files that are settled, so that a sync reads none of them
// again. All are saved at the same time, and those of four bytes look alike
// where there are no file numbers.
func settledPair(t *testing.T, plain bool) *memPair {
	p := newMemPair(t, 2*time.Second)
	p.a.plain, p.b.plain = plain, plain
	for _, d := range []string{"dir", "hidden"} {
		p.mkdir(p.a, d)
	}
	for name, data := range map[string]string{
		"x": "xxxx", "y": "yyyy", "z": "zzzz", "dir/d": "dddd", "hidden/h": "hhhh", "long": "longer",
		"empty1": "", "empty2": "",
	} {
		p.save(p.a, name, data)
	}
	p.now = p.now.Add(time.Hour)
	p.save(p.a, "late", "late")
	p.sync()
	for range 2 {
		p.now = p.now.Add(time.Hour)
		p.sync()
	}
	return p
}

// opened plans and returns the files that were read for that.
func (p *memPair) opened() (list []string) {
	p.t.Helper()
	hook := p.hook
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "open" {
			list = append(list, side.String()+" "+paths[0])
		}
		if hook != nil {
			return hook(side, op, paths...)
		}
		return nil
	}
	defer func() { p.hook = hook }()
	if _, err := p.s.Plan(ctx); err != nil {
		p.t.Fatal(err)
	}
	slices.Sort(list)
	return list
}

// Without file numbers, a file moved over another one of its size and time
// shows only in the place that it left (#230).
func TestMovedOverSameSizeAndTime(t *testing.T) {
	alike := []string{"A dir/d", "A hidden/h", "A x", "A y", "A z"}
	but := func(names ...string) []string {
		return slices.DeleteFunc(slices.Clone(alike), func(s string) bool { return slices.Contains(names, s[2:]) })
	}
	move := func(p *memPair, from, to string) {
		p.t.Helper()
		p.lose(p.a, to)
		p.rename(p.a, from, to)
	}
	for _, c := range []struct {
		name     string
		reliable bool
		do       func(p *memPair)
		reads    []string
	}{
		{"nothing gone", false, func(p *memPair) {}, nil},
		{"only new files", false, func(p *memPair) { p.save(p.a, "new", "nnnn") }, nil},
		{"deleted", false, func(p *memPair) { p.lose(p.a, "x") }, but("x")},
		{"an empty one deleted", false, func(p *memPair) { p.lose(p.a, "empty1") }, nil},
		{"one over another", false, func(p *memPair) { move(p, "x", "y") }, but("x")},
		{"a chain", false, func(p *memPair) { move(p, "x", "y"); p.rename(p.a, "z", "x") }, but("z")},
		{"from a folder that is gone", false, func(p *memPair) {
			move(p, "dir/d", "y")
			p.lose(p.a, "dir")
		}, but("dir/d")},
		{"a folder took the place", false, func(p *memPair) { move(p, "x", "y"); p.mkdir(p.a, "x") }, but("x")},
		{"a longer file took the place", false, func(p *memPair) {
			move(p, "x", "y")
			p.save(p.a, "x", "xxxxxxxx")
		}, but("x")},
		{"reliable, deleted", true, func(p *memPair) { p.lose(p.a, "x") }, nil},
		{"reliable, one over another", true, func(p *memPair) { move(p, "x", "y") }, []string{"A y"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := settledPair(t, !c.reliable)
			c.do(p)
			got := p.opened()
			slices.Sort(c.reads)
			if !slices.Equal(got, c.reads) {
				t.Errorf("read %q, want %q", got, c.reads)
			}
			want := p.a.files(false)
			p.sync()
			p.sync()
			if !maps.Equal(p.a.files(false), want) || !maps.Equal(p.b.files(false), want) {
				t.Errorf("A:\n%sB:\n%swant\n%s", show(p.a.files(false)), show(p.b.files(false)), show(want))
			}
		})
	}
}

func (p *memPair) lose(d *memDisk, path string) {
	p.t.Helper()
	if err := d.removeAll(path); err != nil {
		p.t.Fatal(err)
	}
}

// What cannot be listed is not gone.
func TestMovedOverHiddenFolder(t *testing.T) {
	p := settledPair(t, true)
	p.lose(p.a, "y")
	p.rename(p.a, "hidden/h", "y")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "list" && side == A && paths[0] == "hidden" {
			return errors.New("no access")
		}
		return nil
	}
	if got := p.opened(); len(got) != 0 {
		t.Errorf("read %q", got)
	}
	p.s.Sync(ctx)
	p.hook = nil
	p.sync()
	p.want("y", "hhhh")
}

// The place that gives a file away may be forgotten by a sync that does not
// bring the file over.
func TestMovedOverNotBroughtOver(t *testing.T) {
	for _, c := range []struct {
		name, op string
		side     Side
		path     string
		edit     bool // x is edited on B, so it comes back and leaves no trace
		noOld    bool
	}{
		{name: "not read", op: "open", side: A, path: "y"},
		{name: "not read, no old versions", op: "open", side: A, path: "y", noOld: true},
		{name: "not written", op: "create", side: B},
		{name: "not written, old place edited", op: "create", side: B, edit: true},
		{name: "not read, old place edited", op: "open", side: A, path: "y", edit: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := settledPair(t, true)
			if c.noOld {
				p.s.opt.KeepOld = -1
			}
			p.lose(p.a, "y")
			p.rename(p.a, "x", "y")
			if c.edit {
				p.save(p.b, "x", "edit")
			}
			fail := true
			p.hook = func(side Side, op string, paths ...string) error {
				if !fail || op != c.op || side != c.side {
					return nil
				}
				// A new file is made under a name of ours; on B only y is new.
				if op == "create" && !strings.HasPrefix(paths[0], reserved) || op == "open" && paths[0] != c.path {
					return nil
				}
				return errors.New("I/O error")
			}
			if _, err := p.s.Sync(ctx); !errors.Is(err, ErrIncomplete) {
				t.Fatalf("Sync: %v", err)
			}
			if got := p.b.files(false); c.noOld && got["x"] != "xxxx" {
				t.Errorf("B lost what it cannot get:\n%s", show(got))
			}
			fail = false
			p.now = p.now.Add(time.Hour)
			p.sync()
			p.sync()
			p.want("y", "xxxx")
			if c.edit {
				p.want("x", "edit")
			}
		})
	}
}

// A sync that is refused forgets nothing, but the user may put the lost files
// back. Then y is all that is wrong, and nothing gives it away any more.
func TestMovedOverRefused(t *testing.T) {
	p := settledPair(t, true)
	p.s.opt.MaxDeletes = 1
	old := p.a.root.clone()
	for _, name := range []string{"y", "z", "long"} {
		p.lose(p.a, name)
	}
	p.rename(p.a, "x", "y")
	var stop *DeleteError
	if _, err := p.s.Sync(ctx); !errors.As(err, &stop) {
		t.Fatal(err)
	}
	for _, name := range []string{"x", "z", "long"} {
		p.a.root.kids[name] = old.kids[name]
	}
	p.now = p.now.Add(time.Hour)
	p.sync()
	p.want("y", "xxxx")
}

// d/y was moved to z on A, and x over it, while B cannot list d. So B has the
// content of y twice for a while. If its user deletes z, d/y stays.
func TestMovedOverUnseen(t *testing.T) {
	for _, plain := range []bool{true, false} {
		for _, keep := range []time.Duration{0, -1} {
			p := settledPair(t, plain)
			p.s.opt.KeepOld = keep
			p.lose(p.a, "z")
			p.sync()
			p.rename(p.a, "dir/d", "z")
			p.rename(p.a, "x", "dir/d")
			p.hook = func(side Side, op string, paths ...string) error {
				if op == "list" && side == B && paths[0] == "dir" {
					return errors.New("no access")
				}
				return nil
			}
			if _, err := p.s.Sync(ctx); !errors.Is(err, ErrIncomplete) {
				t.Fatal(err)
			}
			p.hook = nil
			p.want("z", "dddd")
			p.lose(p.b, "z")
			for range 3 {
				p.now = p.now.Add(time.Hour)
				p.s.Sync(ctx)
			}
			for i, d := range []*memDisk{p.a, p.b} {
				if c := contents(d); c["dddd"] != 1 || c["xxxx"] != 1 {
					t.Errorf("plain %v, KeepOld %v, %v:\n%s", plain, keep, Side(i), show(d.files(false)))
				}
			}
		}
	}
}

// A sync that replaced y on B with the moved x is killed, and the old y comes
// back on A. Then y on B looks like the old one, but is not.
func TestMovedOverThenBroughtBack(t *testing.T) {
	for _, plain := range []bool{true, false} {
		for _, keep := range []time.Duration{0, -1} {
			for n := 0; ; n++ {
				p := settledPair(t, plain)
				p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
				old := p.a.root.kids["y"]
				hash := func() digest { f, _, _, _ := p.s.st.load(); return f["y"].hash }
				before := hash()
				p.lose(p.a, "y")
				p.rename(p.a, "x", "y")
				if !p.killAt(n) {
					break
				}
				if plain && hash() != before {
					// That was noted, so this is just another file of the same
					// size and time, see the package docs.
					continue
				}
				p.a.root.kids["y"] = old
				p.a.settle()
				for range 4 {
					p.later()
				}
				for i, d := range []*memDisk{p.a, p.b} {
					if f := d.files(false); f["y"] != "yyyy" || f["x"] != "" {
						t.Errorf("plain %v, KeepOld %v, killed at %d, %v:\n%s", plain, keep, n, Side(i), show(f))
					}
				}
			}
		}
	}
}

// The sync that deletes x on B is killed, and B's user moves x over y before the
// next one. That one drops the record of x, but still learns of y from it.
func TestMovedOverAfterKill(t *testing.T) {
	moved := 0
	for n := 0; ; n++ {
		p := settledPair(t, true)
		p.lose(p.a, "x")
		if !p.killAt(n) {
			break
		}
		if p.b.files(false)["x"] == "" {
			continue
		}
		moved++
		p.lose(p.b, "y")
		p.rename(p.b, "x", "y")
		for range 4 {
			p.later()
		}
		for i, d := range []*memDisk{p.a, p.b} {
			if f := d.files(false); f["y"] != "xxxx" || f["x"] != "" {
				t.Errorf("killed at %d, %v:\n%s", n, Side(i), show(f))
			}
		}
	}
	if moved == 0 {
		t.Error("nothing was moved")
	}
}

// Two files saved right after each other can have the same time on every
// Windows drive. After both are synced, B's user deletes one and gives its name
// to the other, and the sync of that is cut off. This is what TestRealCrash
// found on Windows (#230).
func TestRealMovedOver(t *testing.T) {
	for _, kill := range []bool{false, true} {
		p := newPair(t, nil)
		p.write(p.b, "a=00002", "c.txt=00001")
		at := time.Now().Add(-time.Hour)
		for _, name := range []string{"a", "c.txt"} {
			if err := os.Chtimes(p.b.p(name), at, at); err != nil {
				t.Fatal(err)
			}
		}
		p.syncFor(3)
		p.b.removeAll("c.txt")
		if err := p.b.rename("a", "c.txt"); err != nil {
			t.Fatal(err)
		}
		if kill {
			killed := false
			p.s.wrap = func(side Side, tr tree) tree {
				return hookTree{tr, func(op string, paths ...string) error {
					if killed = killed || side == A && op == "move"; killed {
						return errCrash
					}
					return nil
				}}
			}
			p.s.beforeCommit = func() error {
				if killed {
					return errCrash
				}
				return nil
			}
			p.s.Sync(ctx)
			p.s.wrap, p.s.beforeCommit = nil, nil
			if !killed {
				t.Fatal("not killed")
			}
		}
		p.syncFor(2)
		p.wantBoth("c.txt=00002")
	}
}
