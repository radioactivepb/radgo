package filesync

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"
)

// same runs a sync and checks that the files of d are still there. Only one that
// was edited again after a sync was killed may have become a conflict copy.
func same(w *world, d *memDisk, sync func()) {
	// All of them are on disk by now, those that a sync brought too.
	d.settle()
	before := d.files(false)
	sync()
	after := d.files(false)
	for p, c := range before {
		kept := after[p] == c
		for q, o := range after {
			kept = kept || o == c && strings.HasPrefix(q, strings.TrimSuffix(p, ".txt")+" (conflict ")
		}
		if !kept && !strings.HasSuffix(p, "/") {
			w.fatalf("%s was %q, and is %q", p, c, after[p])
		}
	}
}

// TestOnlyUserKeeps has one user, who also brings back files that were deleted
// or edited, as from the trash or a backup. However the syncs are cut off, they
// change none of the files of that user.
func TestOnlyUserKeeps(t *testing.T) {
	brought := 0
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer().opt.MaxDeletes = -1
		w.s.opt.MaxReplaces = -1
		if w.r.Intn(2) == 0 {
			w.s.opt.KeepOld = -1
		}
		w.mem[A].plain, w.mem[B].plain = false, false // see TestLastCopyStays
		me := Side(w.r.Intn(2))
		d := w.mem[me]
		for _, dir := range []string{"x", "y"} {
			d.mkdir(dir)
			for i := range 3 {
				w.save(me, fmt.Sprint(dir, "/", i))
			}
		}
		w.settle()
		type old struct {
			path string
			n    *memNode
		}
		var trash []old
		throw := func(p string) {
			if n, err := d.walk(p); err == nil && p != "" {
				trash = append(trash, old{p, n.clone()})
			}
		}
		for range 10 {
			for range w.r.Intn(4) {
				w.pass()
				p := w.pick(me, w.r.Intn(4) == 0)
				switch k := w.r.Intn(8); {
				case k < 2 && p != "":
					throw(p)
					w.logf("user: delete %s", p)
					d.removeAll(p)
				case k < 4:
					if p = w.pick(me, false); p != "" {
						throw(p)
						w.save(me, p)
					}
				case k == 4 && p != "":
					q := w.newPath(me)
					w.logf("user: rename %s to %s: %v", p, q, d.rename(p, q))
				case len(trash) > 0:
					// One of the last, with the time that it had.
					o := trash[len(trash)-1-w.r.Intn(min(len(trash), 3))]
					dir, name, was, err := d.at(o.path)
					if err != nil || was != nil && was.kind == kindDir {
						continue
					}
					n := o.n.clone()
					n.ctime = d.time()
					brought++
					w.logf("user: bring back %s", o.path)
					dir.kids[name] = n
					d.settle()
				}
			}
			w.pass()
			same(w, d, func() { w.cutSync(150) })
		}
		same(w, d, w.settle)
		w.saved = map[string]bool{} // that was same's job
		w.check()
	})
	if *seedFlag == 0 && brought == 0 {
		t.Error("nothing was brought back")
	}
}

// killAt runs a sync that is killed at the n-th operation on B. It reports
// whether there was one.
func (p *memPair) killAt(n int) (killed bool) {
	step := func() error {
		if killed {
			return errCrash
		}
		return nil
	}
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B {
			n--
		}
		killed = killed || n < 0
		return step()
	}
	p.s.beforeCommit = step
	p.s.Sync(ctx)
	p.hook, p.s.beforeCommit = nil, nil
	p.now = p.now.Add(time.Hour)
	return killed
}

// The user of A deletes or replaces x, the sync of that is killed, and x is
// brought back. That is not lost again, whatever the killed sync has done.
func TestBroughtBackAfterKill(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(p *memPair)
	}{
		{"deleted", func(p *memPair) { p.a.removeAll("d/x") }},
		{"deleted with its folder", func(p *memPair) { p.a.removeAll("d") }},
		{"replaced", func(p *memPair) { p.save(p.a, "d/x", "another") }},
		{"moved", func(p *memPair) { p.rename(p.a, "d/x", "y") }},
		{"moved into itself", func(p *memPair) {
			p.rename(p.a, "d/x", "t")
			p.mkdir(p.a, "d/x")
			p.rename(p.a, "t", "d/x/x")
		}},
	} {
		for _, keep := range []time.Duration{0, -1} {
			for _, then := range []string{"", "B cannot list d", "B changes the case of d"} {
				for n := 0; ; n++ {
					p := newMemPair(t, 1)
					p.a.fold, p.b.fold = true, true
					p.s.opt.KeepOld = keep
					p.mkdir(p.a, "d")
					p.save(p.a, "d/x", "the x")
					p.save(p.a, "other", "other")
					p.later()
					p.later()
					p.now = p.now.Add(time.Hour)
					d := p.a.root.kids["d"].clone()
					tc.do(p)
					killed := p.killAt(n)
					p.a.removeAll("d")
					p.a.root.kids["d"] = d
					p.a.settle()
					switch then {
					case "B cannot list d":
						p.hook = func(side Side, op string, paths ...string) error {
							if side == B && op == "list" && paths[0] == "d" {
								return fs.ErrPermission
							}
							return nil
						}
						p.later()
						p.hook = nil
					case "B changes the case of d":
						p.b.rename("d", "D")
					}
					for range 4 {
						p.later()
					}
					for i, d := range []*memDisk{p.a, p.b} {
						if killed && contents(d)["the x"] == 0 {
							t.Fatalf("%s, KeepOld %v, killed at %d, %s: gone from %v\n%s", tc.name, keep, n, then, Side(i), show(d.files(false)))
						}
					}
					if !killed {
						if n < 10 {
							t.Fatalf("only %d operations", n)
						}
						break
					}
				}
			}
		}
	}
}

// What a killed sync did is known by its marker. An empty folder or an older
// copy in its place still stops the next sync, and the right one goes on.
func TestOtherFolderAfterKill(t *testing.T) {
	for _, older := range []bool{false, true} {
		for n := 0; ; n++ {
			p := folderPair(t)
			copied := p.b.node(kindDir)
			if older {
				copied = p.b.root.clone()
			}
			p.save(p.a, "other1", "newer")
			p.later()
			p.a.removeAll("d/0")
			p.save(p.a, "other0", "edited on A")
			if !p.killAt(n) {
				break
			}
			right := p.b.root
			p.b.root = copied
			p.save(p.a, "d/0", "content 0") // brought back
			before := show(p.a.files(false))
			var stop *DeleteError
			_, err := p.later()
			if older && !errors.As(err, &stop) {
				// Its other1 would replace the newer one.
				if p.a.files(false)["other1"] != "newer" {
					t.Fatalf("killed at %d: %v, A:\n%s", n, err, show(p.a.files(false)))
				}
			} else if !older && (!errors.As(err, &stop) || show(p.a.files(false)) != before) {
				t.Fatalf("killed at %d: %v, A:\n%s", n, err, show(p.a.files(false)))
			}
			if stop == nil {
				continue
			}
			p.b.root = right
			p.b.settle()
			for range 3 {
				if _, err := p.later(); err != nil {
					t.Fatalf("killed at %d: %v", n, err)
				}
			}
			for i, d := range []*memDisk{p.a, p.b} {
				if f := d.files(false); f["other1"] != "newer" || f["d/0"] != "content 0" || f["other0"] != "edited on A" || len(f) != 11 {
					t.Fatalf("killed at %d: %v\n%s", n, Side(i), show(f))
				}
			}
		}
	}
}

// notedPair has a sync that is killed after it has replaced a on B, and noted
// that, and before it has noted the same of b.
func notedPair(t *testing.T) *memPair {
	p := newMemPair(t, 1)
	p.save(p.a, "a", "old")
	p.save(p.a, "b", "old b")
	p.later()
	p.later()
	p.now = p.now.Add(time.Hour)
	p.save(p.a, "a", "newer")
	p.save(p.a, "b", "newer b")
	p.s.maxBatch = 1
	// The state is written while the sync goes on, every 2 seconds.
	slept, killed := false, false
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "create" && !slept && strings.Contains(paths[0], "-t") {
			slept = true
			time.Sleep(commitEvery)
		}
		if killed = killed || side == B && op == "swap" && paths[1] == "b"; killed {
			return errCrash
		}
		return nil
	}
	p.s.beforeCommit = func() error {
		if killed {
			return errCrash
		}
		return nil
	}
	p.s.Sync(ctx)
	p.hook, p.s.beforeCommit = nil, nil
	if f, _, _, _ := p.s.st.load(); f["a"].side[B].size != int64(len("newer")) {
		t.Fatal("not noted")
	}
	return p
}

// A step that was noted before the sync was killed is over. If the old version
// comes back then, it is an edit like any other.
func TestBroughtBackAfterNoted(t *testing.T) {
	p := notedPair(t)
	p.save(p.a, "a", "old")
	for range 3 {
		p.later()
	}
	if f := p.b.files(false); f["a"] != "old" || f["b"] != "newer b" || len(f) != 2 {
		t.Errorf("B:\n%s", show(f))
	}
}

// What the user of B deletes stays deleted, although a journal still has an
// entry about a file at that place.
func TestDeletedAfterKill(t *testing.T) {
	gone := func(t *testing.T, p *memPair, path string) {
		t.Helper()
		for range 3 {
			p.later()
		}
		for i, d := range []*memDisk{p.a, p.b} {
			if _, ok := d.files(false)[path]; ok {
				t.Errorf("%s came back on %v", path, Side(i))
			}
		}
	}
	t.Run("the new version, after the step was noted", func(t *testing.T) {
		p := notedPair(t)
		p.b.removeAll("a")
		gone(t, p, "a")
	})
	t.Run("while B cannot be read", func(t *testing.T) {
		for n := 0; ; n++ {
			p := newMemPair(t, 1)
			p.mkdir(p.a, "d")
			p.save(p.a, "d/x", "the x")
			p.save(p.a, "d/y", "y")
			p.later()
			p.later()
			p.now = p.now.Add(time.Hour)
			p.a.removeAll("d/x")
			if !p.killAt(n) {
				break
			}
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "list" && paths[0] == "d" {
					return fs.ErrPermission
				}
				return nil
			}
			p.later()
			p.hook = nil
			gone(t, p, "d/x")
		}
	})
	// Without a kill: the entry stays while the folder of the file is gone, as
	// somebody may have renamed that.
	t.Run("a file had the name of the folder", func(t *testing.T) {
		p := folderPair(t)
		p.s.opt.MaxDeletes = -1
		d := p.a.root.kids["d"].clone()
		p.a.removeAll("d")
		p.save(p.a, "d", "a file")
		p.later()
		p.later()
		p.a.removeAll("d")
		p.a.root.kids["d"] = d
		p.a.settle()
		p.later()
		p.want("d/1", "content 1")
		p.b.removeAll("d/1")
		gone(t, p, "d/1")
	})
}

// B gets an older copy, after which its folder d is there again. From then on
// that is the right one, and what was in the journal about the other is over.
func TestOlderCopyAfterDelete(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(p *memPair)
		want int // files and folders
	}{
		{"deleted again", func(p *memPair) { p.b.removeAll("d") }, 4},
		{"edited", func(p *memPair) { p.save(p.b, "d/1", "edited") }, 11},
		{"renamed", func(p *memPair) { p.rename(p.b, "d", "e") }, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := folderPair(t)
			p.s.opt.MaxDeletes = -1
			older := p.b.root.clone()
			p.a.removeAll("d")
			if _, err := p.later(); err != nil {
				t.Fatal(err)
			}
			p.b.root = older
			p.b.settle()
			if _, err := p.later(); err != nil { // d is new on A
				t.Fatal(err)
			}
			tc.do(p)
			for range 3 {
				p.later()
			}
			for i, d := range []*memDisk{p.a, p.b} {
				if f := d.files(false); len(f) != tc.want {
					t.Errorf("%v:\n%s", Side(i), show(f))
				}
			}
		})
	}
}

// The drive of B is out after a killed sync, and the old version is back on A.
// That is not a reason to fill the empty folder in its place.
func TestEmptiedAfterKill(t *testing.T) {
	t.Run("marked", func(t *testing.T) { emptiedAfterKill(t, false) })
	t.Run("a state of 0.4, without markers", func(t *testing.T) { emptiedAfterKill(t, true) })
}

func emptiedAfterKill(t *testing.T, unmarked bool) {
	stops := 0
	for n := 0; ; n++ {
		p := newMemPair(t, 1)
		p.save(p.a, "x", "the x")
		p.later()
		p.later()
		old := p.a.root.clone()
		p.save(p.a, "x", "newer x")
		if !p.killAt(n) {
			break
		}
		noted := false
		if f, _, _, _ := p.s.st.load(); f["x"].side[A].size == int64(len("newer x")) {
			noted = true // so x was edited on A since
		}
		if unmarked {
			if err := p.s.st.write(&batch{marks: marks{{}, {}}}); err != nil {
				t.Fatal(err)
			}
		}
		p.a.root.kids["x"] = old.kids["x"]
		p.b.root = p.b.node(kindDir)
		_, err := p.later()
		var stop *DeleteError
		if errors.As(err, &stop) {
			stops++
		} else if !noted {
			t.Errorf("killed at %d: %v\n%s", n, err, show(p.b.files(false)))
		}
	}
	if stops == 0 {
		t.Error("no stop")
	}
}
