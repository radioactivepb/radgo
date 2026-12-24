package filesync

import (
	"errors"
	"maps"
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
