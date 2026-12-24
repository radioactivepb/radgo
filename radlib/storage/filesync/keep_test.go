package filesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// cutSync runs a sync that is canceled or killed at a random step, or not at
// all. After it was killed, the power may be cut too. It cannot read w.hidden.
func (w *world) cutSync(most int) (r *Result, err error) {
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	n, how := w.r.Intn(most), w.r.Intn(4)
	step := func() error {
		if n--; n < 0 && how == 0 {
			cancel()
		} else if n < 0 && how != 3 {
			return errCrash
		}
		return nil
	}
	w.hook = func(side Side, op string, paths ...string) error {
		if w.hidden[heldAt{side, paths[0]}] && (op == "list" || op == "open") {
			return fs.ErrPermission
		}
		return step()
	}
	w.syncer().beforeCommit = step
	r, err = w.s.Sync(c)
	w.logf("sync: %v, failed %v, %v", r.Done, r.Failed, err)
	w.hook, w.s.beforeCommit = nil, nil
	if n < 0 && how == 2 {
		w.logf("power cut")
		for _, d := range w.mem {
			d.powerCut(w.r)
		}
	}
	return r, err
}

// numbers returns which contents of world.save a side has.
func numbers(d *memDisk) map[string]bool {
	m := map[string]bool{}
	for p, c := range d.files(false) {
		if !strings.HasSuffix(p, "/") {
			m[c[:5]] = true
		}
	}
	return m
}

// TestLastCopyStays has users who move files, and who delete one only where
// they see another copy of it. Such copies come from syncs of moves that were
// cut off. So nothing may be gone in the end, whatever takes the old places and
// whatever cannot be read now and then.
//
// Two files may also really be there twice, when both users moved one. If then
// each deletes another one, both go. So they do not do that to a file before
// the folders are the same again.
func TestLastCopyStays(t *testing.T) {
	deleted, saved := 0, 0
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer().opt.MaxDeletes = -1
		w.s.opt.MaxReplaces = -1
		if w.r.Intn(2) == 0 {
			w.s.opt.KeepOld = -1
		}
		// Without file numbers, a file that takes the place of another of the
		// same size and time is missed. See the package docs.
		w.mem[A].plain, w.mem[B].plain = false, false
		for _, d := range []string{"x", "y"} {
			w.mem[A].mkdir(d)
			for i := range 3 {
				w.save(A, fmt.Sprint(d, "/", i))
			}
		}
		w.settle()
		all := numbers(w.mem[A]) // that nobody gave up
		by := map[string]Side{}  // who deleted a copy of what
		// What was where. A new file in the place of one that its user moved
		// away, and then deleted, is the same as an edit of it. So nobody does
		// both.
		was, over := [2]map[string]string{{}, {}}, [2]map[string]bool{{}, {}}
		var from []string // what was moved
		names := 0
		for range 10 {
			for range w.r.Intn(4) {
				w.pass()
				side := Side(w.r.Intn(2))
				d := w.mem[side]
				maps.Copy(was[side], d.files(false))
				p := w.pick(side, w.r.Intn(3) == 0)
				switch w.r.Intn(10) {
				default: // move
					to := w.pick(side, true)
					if p == "" || strings.HasPrefix(to+"/", p+"/") {
						continue
					}
					names++
					q := join(to, fmt.Sprint("new", names))
					if w.r.Intn(4) == 0 {
						q = w.newPath(side)
					}
					err := d.rename(p, q)
					w.logf("user %v: rename %s to %s: %v", side, p, q, err)
					if err == nil {
						from = append(from, p)
					}
				case 0: // edit
					if c, ok := w.content(side, p); ok && p != "" {
						delete(all, c[:5])
						w.save(side, p)
						all[fmt.Sprintf("%05d", w.n)] = true
					}
				case 1, 2: // a new file where one was moved from
					if len(from) == 0 {
						continue
					}
					p = from[w.r.Intn(len(from))]
					old, moved := was[side][p]
					who, deleted := by[old]
					if _, err := d.walk(p); err == nil || moved && deleted && who == side {
						continue
					}
					if n, err := d.walk(dirOf(p)); err == nil && n.kind == kindDir {
						saved++
						over[side][old] = true
						w.save(side, p)
						all[fmt.Sprintf("%05d", w.n)] = true
					}
				case 3, 4, 5, 6: // delete
					rest, lost := d.files(false), map[string]bool{}
					for q, c := range rest {
						if q == p || strings.HasPrefix(q, p+"/") {
							delete(rest, q)
							if !strings.HasSuffix(q, "/") {
								lost[c] = true
							}
						}
					}
					left := map[string]bool{}
					for _, c := range rest {
						left[c] = true
					}
					ok := p != ""
					for c := range lost {
						s, before := by[c]
						ok = ok && left[c] && (!before || s == side) && !over[side][c]
					}
					if ok {
						for c := range lost {
							by[c] = side
						}
						deleted++
						w.logf("user %v: delete %s", side, p)
						d.removeAll(p)
					}
				}
			}
			w.pass()
			w.hidden = map[heldAt]bool{}
			for range w.r.Intn(4) - 1 {
				side := Side(w.r.Intn(2))
				if p := w.pick(side, w.r.Intn(2) == 0); p != "" {
					w.logf("%v cannot read %s", side, p)
					w.hidden[heldAt{side, p}] = true
				}
			}
			if r, err := w.cutSync(150); err == nil && len(r.Done) == 0 {
				clear(by)
				was, over = [2]map[string]string{{}, {}}, [2]map[string]bool{{}, {}}
			}
		}
		w.settle()
		for i, d := range w.mem {
			got := numbers(d)
			for c := range all {
				if !got[c] {
					w.fatalf("%s is gone from %v", c, Side(i))
				}
			}
		}
	})
	if *seedFlag == 0 && (deleted == 0 || saved == 0) {
		t.Errorf("%d deleted, %d saved", deleted, saved)
	}
}

// movePair has the file r/f, with the content "one", and the folders q and z.
func movePair(t *testing.T, keep time.Duration) *memPair {
	p := newMemPair(t, 1)
	p.s.opt.KeepOld, p.s.opt.MaxDeletes, p.s.opt.MaxReplaces = keep, -1, -1
	for _, d := range []string{"q", "r", "z"} {
		p.mkdir(p.a, d)
		p.save(p.a, d+"/other", "other in "+d)
	}
	p.save(p.a, "r/f", "one")
	p.later()
	p.later()
	return p
}

// cutWhen syncs, and cancels as soon as a side has a content at a path.
func (p *memPair) cutWhen(d *memDisk, path, content string) {
	p.t.Helper()
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	p.s.maxBatch = 1
	p.hook = func(Side, string, ...string) error {
		if d.files(false)[path] == content {
			cancel()
		}
		return nil
	}
	p.s.Sync(c)
	p.hook = nil
	if c.Err() == nil {
		p.t.Fatal("not cut")
	}
	p.now = p.now.Add(time.Hour)
}

// ends syncs until nothing changes any more, and checks how often each side
// has a content. No move may be remembered then.
func (p *memPair) ends(want map[string]int) {
	p.t.Helper()
	for range 4 {
		if _, err := p.later(); err != nil {
			p.t.Error(err)
		}
	}
	for i, d := range []*memDisk{p.a, p.b} {
		for c, n := range want {
			if got := contents(d)[c]; got != n {
				p.t.Errorf("%q is %d times on %v, want %d:\n%s", c, got, Side(i), n, show(d.files(false)))
			}
		}
	}
	if m := p.moves(); len(m) != 0 {
		p.t.Errorf("still remembered: %v", m)
	}
}

// B deletes the new place of a move that was cut off, and keeps the old one.
// Meanwhile something else has happened as well.
func TestKeptOldPlace(t *testing.T) {
	type pair = *memPair
	move := func(p pair, from, to, content string) {
		p.rename(p.a, from, to)
		p.cutWhen(p.b, to, content)
	}
	for _, tc := range []struct {
		name string
		do   func(p pair)
		want map[string]int
	}{
		{"A edited the new one", func(p pair) {
			move(p, "r/f", "q/f", "one")
			p.save(p.a, "q/f", "edited")
			p.cutWhen(p.b, "q/f", "edited")
			p.b.removeAll("q/f")
		}, map[string]int{"one": 1, "edited": 0}},
		{"B edited the new one", func(p pair) {
			move(p, "r/f", "q/f", "one")
			p.save(p.b, "q/f", "edited")
			p.cutWhen(p.a, "q/f", "edited")
			p.b.removeAll("q/f")
		}, map[string]int{"one": 1, "edited": 0}},
		{"B edited the new one and moved it on", func(p pair) {
			move(p, "r/f", "q/f", "one")
			p.save(p.b, "q/f", "edited")
			p.cutWhen(p.a, "q/f", "edited")
			p.rename(p.b, "q/f", "z/f")
		}, map[string]int{"one": 0, "edited": 1}},
		{"another file has made the same move", func(p pair) {
			move(p, "r/f", "q/f", "one")
			p.rename(p.a, "q/f", "z/f")
			p.save(p.a, "r/f", "two")
			p.cutWhen(p.b, "r/f", "two")
			move(p, "r/f", "q/f", "two")
			p.b.removeAll("q/f")
		}, map[string]int{"one": 1, "two": 1}},
		{"A saved a new file at the old place before the first sync", func(p pair) {
			p.rename(p.a, "r/f", "a")
			p.save(p.a, "r/f", "two")
			p.cutWhen(p.b, "a", "one")
			p.b.removeAll("a")
		}, map[string]int{"one": 1, "two": 1}},
		{"moved three times, and one more of the four deleted", func(p pair) {
			move(p, "r/f", "q/f", "one")
			move(p, "q/f", "z/f", "one")
			move(p, "z/f", "a", "one")
			p.b.removeAll("q/f")
			p.b.removeAll("a")
		}, map[string]int{"one": 1}},
		{"B had moved it on before", func(p pair) {
			move(p, "r/f", "q/f", "one")
			p.rename(p.b, "q/f", "z/f")
			p.cutWhen(p.a, "z/f", "one")
			p.b.removeAll("z/f")
			p.later()
			if p.b.files(false)["r/f"] != "one" {
				p.t.Error("r/f is gone from B")
			}
		}, map[string]int{"one": 1}},
	} {
		for _, keep := range []time.Duration{0, -1} {
			t.Run(fmt.Sprint(tc.name, keep), func(t *testing.T) {
				p := movePair(t, keep)
				tc.do(p)
				p.ends(tc.want)
			})
		}
	}
}

// Files of equal content, such as empty ones, are deletions each. That another
// one arrives does not mean that one of them was moved on.
func TestKeptOldPlaceOfEqualFiles(t *testing.T) {
	t.Run("a new one", func(t *testing.T) {
		p := movePair(t, 0)
		p.save(p.a, "r/g", "one")
		p.later()
		p.later()
		p.rename(p.a, "r", "s")
		p.cutWhen(p.b, "s/other", "other in r")
		p.save(p.a, "z/new", "one")
		p.b.removeAll("s")
		p.ends(map[string]int{"one": 3, "other in r": 1})
	})
	t.Run("one of two moved on", func(t *testing.T) {
		p := movePair(t, 0)
		p.save(p.a, "r/g", "one")
		p.later()
		p.later()
		p.rename(p.a, "r", "s")
		p.cutWhen(p.b, "s/other", "other in r")
		p.rename(p.b, "s/g", "z/g")
		p.b.removeAll("s/f")
		p.ends(map[string]int{"one": 2, "other in r": 1})
	})
	checked := 0
	for seed := range int64(300) {
		r := rand.New(rand.NewSource(seed))
		p := newMemPair(t, 1)
		p.s.opt.MaxDeletes, p.s.opt.MaxReplaces, p.s.maxBatch = -1, -1, 1
		p.mkdir(p.a, "d")
		n := 2 + r.Intn(3)
		for i := range n {
			p.save(p.a, fmt.Sprint("d/", i), "same")
		}
		p.later()
		p.later()
		from := "d"
		for _, to := range []string{"e", "f"}[:1+r.Intn(2)] {
			if r.Intn(2) == 0 {
				p.save(p.a, fmt.Sprint(from, "/new", r.Intn(n)), "same")
			}
			p.rename(p.a, from, to)
			from = to
			for range 1 + r.Intn(2) {
				at := 1 + r.Intn(n+1)
				c, cancel := context.WithCancel(ctx)
				p.hook = func(side Side, op string, paths ...string) error {
					if side == B && op == "move" {
						if at--; at == 0 {
							cancel()
						}
					}
					return nil
				}
				p.s.Sync(c)
				cancel()
				p.hook = nil
				p.now = p.now.Add(time.Hour)
			}
		}
		old := 0
		for q := range p.b.files(false) {
			if strings.HasPrefix(q, "d/") && q != "d/" {
				old++
			}
		}
		if old != n {
			continue // some of d are gone already
		}
		checked++
		p.b.removeAll("e")
		p.b.removeAll("f")
		for range 4 {
			p.later()
		}
		if got := contents(p.b)["same"]; got < n {
			t.Fatalf("seed %d: %d of %d left\n%s", seed, got, n, show(p.b.files(false)))
		}
	}
	if checked == 0 {
		t.Error("nothing was checked")
	}
}

// equalMoves has n equal files moved from d to e on A, in a sync that is cut off
// after x copies. Then one that B does not have yet is moved on to z, and the
// next sync is cut off as well.
func equalMoves(t *testing.T, n, x int) *memPair {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "d")
	for i := range n {
		p.save(p.a, fmt.Sprintf("d/%02d", i), "same")
		p.save(p.a, fmt.Sprintf("other%02d", i), fmt.Sprint("other ", i))
	}
	p.later()
	p.later()
	p.rename(p.a, "d", "e")
	p.cutWhen(p.b, fmt.Sprintf("e/%02d", x-1), "same")
	p.rename(p.a, fmt.Sprintf("e/%02d", x), "z")
	p.cutWhen(p.b, fmt.Sprintf("e/%02d", 2*x), "same")
	return p
}

// Files of equal content that are moved together stay files of their own.
func TestEqualFilesMovedOn(t *testing.T) {
	t.Run("B deletes the new places", func(t *testing.T) {
		p := equalMoves(t, 6, 2)
		n := 0
		for q := range p.b.files(false) {
			if strings.HasPrefix(q, "d/") && q != "d/" {
				n++
			}
		}
		if n != 6 {
			t.Fatalf("%d of d left", n)
		}
		p.b.removeAll("e")
		p.ends(map[string]int{"same": 6})
	})
	t.Run("A deletes all", func(t *testing.T) {
		p := equalMoves(t, 60, 1)
		p.a.removeAll("e")
		p.a.removeAll("z")
		if pl, err := p.s.Plan(ctx); err != nil || pl.Stop == nil || pl.Deletes[B] != 60 {
			t.Errorf("Deletes %v, stop %v, %v", pl.Deletes, pl.Stop, err)
		}
	})
	t.Run("other ones deleted meanwhile", func(t *testing.T) {
		p := movePair(t, 0)
		p.mkdir(p.a, "d")
		p.save(p.a, "d/1", "one")
		p.save(p.a, "d/2", "one")
		p.later()
		p.later()
		p.rename(p.b, "r/f", "d/5")
		p.cutWhen(p.a, "d/5", "one")
		p.a.removeAll("d/5") // and keeps r/f
		p.rename(p.a, "d", "e")
		p.ends(map[string]int{"one": 3})
	})
}

// Nobody deletes anything, so nothing may stop the sync.
func TestNoStopWhenMovedOn(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "r")
	for i := range 12 {
		p.save(p.a, fmt.Sprintf("r/%02d", i), fmt.Sprintf("content %02d", i))
		p.save(p.a, fmt.Sprintf("o%02d", i), fmt.Sprintf("other %02d", i))
	}
	p.later()
	p.later()
	p.rename(p.a, "r", "q")
	p.cutWhen(p.b, "q/11", "content 11")
	p.rename(p.b, "q", "z")
	if pl, err := p.s.Plan(ctx); err != nil || pl.Stop != nil || pl.Deletes != [2]int{} {
		t.Errorf("Deletes %v, stop %v, %v", pl.Deletes, pl.Stop, err)
	}
	p.ends(map[string]int{"content 00": 1, "content 11": 1})
}

// A moves x to y and edits it, while B cannot remove x. Then B moves the edited
// one on to z. A keeps y until it has z, and nothing counts as deleted.
func TestEditedCopyMovedOn(t *testing.T) {
	for _, keep := range []time.Duration{0, -1} {
		p := movePair(t, keep)
		p.rename(p.a, "r/f", "q/f")
		p.cutWhen(p.b, "q/f", "one")
		p.save(p.a, "q/f", "edited")
		p.cutWhen(p.b, "q/f", "edited")
		if p.b.files(false)["r/f"] != "one" {
			t.Fatal("r/f is gone from B")
		}
		p.rename(p.b, "q/f", "z/f")
		if pl, err := p.s.Plan(ctx); err != nil || pl.Deletes != [2]int{} {
			t.Errorf("KeepOld %v: Deletes %v, %v", keep, pl.Deletes, err)
		}
		p.hook = func(side Side, op string, paths ...string) error {
			if side == A && op == "create" && strings.Contains(paths[0], "-t") {
				return errors.New("I/O error")
			}
			return nil
		}
		p.later()
		p.hook = nil
		if contents(p.a)["edited"] == 0 {
			t.Errorf("KeepOld %v: A has none left:\n%s", keep, show(p.a.files(false)))
		}
		p.ends(map[string]int{"one": 0, "edited": 1})
	}
}

// Both users have moved the file, and something cannot be read for a while.
func TestMovedOnUnseen(t *testing.T) {
	hide := func(p *memPair, side Side, op, path string) {
		t.Helper()
		p.hook = func(s Side, o string, paths ...string) error {
			if s == side && o == op && paths[0] == path {
				return fs.ErrPermission
			}
			return nil
		}
		if _, err := p.later(); err == nil {
			t.Error("everything could be read")
		}
		p.hook = nil
	}
	for _, keep := range []time.Duration{0, -1} {
		// A still has the file in q, which the next run does not see. So the
		// moves are not over with that run.
		p := movePair(t, keep)
		p.rename(p.a, "r/f", "q/f")
		p.cutWhen(p.b, "q/f", "one")
		p.rename(p.b, "q/f", "z/f")
		p.cutWhen(p.a, "z/f", "one")
		hide(p, A, "list", "q")
		p.a.removeAll("z/f")
		p.ends(map[string]int{"one": 1})

		// Nobody can tell yet that the new file on B is this one. It must not
		// be there twice in the end.
		p = movePair(t, keep)
		p.rename(p.a, "r/f", "q/f")
		p.cutWhen(p.b, "q/f", "one")
		p.rename(p.b, "q/f", "z/f")
		hide(p, B, "open", "z/f")
		p.ends(map[string]int{"one": 1})
	}
}

// The folders of a move that was cut off get names that differ only in case.
func TestKeptOldPlaceRespelled(t *testing.T) {
	for _, tc := range []struct{ folder, deleted string }{
		{"q", "Q/f"}, {"q", "r/f"}, {"r", "q/f"}, {"r", "R/f"},
	} {
		for _, cut := range []bool{false, true} {
			t.Run(fmt.Sprint(tc, cut), func(t *testing.T) {
				p := movePair(t, 0)
				p.a.fold, p.b.fold = true, true
				p.rename(p.a, "r/f", "q/f")
				p.cutWhen(p.b, "q/f", "one")
				p.rename(p.a, tc.folder, strings.ToUpper(tc.folder))
				if cut { // the new name gets to B, and no more
					p.cutWhen(p.b, strings.ToUpper(tc.folder)+"/other", "other in "+tc.folder)
				}
				p.b.removeAll(tc.deleted)
				p.ends(map[string]int{"one": 1})
			})
		}
	}
}

// Version 0.4 kept the moves under a key without the content.
func TestMovesOf04(t *testing.T) {
	for _, deleted := range []string{"", "q/f", "r/f"} {
		p := movePair(t, 0)
		p.rename(p.a, "r/f", "q/f")
		p.cutWhen(p.b, "q/f", "one")
		list := p.moves()
		if len(list) != 1 {
			t.Fatal(list)
		}
		if err := p.s.st.db.Update(func(tx *kv.Tx) error {
			b, err := tx.Bucket(bucketMoved)
			if err != nil {
				return err
			}
			v, _, err := b.Get(list[0].key())
			if err != nil {
				return err
			}
			if err := b.Delete(list[0].key()); err != nil {
				return err
			}
			return b.Put(pathKey(list[0].side.String(), list[0].from+"\x00"+list[0].to), v)
		}); err != nil {
			t.Fatal(err)
		}
		if deleted != "" {
			p.b.removeAll(deleted)
		}
		p.ends(map[string]int{"one": 1})
	}
}

// The new place was never on B, so nobody can have deleted it there.
func TestNoConflictWithOneUser(t *testing.T) {
	for _, keep := range []time.Duration{0, -1} {
		p := movePair(t, keep)
		p.rename(p.a, "r/f", "q/f")
		p.save(p.a, "r/f", "two")
		c, cancel := context.WithCancel(ctx)
		p.hook = func(Side, string, ...string) error {
			if len(p.moves()) > 0 {
				cancel()
			}
			return nil
		}
		p.s.Sync(c)
		p.hook = func(side Side, op string, paths ...string) error {
			if side == A && op == "list" && paths[0] == "q" {
				return fs.ErrPermission
			}
			return nil
		}
		if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
			t.Error(err)
		}
		p.hook = nil
		p.ends(map[string]int{"one": 1, "two": 1})
		if n := len(p.a.files(false)); n != 8 {
			t.Errorf("%d files and folders, want 8:\n%s", n, show(p.a.files(false)))
		}
	}
}

// TestOneUser has only one user. However the syncs are canceled, both sides are
// in the end what that one has made of it, and what counts as deleted is what
// that one has no copy of.
func TestOneUser(t *testing.T) {
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.syncer().opt.MaxDeletes = -1
		w.s.opt.MaxReplaces = -1
		if w.r.Intn(2) == 0 {
			w.s.opt.KeepOld = -1
		}
		w.mem[A].plain, w.mem[B].plain = false, false // see TestLastCopyStays
		me := Side(w.r.Intn(2))
		for _, d := range []string{"x", "y"} {
			w.mem[me].mkdir(d)
			for i := range 3 {
				w.save(me, fmt.Sprint(d, "/", i))
			}
		}
		w.settle()
		for range 7 {
			for range w.r.Intn(5) {
				w.pass()
				if w.r.Intn(2) == 0 {
					w.act(me, "")
					continue
				}
				p, d := w.pick(me, w.r.Intn(3) == 0), w.pick(me, true)
				if p != "" && !strings.HasPrefix(d+"/", p+"/") {
					q := join(d, w.names[w.r.Intn(len(w.names))])
					w.logf("user %v: rename %s to %s: %v", me, p, q, w.mem[me].rename(p, q))
				}
			}
			w.pass()
			p, err := w.s.Plan(ctx)
			if err != nil {
				w.fatalf("%v", err)
			}
			mine, gone := numbers(w.mem[me]), map[string]bool{}
			for _, a := range p.Actions {
				if c, ok := w.content(me.other(), a.Path); a.Op == Delete && ok && !mine[c[:5]] {
					gone[c[:5]] = true
				}
			}
			if !p.Recovery && (len(gone) != p.Deletes[me.other()] || p.Deletes[me] != 0) {
				w.fatalf("Deletes = %v, want %v: %v", p.Deletes, gone, p.Actions)
			}
			c, cancel := context.WithCancel(ctx)
			n := w.r.Intn(150)
			w.hook = func(Side, string, ...string) error {
				if n--; n < 0 {
					cancel()
				}
				return nil
			}
			r, err := w.s.Sync(c)
			cancel()
			w.hook = nil
			w.logf("sync: %v, failed %v, %v", r.Done, r.Failed, err)
		}
		want := show(w.mem[me].files(false))
		w.settle()
		w.check()
		if got := show(w.mem[me].files(false)); got != want {
			w.fatalf("%v had\n%s", me, want)
		}
	})
}
