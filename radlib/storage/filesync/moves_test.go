package filesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/glob"
)

// moves returns the moves that the state remembers.
func (p *memPair) moves() []moved {
	p.t.Helper()
	_, _, m, err := p.s.st.load()
	if err != nil {
		p.t.Fatal(err)
	}
	return m
}

func (p *memPair) rename(d *memDisk, from, to string) {
	p.t.Helper()
	if err := d.rename(from, to); err != nil {
		p.t.Fatal(err)
	}
}

// deletes makes a plan and checks what it counts.
func (p *memPair) deletes(want int) {
	p.t.Helper()
	p.now = p.now.Add(time.Hour)
	pl, err := p.s.Plan(ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	if pl.Deletes != [2]int{0, want} {
		p.t.Errorf("Deletes = %v, want %d on B; %v", pl.Deletes, want, pl.Actions)
	}
}

// folderPair has a folder of six files and some more, synced, and a sync that
// may delete one file.
func folderPair(t *testing.T) *memPair {
	p := newMemPair(t, 1)
	p.s.opt.MaxDeletes = 1
	p.mkdir(p.a, "d")
	for i := range 6 {
		p.save(p.a, fmt.Sprint("d/", i), fmt.Sprint("content ", i))
	}
	for i := range 4 {
		p.save(p.a, fmt.Sprint("other", i), fmt.Sprint("other ", i))
	}
	p.later()
	p.later()
	p.now = p.now.Add(time.Hour)
	return p
}

// cutAt runs a sync that stops at its n-th step. It reports whether there was
// one.
func (p *memPair) cutAt(n int, how string) (cut bool) {
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	left := n
	step := func() error {
		if left--; left < 0 {
			cut = true
			if how != "canceled" {
				return errCrash
			}
			cancel()
		}
		return nil
	}
	p.hook = func(Side, string, ...string) error { return step() }
	p.s.beforeCommit = step
	p.s.Sync(c)
	p.hook, p.s.beforeCommit = nil, nil
	if cut && how == "power cut" {
		r := rand.New(rand.NewSource(int64(n)))
		p.a.powerCut(r)
		p.b.powerCut(r)
	}
	return cut
}

// A folder is moved, and the sync of that is stopped at each of its steps, in
// each way. The next one does not take the rest for deletions.
func TestInterruptedMove(t *testing.T) {
	for _, how := range []string{"canceled", "killed", "power cut"} {
		for _, keep := range []time.Duration{0, -1} {
			for n := 0; ; n++ {
				p := folderPair(t)
				p.s.opt.KeepOld = keep
				p.s.maxBatch = 1 + n%3
				p.rename(p.a, "d", "e")
				if !p.cutAt(n, how) {
					break
				}
				if _, err := p.later(); err != nil {
					t.Fatalf("%s at %d, KeepOld %v: %v", how, n, keep, err)
				}
				p.want("e/3", "content 3")
				if a, b := p.a.files(false), p.b.files(false); !maps.Equal(a, b) || len(a) != 11 {
					t.Fatalf("%s at %d, KeepOld %v: A:\n%sB:\n%s", how, n, keep, show(a), show(b))
				}
				if m := p.moves(); len(m) != 0 {
					t.Fatalf("%s at %d: still remembered: %v", how, n, m)
				}
			}
		}
	}
}

// stopAfter cancels a sync when n files were copied to B.
func (p *memPair) stopAfter(n int) {
	p.t.Helper()
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	p.s.maxBatch = 1
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && strings.Contains(paths[0], "-t") {
			if n--; n == 0 {
				cancel()
			}
		}
		return nil
	}
	if _, err := p.s.Sync(c); !errors.Is(err, context.Canceled) {
		p.t.Fatalf("not stopped: %v", err)
	}
	p.hook = nil
	p.now = p.now.Add(time.Hour)
}

// After an interrupted move, only its own deletions are left out of the count.
func TestDeletionsAfterInterruptedMove(t *testing.T) {
	t.Run("a copy of a moved file", func(t *testing.T) {
		p := folderPair(t)
		p.save(p.a, "twin", "content 0")
		p.later()
		p.now = p.now.Add(time.Hour)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.a.removeAll("twin")
		p.deletes(1)
	})
	t.Run("moved on", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.rename(p.a, "e", "f")
		p.deletes(0)
		p.stopAfter(2)
		p.rename(p.a, "f", "g")
		p.deletes(0)
		p.later()
		p.want("g/5", "content 5")
	})
	t.Run("cut off twice, then moved on", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.stopAfter(1)
		p.rename(p.a, "e", "f")
		p.deletes(0)
		p.later()
		if n := contents(p.a)["content 0"]; n != 1 {
			t.Errorf("A:\n%s", show(p.a.files(false)))
		}
	})
	t.Run("a folder changes case", func(t *testing.T) {
		p := newMemPair(t, 1)
		p.a.fold, p.b.fold = true, true
		p.s.opt.MaxDeletes = 1
		p.mkdir(p.a, "Top")
		p.mkdir(p.a, "Top/d")
		for i := range 6 {
			p.save(p.a, fmt.Sprint("Top/d/", i), fmt.Sprint("content ", i))
		}
		p.save(p.a, "other", "other")
		p.later()
		p.later()
		p.now = p.now.Add(time.Hour)
		p.rename(p.a, "Top/d", "Top/e")
		p.stopAfter(3)
		p.rename(p.a, "Top", "top")
		p.deletes(0)
		// Cut off again right after the new spelling is there.
		c, cancel := context.WithCancel(ctx)
		p.hook = func(side Side, op string, paths ...string) error {
			if side == B && op == "create" {
				cancel()
			}
			return nil
		}
		p.s.Sync(c)
		p.hook = nil
		p.deletes(0)
		p.later()
		p.want("top/e/5", "content 5")
	})
	t.Run("a hidden folder changes case", func(t *testing.T) {
		for _, side := range []Side{A, B} {
			p := newMemPair(t, 1)
			p.a.fold, p.b.fold = true, true
			p.mkdir(p.a, "Top")
			p.mkdir(p.a, "Top/h")
			p.save(p.a, "Top/h/f", "content")
			p.save(p.a, "other", "other")
			p.later()
			p.later()
			p.rename(p.a, "Top/h/f", "Top/g")
			p.rename([]*memDisk{p.a, p.b}[side], "Top", "top")
			p.hook = func(_ Side, op string, paths ...string) error {
				if op == "list" && strings.EqualFold(paths[0], "top/h") {
					return fs.ErrPermission
				}
				return nil
			}
			p.later()
			p.hook = nil
			p.deletes(0)
			p.later()
			p.later()
			if m := p.moves(); len(m) != 0 {
				t.Errorf("still remembered: %v", m)
			}
		}
	})
	t.Run("moved back", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.rename(p.a, "e", "d")
		p.deletes(0)
		p.later()
		p.want("d/5", "content 5")
	})
	t.Run("moved, then deleted", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.a.removeAll("e")
		p.deletes(6)
	})
	t.Run("moved, then changed", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.save(p.b, "e/0", "CONTENT 0")
		p.deletes(1)
	})
	t.Run("a later copy, deleted", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(6)
		p.copyFolder(p.a, "e", "f")
		p.later()
		p.later()
		if m := p.moves(); len(m) != 0 {
			t.Errorf("still remembered: %v", m)
		}
		p.a.removeAll("f")
		p.deletes(6)
	})
	t.Run("a copy while the folder is hidden, deleted", func(t *testing.T) {
		p := folderPair(t)
		p.copyFolder(p.a, "d", "f")
		p.hook = func(side Side, op string, paths ...string) error {
			if side == B && op == "list" && paths[0] == "d" {
				return fs.ErrPermission
			}
			return nil
		}
		if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
			t.Error(err)
		}
		p.hook = nil
		p.a.removeAll("f")
		p.deletes(6)
	})
	t.Run("a link in the old place", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.a.root.kids["d"] = p.a.node(kindLink)
		p.later()
		p.later()
		if m := p.moves(); len(m) != 0 {
			t.Errorf("still remembered: %v", m)
		}
	})
	t.Run("made again", func(t *testing.T) {
		p := folderPair(t)
		p.rename(p.a, "d", "e")
		p.stopAfter(3)
		p.mkdir(p.a, "d") // they are back
		for i := range 6 {
			p.save(p.a, fmt.Sprint("d/", i), fmt.Sprint("content ", i))
		}
		p.later()
		if m := p.moves(); len(m) != 0 {
			t.Errorf("still remembered: %v", m)
		}
		p.a.removeAll("d")
		p.deletes(6)
	})
}

func (p *memPair) copyFolder(d *memDisk, from, to string) {
	p.t.Helper()
	p.mkdir(d, to)
	for q, c := range d.files(false) {
		if n, ok := strings.CutPrefix(q, from+"/"); ok && n != "" {
			p.save(d, to+"/"+n, c)
		}
	}
}

// A folder takes the place of a file that was moved.
func TestFolderInPlaceOfMovedFile(t *testing.T) {
	start := func(t *testing.T, keep time.Duration) *memPair {
		p := newMemPair(t, 1)
		p.s.opt.KeepOld = keep
		p.save(p.a, "x", "the x")
		p.save(p.a, "y", "the y")
		p.save(p.a, "z", "of another size")
		p.later()
		p.later()
		return p
	}
	fill := func(p *memPair) {
		p.mkdir(p.a, "x")
		p.save(p.a, "x/new", "precious")
	}
	same := func(p *memPair) {
		p.t.Helper()
		if _, err := p.later(); err != nil {
			p.t.Error(err)
		}
		if a, b := p.a.files(false), p.b.files(false); !maps.Equal(a, b) {
			p.t.Errorf("A:\n%sB:\n%s", show(a), show(b))
		}
	}
	for _, keep := range []time.Duration{0, -1} {
		t.Run(fmt.Sprint("name not possible", keep), func(t *testing.T) {
			p := start(t, keep)
			wrap := p.s.wrap
			p.s.wrap = func(side Side, tr tree) tree { return refuseTree{wrap(side, tr)} }
			p.rename(p.a, "x", "a:b")
			fill(p)
			p.later()
			p.want("x/new", "precious")
		})
		t.Run(fmt.Sprint("then ignored", keep), func(t *testing.T) {
			p := start(t, keep)
			p.rename(p.a, "x", "w")
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "create" {
					return fs.ErrPermission
				}
				return nil
			}
			p.later()
			p.hook = nil
			ig := glob.NewIgnore(nil)
			ig.AddLines("", "w")
			p.s.opt.Ignore = ig
			fill(p)
			p.later()
			p.want("x/new", "precious")
		})
		t.Run(fmt.Sprint("copy fails", keep), func(t *testing.T) {
			p := start(t, keep)
			p.rename(p.a, "x", "w")
			fill(p)
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "create" {
					return fs.ErrPermission
				}
				return nil
			}
			p.later()
			if got := p.b.files(false)["x"]; got != "the x" {
				t.Errorf("x on B: %q", got)
			}
			p.hook = nil
			same(p)
		})
		t.Run(fmt.Sprint("unreadable", keep), func(t *testing.T) {
			p := start(t, keep)
			p.rename(p.a, "x", "w")
			fill(p)
			p.hook = func(side Side, op string, paths ...string) error {
				if side == A && op == "open" && paths[0] == "w" {
					return fs.ErrPermission
				}
				return nil
			}
			r, _ := p.later()
			if got := p.b.files(false)["x"]; got != "the x" || !has(r.Failed, B, "x", ErrKept) || !has(r.Failed, A, "w", fs.ErrPermission) {
				t.Errorf("x on B: %q; %v", got, r.Failed)
			}
			p.hook = nil
			same(p)
		})
		t.Run(fmt.Sprint("a folder moved, another file in its place", keep), func(t *testing.T) {
			p := folderPair(t)
			p.s.opt.KeepOld = keep
			p.rename(p.a, "d", "e")
			p.save(p.a, "d", "now a file")
			left := 3
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "create" {
					if left--; left < 0 {
						return fs.ErrPermission
					}
				}
				return nil
			}
			p.later()
			if n := contents(p.b); len(n) != 10 {
				t.Errorf("B:\n%s", show(p.b.files(false)))
			}
			p.hook = nil
			same(p)
		})
		t.Run(fmt.Sprint("a file from the folder in its place", keep), func(t *testing.T) {
			p := folderPair(t)
			p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
			p.rename(p.a, "d/1", "t")
			p.a.removeAll("d")
			p.rename(p.a, "t", "d")
			same(p)
			p.want("d", "content 1")
			p.rename(p.a, "d", "t")
			p.mkdir(p.a, "d")
			p.rename(p.a, "t", "d/1")
			same(p)
			p.want("d/1", "content 1")
		})
	}
	t.Run("edits while a folder is hidden", func(t *testing.T) {
		p := start(t, -1)
		p.mkdir(p.a, "d")
		p.later()
		p.save(p.a, "x", "x, edited")
		p.a.removeAll("z")
		p.hook = func(side Side, op string, paths ...string) error {
			if side == A && op == "list" && paths[0] == "d" {
				return fs.ErrPermission
			}
			return nil
		}
		r, _ := p.later()
		p.want("x", "x, edited")
		if p.b.files(false)["z"] == "" || !has(r.Failed, B, "z", ErrKept) {
			t.Errorf("z was deleted; %v", r.Failed)
		}
		p.hook = nil
		same(p)
	})
	t.Run("a new file in place of one that is unreadable now", func(t *testing.T) {
		p := start(t, -1)
		p.rename(p.a, "x", "w")
		p.save(p.a, "x", "another x")
		p.hook = func(side Side, op string, paths ...string) error {
			if side == A && op == "open" && paths[0] == "w" {
				return fs.ErrPermission
			}
			return nil
		}
		r, _ := p.later()
		if p.b.files(false)["x"] != "the x" || !has(r.Failed, B, "x", ErrKept) {
			t.Errorf("%v; B:\n%s", r.Failed, show(p.b.files(false)))
		}
		p.hook = nil
		same(p)
	})
	t.Run("a folder closed when it was renamed", func(t *testing.T) {
		p := start(t, -1)
		p.mkdir(p.a, "d")
		p.save(p.a, "d/f", "in d")
		p.mkdir(p.a, "lost+found")
		p.mkdir(p.a, ".Trash-1001")
		p.mkdir(p.a, ".Trashes")
		p.mkdir(p.a, ".Trashes/501")
		p.hook = func(side Side, op string, paths ...string) error {
			if side == A && op == "list" && (paths[0] == "lost+found" || paths[0] == ".Trash-1001" || paths[0] == ".Trashes/501" || paths[0] == "e") {
				return fs.ErrPermission
			}
			return nil
		}
		p.later()
		p.a.removeAll("z")
		p.later()
		if on := p.b.files(false); on["z"] != "" || on["d/f"] != "in d" {
			t.Errorf("B:\n%s", show(on))
		}
		p.rename(p.a, "d", "e")
		r, _ := p.later()
		if p.b.files(false)["d/f"] != "in d" || !has(r.Failed, B, "d/f", ErrKept) {
			t.Errorf("%v; B:\n%s", r.Failed, show(p.b.files(false)))
		}
	})
	t.Run("new place without a size", func(t *testing.T) {
		p := start(t, -1)
		p.rename(p.a, "x", "w")
		bad := true
		wrap := p.s.wrap
		p.s.wrap = func(side Side, tr tree) tree {
			if side == A && bad {
				return unknownTree{wrap(side, tr), "w"}
			}
			return wrap(side, tr)
		}
		p.later()
		if got := p.b.files(false)["x"]; got != "the x" {
			t.Errorf("x on B: %q", got)
		}
		bad = false
		same(p)
	})
}

// unknownTree lists a file that it can say nothing about.
type unknownTree struct {
	tree
	name string
}

func (u unknownTree) list(dir string) ([]node, error) {
	list, err := u.tree.list(dir)
	for i, n := range list {
		if n.name == u.name {
			list[i] = node{name: n.name, err: fs.ErrPermission}
		}
	}
	return list, err
}

// A move was cut off, so B has the files twice. Its user deletes one of the
// two, and the next sync is stopped at one of its steps too. Both sides end up
// with one. With -filesync.rounds it is every step.
func TestOneOfTwoDeleted(t *testing.T) {
	move := func(p *memPair, from, to string) {
		p.rename(p.a, from, to)
		p.stopAfter(6)
	}
	stride := 5
	if *rounds > 0 {
		stride = 1
	}
	for at, tc := range []struct {
		name string
		do   func(p *memPair)
	}{
		{"new deleted", func(p *memPair) {
			move(p, "d", "e")
			p.b.removeAll("e")
		}},
		{"old deleted", func(p *memPair) {
			move(p, "d", "e")
			p.b.removeAll("d")
		}},
		{"new moved on", func(p *memPair) {
			move(p, "d", "e")
			p.rename(p.b, "e", "f")
		}},
		{"new moved on, that sync cut off early, deleted", func(p *memPair) {
			move(p, "d", "e")
			p.rename(p.b, "e", "f")
			if !p.cutAt(66, "killed") { // the state is written, no copy is done
				p.t.Fatal("not cut off")
			}
			p.b.removeAll("f")
		}},
		{"two moves, new deleted", func(p *memPair) {
			move(p, "d", "e")
			move(p, "e", "f")
			p.b.removeAll("f")
		}},
		{"new deleted, a folder changes case", func(p *memPair) {
			p.mkdir(p.a, "Top")
			p.rename(p.a, "d", "Top/d")
			p.later()
			p.later()
			move(p, "Top/d", "Top/e")
			p.b.removeAll("Top/e")
			p.rename(p.a, "Top", "top")
		}},
	} {
		for _, how := range []string{"canceled", "killed", "power cut"} {
			for _, keep := range []time.Duration{0, -1} {
				for n := at % stride; ; n += stride {
					p := folderPair(t)
					p.a.fold, p.b.fold = true, true
					p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
					tc.do(p)
					// What a killed run respelled looks new to the next one.
					mayDouble := strings.Contains(tc.name, "case")
					p.save(p.a, "more", "one more file")
					cut := p.cutAt(n, how)
					for range 4 {
						if _, err := p.later(); err != nil {
							t.Fatal(err)
						}
					}
					for i, d := range []*memDisk{p.a, p.b} {
						for f := range 6 {
							if got := contents(d)[fmt.Sprint("content ", f)]; got == 0 || got > 1 && !mayDouble {
								t.Fatalf("%s, %s at %d, KeepOld %v: %d on %v\n%s", tc.name, how, n, keep, got, Side(i), show(d.files(false)))
							}
						}
					}
					if m := p.moves(); len(m) != 0 {
						t.Fatalf("still remembered: %v", m)
					}
					if !cut {
						break
					}
				}
			}
		}
	}
}

// contents returns how often a side has each content.
func contents(d *memDisk) map[string]int {
	m := map[string]int{}
	for p, c := range d.files(false) {
		if !strings.HasSuffix(p, "/") {
			m[c]++
		}
	}
	return m
}

// A file whose new place cannot be read or written stays at its old place,
// without old versions too.
func TestMovedFileStaysUntilCopied(t *testing.T) {
	for _, tc := range []struct {
		name        string
		moves       []string
		side        Side
		op, path    string
		wantOnB     string
		wantDeletes int
	}{
		{"new place unreadable", []string{"x>new"}, A, "open", "new", "x", 0},
		{"over another, unreadable", []string{"x>y"}, A, "open", "y", "x y", 0},
		{"over another that B cannot read", []string{"x>y"}, B, "open", "y", "x y", 0},
		{"new place unwritable", []string{"x>new"}, B, "create", ".", "x", 0},
		{"folder unreadable on B", []string{"x>d/x"}, B, "list", "d", "x", 0},
		{"row", []string{"y>z", "x>y"}, A, "open", "z", "x y", 0},
		{"row, new", []string{"y>new", "x>y"}, A, "open", "new", "x y", 0},
	} {
		for _, keep := range []time.Duration{0, -1} {
			if keep == 0 && len(tc.moves) > 1 {
				continue // y is an old version then
			}
			t.Run(fmt.Sprint(tc.name, keep), func(t *testing.T) {
				p := newMemPair(t, 1)
				p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
				p.mkdir(p.a, "d")
				for _, n := range []string{"x", "y", "z", "gone"} {
					p.save(p.a, n, "the "+n)
				}
				p.save(p.a, "longer", "of another size")
				p.later()
				p.later()
				p.now = p.now.Add(time.Hour)
				for _, m := range tc.moves {
					from, to, _ := strings.Cut(m, ">")
					p.a.removeAll(to)
					p.rename(p.a, from, to)
				}
				p.a.removeAll("longer")
				p.save(p.b, "y", "the y") // so that it is read
				p.hook = func(side Side, op string, paths ...string) error {
					if side == tc.side && op == tc.op && (paths[0] == tc.path || op == "create" && !strings.Contains(paths[0], "/")) {
						return fs.ErrPermission
					}
					return nil
				}
				if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
					t.Errorf("Sync: %v", err)
				}
				on := p.b.files(false)
				for _, n := range strings.Fields(tc.wantOnB) {
					if on[n] != "the "+n {
						t.Errorf("%s = %q on B\n%s", n, on[n], show(on))
					}
				}
				if on["longer"] != "" {
					t.Error("a file of another size was not deleted")
				}
				p.hook = nil
				if _, err := p.later(); err != nil {
					t.Error(err)
				}
				if a, b := p.a.files(false), p.b.files(false); !maps.Equal(a, b) {
					t.Errorf("A:\n%sB:\n%s", show(a), show(b))
				}
			})
		}
	}
}

// Log files take each other's names, and files change places.
func TestRowOfMoves(t *testing.T) {
	for _, keep := range []time.Duration{0, -1} {
		p := newMemPair(t, 1)
		p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, 1
		for i := range 9 {
			p.save(p.a, fmt.Sprint("log.", i), fmt.Sprint("day ", i))
		}
		p.later()
		p.later()
		p.a.removeAll("log.8")
		for i := 7; i >= 0; i-- {
			p.rename(p.a, fmt.Sprint("log.", i), fmt.Sprint("log.", i+1))
		}
		if _, err := p.later(); err != nil {
			t.Fatal(err)
		}
		p.want("log.8", "day 7")
		p.want("log.1", "day 0")
		p.rename(p.a, "log.1", "t")
		p.rename(p.a, "log.2", "log.1")
		p.rename(p.a, "t", "log.2")
		if _, err := p.later(); err != nil {
			t.Fatal(err)
		}
		p.want("log.1", "day 1")
		p.want("log.2", "day 0")
	}
}

// TestMovesKeepContent moves files around on A while operations fail, without
// old versions. What A still has never goes from B.
func TestMovesKeepContent(t *testing.T) {
	var checked, rings atomic.Int32
	eachWorldAtOnce(t, 300, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer().opt.KeepOld = -1
		w.names = []string{"a", "b", "c", "d", "e"}
		w.mem[A].mkdir("x")
		w.mem[A].mkdir("y")
		names := []string{}
		for _, d := range []string{"", "x", "y"} {
			for _, n := range w.names {
				names = append(names, join(d, n))
			}
		}
		for _, n := range names[:9] {
			w.save(A, n)
		}
		w.settle()
		for range 6 {
			before := w.mem[B].files(false)
			for range 1 + w.r.Intn(6) {
				w.pass()
				p, q := w.pick(A, false), names[w.r.Intn(len(names))]
				switch {
				case p == "" || p == q:
				case w.r.Intn(8) == 0:
					w.lose(A, p)
					w.mem[A].removeAll(p)
					w.logf("user: delete %s", p)
				case w.r.Intn(6) == 0:
					// A folder takes the place of p, perhaps with p in it.
					w.mem[A].rename(p, "t")
					w.mem[A].mkdir(p)
					if w.r.Intn(2) == 0 {
						q = p + "/n"
					} else {
						w.lose(A, q)
						w.mem[A].removeAll(q)
					}
					w.logf("user: folder at %s, which goes to %s: %v", p, q, w.mem[A].rename("t", q))
				default:
					w.mem[A].rename(p, "t")
					w.lose(A, q)
					w.mem[A].removeAll(q)
					w.logf("user: rename %s to %s: %v", p, q, w.mem[A].rename("t", q))
				}
			}
			after := w.mem[A].files(false)
			at := map[string]string{} // content to its place on A
			for p, c := range after {
				at[c] = p
			}
			// A file cannot wait for one whose new place it is in.
			ring := false
			for p := range before {
				seen := map[string]bool{}
				var walk func(q string) bool
				walk = func(q string) bool {
					to, ok := at[before[q]]
					if !ok || to == q || seen[q] || strings.HasSuffix(q, "/") {
						return false
					}
					seen[q] = true
					for o := range before {
						if o == to || strings.HasPrefix(o, to+"/") || strings.HasPrefix(to, o+"/") {
							if o == p || walk(o) {
								return true
							}
						}
					}
					return false
				}
				ring = ring || walk(p)
			}
			for range 1 + w.r.Intn(3) {
				rate := 4 + w.r.Intn(40)
				w.hook = func(side Side, op string, paths ...string) error {
					if w.r.Intn(rate) == 0 {
						w.logf("fault: %s %v %v", op, side, paths)
						return errors.New("I/O error")
					}
					return nil
				}
				w.pass()
				w.sync()
				w.hook = nil
				if ring {
					rings.Add(1)
					continue
				}
				checked.Add(1)
				on := map[string]bool{}
				for _, c := range w.mem[B].files(true) {
					on[c] = true
				}
				for p, c := range before {
					if at[c] != "" && !strings.HasSuffix(p, "/") && !on[c] {
						w.fatalf("%s is gone from B, and A has it as %s", c, at[c])
					}
				}
			}
			w.settle()
			w.check()
		}
	})
	if *seedFlag == 0 && (checked.Load() == 0 || rings.Load() == 0) {
		t.Errorf("%d checked, %d rings", checked.Load(), rings.Load())
	}
}

// TestMovesNeverStop only moves files and folders, on A, and interrupts the
// syncs in every way. None of them counts a deletion, however often things
// are moved on in between. With disks that also fail to read and write now and
// then, a few may count: when a copy that a move left behind could neither go
// nor get its record.
func TestMovesNeverStop(t *testing.T) {
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer()
		for _, d := range []string{"x", "y"} {
			w.mem[A].mkdir(d)
			for i := range 5 {
				w.save(A, fmt.Sprint(d, "/", i))
			}
		}
		w.settle()
		ways, limit := 2, 0
		if w.r.Intn(2) == 0 {
			ways, limit = 3, 2
		}
		// A file that takes the place of another moved one of the same
		// content is not told apart from it.
		used := map[string]bool{}
		for i := range 8 {
			for range w.r.Intn(4) {
				w.pass()
				p := w.pick(A, w.r.Intn(3) > 0)
				q := join(w.pick(A, true), fmt.Sprint("new", i, w.r.Intn(1000)))
				if w.r.Intn(3) == 0 && dirOf(p) != "" {
					q = path.Base(p) // to the top
				}
				if _, err := w.mem[A].walk(q); p == "" || err == nil || used[q] {
					continue
				}
				used[q] = true
				w.logf("user: rename %s to %s: %v", p, q, w.mem[A].rename(p, q))
			}
			w.pass()
			c, cancel := context.WithCancel(ctx)
			unseen := false // a folder could not be listed: what was moved there seems to be deleted
			n, how, rate := w.r.Intn(120), w.r.Intn(ways), 5+w.r.Intn(30)
			w.hook = func(side Side, op string, paths ...string) error {
				n--
				switch {
				case how == 0 && n == 0:
					w.logf("canceled")
					cancel()
				case how == 1 && n < 0:
					return errCrash
				case how == 2 && w.r.Intn(rate) == 0:
					w.logf("fault: %s %v %v", op, side, paths)
					unseen = unseen || op == "list"
					return errors.New("I/O error")
				}
				return nil
			}
			p, err := w.s.Plan(c)
			if err == nil {
				if n := p.Deletes[A] + p.Deletes[B]; n > limit && !unseen {
					w.fatalf("Deletes = %v: %v", p.Deletes, p.Actions)
				}
				var r *Result
				r, err = w.s.Apply(c, p)
				w.logf("sync: %v, failed %v", r.Done, r.Failed)
			}
			w.logf("sync: %v", err)
			w.hook = nil
			cancel()
		}
		w.settle()
		w.check()
	})
}

// A refused sync changes nothing about that: the next one is refused too, and
// if the files come back, nothing is there twice.
func TestOneOfTwoDeletedRefused(t *testing.T) {
	p := folderPair(t) // MaxDeletes 1
	p.rename(p.a, "d", "e")
	p.stopAfter(6)
	e := p.b.root.kids["e"]
	delete(p.b.root.kids, "e")
	for range 2 {
		if r, err := p.later(); !errors.Is(err, ErrTooManyDeletes) {
			t.Fatalf("%v, %v", r.Done, err)
		}
	}
	p.b.root.kids["e"] = e
	p.b.settle()
	p.later()
	p.later()
	for i, d := range []*memDisk{p.a, p.b} {
		for c, n := range contents(d) {
			if n != 1 {
				t.Errorf("%q is %d times on %v", c, n, Side(i))
			}
		}
	}
}

// Whatever stops the sync after one of two was deleted or moved on, there is
// one in the end.
func TestOneOfTwoWithErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		op, at string // fails on B
		do     func(p *memPair)
	}{
		{"moved on to a file that cannot be read", "open", "z/f", func(p *memPair) {
			p.rename(p.b, "q/f", "z/f")
		}},
		{"one of two folders does not change case", "move", "top/Dir", func(p *memPair) {
			p.b.removeAll("q/f")
			p.rename(p.a, "Top", "top")
			p.rename(p.a, "top/Dir", "top/dir")
		}},
		{"and it is deleted only then", "move", "top/Dir", func(p *memPair) {
			p.rename(p.a, "Top", "top")
			p.rename(p.a, "top/Dir", "top/dir")
			p.later()
			p.b.removeAll("q/f")
		}},
	} {
		for _, keep := range []time.Duration{0, -1} {
			p := newMemPair(t, 1)
			p.a.fold, p.b.fold = true, true
			p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
			for _, d := range []string{"Top", "Top/Dir", "q", "z"} {
				p.mkdir(p.a, d)
				p.save(p.a, d+"/other", "other in "+d)
			}
			p.save(p.a, "Top/Dir/f", "content")
			p.later()
			p.later()
			p.rename(p.a, "Top/Dir/f", "q/f")
			p.stopAfter(1)
			failed := false
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == tc.op && paths[0] == tc.at {
					failed = true
					return fs.ErrPermission
				}
				return nil
			}
			tc.do(p)
			p.later()
			p.hook = nil
			if !failed {
				t.Errorf("%s: nothing failed", tc.name)
			}
			for range 3 {
				p.later()
			}
			for i, d := range []*memDisk{p.a, p.b} {
				if n := contents(d)["content"]; n != 1 {
					t.Errorf("%s, KeepOld %v: %d on %v:\n%s", tc.name, keep, n, Side(i), show(d.files(false)))
				}
			}
		}
	}
}

// One of the two is deleted where the next sync cannot tell, or not from the
// two sides alone, that there was a move.
func TestOneOfTwoRareCases(t *testing.T) {
	// unlisted makes a sync that cannot list the folder r.
	unlisted := func(p *memPair, on Side) {
		p.b.removeAll("q/f")
		p.hook = func(side Side, op string, paths ...string) error {
			if side == on && op == "list" && paths[0] == "r" {
				return fs.ErrPermission
			}
			return nil
		}
		if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
			p.t.Error(err)
		}
		p.hook = nil
	}
	// movedOn has B move the file on, and stops the sync of that before B's
	// oldest copy goes. A has q/f then if keepsOnA is set.
	movedOn := func(p *memPair, keepsOnA bool) {
		p.rename(p.b, "q/f", "z/f")
		c, cancel := context.WithCancel(ctx)
		defer cancel()
		p.hook = func(side Side, op string, paths ...string) error {
			if op == "lstat" && (side == A && paths[0] == "q/f" && keepsOnA || side == B && paths[0] == "r/f") && p.a.files(false)["z/f"] != "" {
				cancel()
			}
			return nil
		}
		if _, err := p.s.Sync(c); !errors.Is(err, context.Canceled) {
			p.t.Fatalf("not stopped: %v", err)
		}
		p.hook = nil
		p.now = p.now.Add(time.Hour)
	}
	for _, tc := range []struct {
		name string
		do   func(p *memPair) // after r/f went to q/f on A, and B has both
	}{
		{"the old folder cannot be listed on A", func(p *memPair) { unlisted(p, A) }},
		{"the old folder cannot be listed on B", func(p *memPair) { unlisted(p, B) }},
		{"a new file at the old place", func(p *memPair) {
			p.save(p.a, "r/f", "a new file")
			p.b.removeAll("q/f")
		}},
		{"new files at both places", func(p *memPair) {
			p.save(p.a, "r/f", "a new file")
			p.save(p.b, "q/f", "another new file")
			p.b.rename("r/f", "r/g")
		}},
		{"moved on, and deleted on B", func(p *memPair) {
			movedOn(p, false)
			p.b.removeAll("z/f")
		}},
		{"moved on, and deleted on A", func(p *memPair) {
			movedOn(p, true)
			p.a.removeAll("z/f")
		}},
		{"moved on, and two of three deleted", func(p *memPair) {
			p.rename(p.a, "q/f", "z/f")
			p.stopAfter(1)
			p.b.removeAll("z/f")
			// This sync ends after its first commit.
			n := 0
			p.s.beforeCommit = func() error {
				if n++; n > 1 {
					return errCrash
				}
				return nil
			}
			p.hook = func(side Side, op string, paths ...string) error {
				if n > 0 {
					return errCrash
				}
				return nil
			}
			p.s.Sync(ctx)
			p.hook, p.s.beforeCommit = nil, nil
			for _, q := range []string{"q/f", "r/f"} {
				if len(p.b.files(false)["r/f"]+p.b.files(false)["q/f"]) > len("precious") {
					p.b.removeAll(q)
				}
			}
			p.now = p.now.Add(time.Hour)
		}},
	} {
		for _, keep := range []time.Duration{0, -1} {
			t.Run(fmt.Sprint(tc.name, keep), func(t *testing.T) {
				p := newMemPair(t, 1)
				p.s.opt.KeepOld, p.s.opt.MaxDeletes = keep, -1
				for _, d := range []string{"q", "r", "z"} {
					p.mkdir(p.a, d)
					p.save(p.a, d+"/other", "other in "+d)
				}
				p.save(p.a, "r/f", "precious")
				p.later()
				p.later()
				p.rename(p.a, "r/f", "q/f")
				p.stopAfter(1)
				tc.do(p)
				for range 4 {
					if _, err := p.later(); err != nil {
						t.Error(err)
					}
				}
				a, b := p.a.files(false), p.b.files(false)
				if n := contents(p.a)["precious"]; n != 1 || !maps.Equal(a, b) {
					t.Errorf("%d on A:\n%sB:\n%s", n, show(a), show(b))
				}
				if m := p.moves(); len(m) != 0 {
					t.Errorf("still remembered: %v", m)
				}
			})
		}
	}
}

// TestDuplicatesKeepContent moves files and folders on A and interrupts the
// syncs. Wherever B then has files twice, its user may delete or move one of
// the two. No content is lost.
func TestDuplicatesKeepContent(t *testing.T) {
	deleted := 0
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer().opt.MaxDeletes = -1
		if w.r.Intn(2) == 0 {
			w.s.opt.KeepOld = -1
		}
		for _, d := range []string{"x", "y"} {
			w.mem[A].mkdir(d)
			for i := range 5 {
				w.save(A, fmt.Sprint(d, "/", i))
			}
		}
		w.settle()
		all := contents(w.mem[A])
		names := 0
		move := func(side Side) {
			w.pass()
			p, d := w.pick(side, w.r.Intn(3) > 0), w.pick(side, true)
			if p == "" || (d + "/")[:min(len(p)+1, len(d)+1)] == p+"/" {
				return
			}
			names++
			q := join(d, fmt.Sprint("new", names))
			w.logf("user %v: rename %s to %s: %v", side, p, q, w.mem[side].rename(p, q))
		}
		for range 8 {
			for range w.r.Intn(3) {
				move(A)
			}
			if w.r.Intn(4) == 0 {
				move(B)
			}
			if p := w.pick(B, w.r.Intn(2) == 0); p != "" && w.r.Intn(2) == 0 {
				rest, twice := w.mem[B].files(false), true
				for q := range rest {
					if q == p || strings.HasPrefix(q, p+"/") {
						delete(rest, q)
					}
				}
				left := map[string]bool{}
				for _, c := range rest {
					left[c] = true
				}
				for q, c := range w.mem[B].files(false) {
					if rest[q] != c && !strings.HasSuffix(q, "/") {
						twice = twice && left[c]
					}
				}
				if twice {
					w.pass()
					deleted++
					w.logf("user B: delete %s", p)
					w.mem[B].removeAll(p)
				}
			}
			w.pass()
			c, cancel := context.WithCancel(ctx)
			n, how := w.r.Intn(120), w.r.Intn(3)
			w.hook = func(side Side, op string, paths ...string) error {
				if n--; n == 0 && how == 0 {
					w.logf("canceled")
					cancel()
				} else if n < 0 && how == 1 {
					return errCrash
				}
				return nil
			}
			r, err := w.s.Sync(c)
			if r != nil {
				w.logf("sync: %v, failed %v", r.Done, r.Failed)
			}
			w.logf("sync: %v", err)
			w.hook = nil
			cancel()
		}
		w.settle()
		for i, d := range w.mem {
			got := contents(d)
			for c := range all {
				if got[c] == 0 {
					w.fatalf("%s is gone from %v", c, Side(i))
				}
			}
		}
	})
	if *seedFlag == 0 && deleted == 0 {
		t.Error("nothing was deleted")
	}
}
