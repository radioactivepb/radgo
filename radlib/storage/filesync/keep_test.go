package filesync

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"strings"
	"testing"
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
