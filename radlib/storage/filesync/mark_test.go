package filesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// stopped syncs and returns the reason why the sync was stopped, or nil. It
// checks that a stopped sync changes nothing.
func (p *memPair) stopped() *DeleteError {
	p.t.Helper()
	before := p.all()
	_, err := p.later()
	var stop *DeleteError
	if err != nil && !errors.As(err, &stop) {
		p.t.Fatal(err)
	}
	if stop != nil && p.all() != before {
		p.t.Error("a stopped sync changed something")
	}
	return stop
}

// all shows everything in both folders.
func (p *memPair) all() string {
	return show(p.a.files(true)) + show(p.b.files(true)) + fmt.Sprint(p.a.marks(), p.b.marks())
}

// allow syncs in spite of a stop.
func (p *memPair) allow() {
	p.t.Helper()
	pl, err := p.s.Plan(ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	pl.AllowDeletes = true
	if _, err := p.s.Apply(ctx, pl); err != nil {
		p.t.Fatal(err)
	}
}

// An older copy of a drive turns up in its place (#222).
func TestOlderCopy(t *testing.T) {
	for _, what := range []string{"copied after a sync", "copied before the first sync"} {
		p := newMemPair(t, 1)
		for i := range 20 {
			p.save(p.a, fmt.Sprintf("f%02d", i), fmt.Sprintf("old %d", i))
		}
		p.later()
		older := p.b.root.clone()
		if what != "copied after a sync" {
			delete(older.kids, p.b.marks()[0])
		}
		for i := range 5 {
			delete(older.kids, fmt.Sprintf("f%02d", i))
		}
		for i := range 15 {
			p.save(p.a, fmt.Sprintf("f%02d", i+5), "newer")
		}
		p.save(p.a, "same", "same")
		p.later()
		right := p.b.root
		p.b.root = older
		want := &DeleteError{Side: A, Emptied: true, Unmarked: true, Deletes: 6, Known: 21}
		if d := p.stopped(); !reflect.DeepEqual(d, want) {
			t.Fatalf("%s: got %+v", what, d)
		}
		// With one file as it should be, it is not Emptied.
		p.save(p.b, "same", "same")
		p.save(p.b, "f00", "old 0")
		want = &DeleteError{Side: A, Unmarked: true, Deletes: 4, Replaces: 15, Known: 21}
		if d := p.stopped(); !reflect.DeepEqual(d, want) {
			t.Fatalf("%s: got %+v", what, d)
		}
		// The right one is back.
		p.b.root = right
		if d := p.stopped(); d != nil {
			t.Fatalf("%s: the right folder: %v", what, d)
		}
		// The user wants the older one, and is asked only once.
		p.b.root = older
		p.allow()
		p.a.removeAll("f05")
		p.b.removeAll("f06")
		if d := p.stopped(); d != nil {
			t.Errorf("%s: after it was allowed: %v", what, d)
		}
		if a, b := p.a.files(false), p.b.files(false); len(a) != 15 || !reflect.DeepEqual(a, b) || a["f07"] != "old 7" {
			t.Errorf("%s: A:\n%sB:\n%s", what, show(a), show(b))
		}
	}
}

// A drive is not mounted, and there are so few files that a deletion of all
// could be the user's.
func TestUnmountedFewFiles(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	right := p.b.root
	p.b.root = p.b.node(kindDir)
	p.save(p.b, "other", "in the empty folder")
	if d := p.stopped(); d == nil || !d.Unmarked || d.Side != A || d.Deletes != 1 {
		t.Errorf("got %+v", d)
	}
	p.b.root = right
	if d := p.stopped(); d != nil {
		t.Error(d)
	}
	p.want("x", "one")
	// The same deletion in the right folder is the user's.
	p.b.removeAll("x")
	p.save(p.b, "other", "new")
	if d := p.stopped(); d != nil {
		t.Error(d)
	}
	if _, ok := p.a.files(false)["x"]; ok {
		t.Error("x is still on A")
	}
}

// Somebody deletes the markers. A sync that only adds files runs, and makes
// new ones.
func TestMarkerDeleted(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	drop := func() {
		for _, d := range []*memDisk{p.a, p.b} {
			for _, m := range d.marks() {
				d.removeAll(m)
			}
		}
	}
	drop()
	// Not while something could not be read: it may be older than here.
	p.save(p.a, "y", "two")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "open" && paths[0] == "y" {
			return fs.ErrPermission
		}
		return nil
	}
	if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	if len(p.a.marks())+len(p.b.marks()) != 0 {
		t.Error("marked after a sync that left something out")
	}
	p.hook = nil
	if d := p.stopped(); d != nil {
		t.Fatal(d)
	}
	if len(p.a.marks()) != 1 || len(p.b.marks()) != 1 {
		t.Fatalf("markers: %v, %v", p.a.marks(), p.b.marks())
	}
	p.a.removeAll("x")
	if d := p.stopped(); d != nil {
		t.Error(d)
	}
	// With nothing else to do, too, and then nothing is written any more.
	drop()
	p.later()
	if len(p.a.marks()) != 1 || len(p.b.marks()) != 1 {
		t.Fatalf("markers: %v, %v", p.a.marks(), p.b.marks())
	}
	before := fmt.Sprint(p.a.marks(), p.b.marks())
	p.s.beforeCommit = nil
	for range 3 {
		p.later()
	}
	if now := fmt.Sprint(p.a.marks(), p.b.marks()); now != before {
		t.Errorf("a sync with nothing to do changed the markers: %v, then %v", before, now)
	}
}

// Each side may have the marker of before or of after a sync that was cut
// off, whatever the other one has.
func TestCutBetweenMarkers(t *testing.T) {
	cut := errors.New("cut")
	for stop := range 8 {
		p := newMemPair(t, 1)
		p.save(p.a, "x", "one")
		p.save(p.a, "y", "one")
		p.later()
		first := [2][]string{p.a.marks(), p.b.marks()}
		p.save(p.a, "x", "two")
		n := 0
		wrap := p.s.wrap
		p.s.wrap = func(side Side, tr tree) tree {
			return hookTree{tr, func(op string, paths ...string) error {
				if _, _, ok := cutMark(paths[0]); ok && op == "move" || n > 0 {
					if n++; n > stop {
						return cut
					}
				}
				return nil
			}}
		}
		p.later()
		p.s.wrap = wrap
		changed := [2]bool{!reflect.DeepEqual(p.a.marks(), first[A]), !reflect.DeepEqual(p.b.marks(), first[B])}
		if stop == 1 && changed != [2]bool{true, false} {
			t.Fatalf("not cut between the two: %v", changed)
		}
		p.a.removeAll("y")
		if d := p.stopped(); d != nil {
			t.Errorf("cut after %d steps, markers changed %v: %v", stop, changed, d)
		}
		p.later()
		p.want("x", "two")
		if len(p.b.files(false)) != 1 || len(p.a.marks()) != 1 || len(p.b.marks()) != 1 {
			t.Errorf("cut after %d steps: B:\n%s%v %v", stop, show(p.b.files(false)), p.a.marks(), p.b.marks())
		}
	}
}

// Two computers sync the same drive, each with its own state file.
func TestTwoPairsOneDrive(t *testing.T) {
	p, q := newMemPair(t, 1), newMemPair(t, 1)
	q.s.folders[B], q.b = memFolder{p.b}, p.b
	sync := func() {
		t.Helper()
		for _, x := range []*memPair{p, q, p} {
			if d := x.stopped(); d != nil {
				t.Fatal(d)
			}
			pl, err := x.s.Plan(ctx)
			if err != nil || len(pl.Skipped) != 0 || !pl.Empty() {
				t.Fatalf("Plan: %v, skipped %v, %v", pl.Actions, pl.Skipped, err)
			}
		}
	}
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.save(q.a, "z", "one")
	sync()
	for i := range 4 {
		p.save(p.a, "x", fmt.Sprint("p", i))
		sync()
		p.save(q.a, "z", fmt.Sprint("q", i))
		q.a.removeAll("y")
		sync()
		p.save(p.b, "y", fmt.Sprint("b", i))
		sync()
	}
	for _, d := range []*memDisk{p.a, q.a, p.b} {
		if got := d.files(false); !reflect.DeepEqual(got, map[string]string{"x": "p3", "y": "b3", "z": "q3"}) {
			t.Errorf("got\n%s", show(got))
		}
	}
	if a, b, both := p.a.marks(), q.a.marks(), p.b.marks(); len(a) != 1 || len(b) != 1 || len(both) != 2 {
		t.Errorf("markers: %v, %v, on the drive %v", a, b, both)
	}
}

// A folder in which no marker can be made is synced as before there were any.
func TestNoMarkerPossible(t *testing.T) {
	p := newMemPair(t, 1)
	commits := 0
	p.s.beforeCommit = func() error { commits++; return nil }
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if _, _, ok := cutMark(paths[0]); ok && side == A {
				return fs.ErrPermission
			}
			return nil
		}}
	}
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.later()
	p.a.removeAll("x")
	if d := p.stopped(); d != nil {
		t.Error(d)
	}
	if len(p.b.files(false)) != 1 || len(p.a.marks()) != 0 || len(p.b.marks()) != 1 {
		t.Errorf("B:\n%s", show(p.b.files(false)))
	}
}

// The user copies a whole folder into itself, and deletes the copy again.
func TestFolderCopiedIntoItself(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	in := p.a.root.clone()
	in.id = 1000 // a copy is another folder
	p.a.root.kids["backup"] = in
	p.later()
	p.want("backup/x", "one")
	if len(p.b.marks()) != 1 {
		t.Errorf("markers: %v, %v", p.a.marks(), p.b.marks())
	}
	p.b.removeAll("backup")
	p.later()
	if got := p.a.files(false); len(got) != 1 {
		t.Errorf("A:\n%s", show(got))
	}
}

func TestMaxReplaces(t *testing.T) {
	for _, c := range []struct {
		known, opt, edits int
		stop              bool
	}{
		{300, 0, 150, false}, {300, 0, 151, true}, {300, 0, 300, true}, {20, 0, 20, false}, {21, 0, 21, true},
		{300, -1, 300, false}, {300, 5, 5, false}, {300, 5, 6, true},
	} {
		p := newMemPair(t, 1)
		p.s.opt.MaxReplaces = c.opt
		for i := range c.known {
			p.save(p.a, fmt.Sprint(i), fmt.Sprint("photo ", i))
		}
		p.later()
		for i := range c.edits {
			p.save(p.b, fmt.Sprint(i), "")
		}
		d := p.stopped()
		if (d != nil) != c.stop || d != nil && (d.Side != A || d.Replaces != c.edits || d.Known != c.known || d.Deletes != 0) {
			t.Errorf("%+v: %+v", c, d)
		}
		if !c.stop {
			continue
		}
		pl, err := p.s.Plan(ctx)
		if err != nil || pl.Replaces != [2]int{c.edits, 0} {
			t.Errorf("%+v: Plan: %v, %v", c, pl.Replaces, err)
		}
		p.allow()
		if got := p.a.files(false)["0"]; got != "" {
			t.Errorf("%+v: A has %q", c, got)
		}
	}

	// Log files that each take the name of the next lose nothing.
	p := newMemPair(t, 1)
	for i := range 40 {
		p.save(p.a, fmt.Sprint(i), fmt.Sprint("log ", i))
	}
	p.later()
	p.a.removeAll("39")
	for i := 38; i >= 0; i-- {
		if err := p.a.rename(fmt.Sprint(i), fmt.Sprint(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	p.save(p.a, "0", "new log")
	if d := p.stopped(); d != nil {
		t.Error(d)
	}
	p.want("39", "log 38")
}

// kept returns the old versions on B.
func (p *memPair) kept() (list []string) {
	for q, c := range p.b.files(true) {
		if strings.HasPrefix(q, oldName) && !strings.HasSuffix(q, "/") {
			list = append(list, c)
		}
	}
	slices.Sort(list)
	return list
}

// This computer's clock is far off at a sync, or jumps (#222).
func TestOldVersionsWrongClock(t *testing.T) {
	const day = 24 * time.Hour
	right := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for name, wrong := range map[string]time.Time{"1970": time.Unix(0, 0), "2099": time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)} {
		for _, first := range []bool{true, false} { // the old version is made with the wrong clock, or the right one
			p := newMemPair(t, 1)
			p.save(p.a, "x", "one")
			p.later()
			if first {
				p.now = wrong
			}
			p.save(p.a, "x", "two")
			p.later()
			if !first {
				// Wrong at every start, for a while.
				for i := range 12 {
					p.now = wrong.Add(time.Duration(i) * time.Minute)
					p.later()
					p.now = right.Add(time.Duration(i) * time.Hour)
					p.later()
				}
			}
			p.now = right.Add(day)
			for i := range 19 {
				p.later()
				p.now = p.now.Add(day)
				if len(p.kept()) != 1 {
					t.Fatalf("%s, first %v: gone after %d days", name, first, i)
				}
			}
			for range 12 {
				p.later()
				p.now = p.now.Add(day)
			}
			if len(p.kept()) != 0 {
				t.Errorf("%s, first %v: still there after more than 30 days", name, first)
			}
		}
	}
}

// A pause of any length counts for a third at most.
func TestOldVersionsAfterPause(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.later()
	for i, want := range []int{1, 1, 0} {
		p.now = p.now.Add(300 * 24 * time.Hour)
		p.later()
		if got := len(p.kept()); got != want {
			t.Errorf("sync %d after it: %d old versions", i+1, got)
		}
	}
}

// TestPassed compares the time that is counted with the time that went by,
// while the clock is wrong now and then.
func TestPassed(t *testing.T) {
	const most = int64(10 * time.Hour)
	r := rand.New(rand.NewSource(1))
	for range 3000 {
		var c passed
		real := int64(1_800_000_000e9)
		c.tick(real, most)
		start, glitches := real, int64(0)
		off := int64(0)
		for range 1 + r.Intn(60) {
			real += r.Int63n(most)
			switch r.Intn(12) {
			case 0:
				off = -real + r.Int63n(int64(time.Hour)) // about 1970
				glitches++
			case 1:
				off = r.Int63n(math.MaxInt64 - real)
				glitches++
			case 2, 3, 4:
				off = 0
			}
			before := c
			c.tick(real+off, most)
			if d := c.total - before.total; d < 0 || d > most {
				t.Fatalf("one sync counts %v", time.Duration(d))
			}
		}
		if glitches == 0 && c.total != real-start {
			t.Fatalf("right clock: %v counted, %v went by", time.Duration(c.total), time.Duration(real-start))
		}
		// Each jump forward counts for most, and there and back is one.
		if over := c.total - (real - start); over > glitches*most {
			t.Fatalf("%d wrong clocks: %v counted, %v went by", glitches, time.Duration(c.total), time.Duration(real-start))
		}
	}
	// 1970 for days, and then right again: that is no jump.
	c := passed{}
	c.tick(int64(1000*time.Hour), most)
	for i := range 50 {
		c.tick(int64(time.Duration(i)*time.Hour), most)
	}
	c.tick(int64(1049*time.Hour), most)
	if c.total != int64(49*time.Hour) {
		t.Errorf("counted %v, want 49h", time.Duration(c.total))
	}
}

// A state file of version 0.4 has no markers, and does not say how old an old
// version is.
func TestStateOf04(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.later()
	err := p.s.st.db.Update(func(tx *kv.Tx) error {
		m, err := tx.Bucket(bucketMeta)
		if err != nil {
			return err
		}
		for _, k := range []string{"markA", "markB", "clock"} {
			if err := m.Delete([]byte(k)); err != nil {
				return err
			}
		}
		old, err := tx.Bucket(bucketKept)
		if err != nil {
			return err
		}
		var keys, values [][]byte
		for e, err := range old.Scan(nil, nil) {
			if err != nil {
				return err
			}
			d := dec{b: e[1]}
			d.uint()
			d.str()
			d.int()
			d.int()
			d.int()
			var h digest
			d.hash(&h)
			keys, values = append(keys, slices.Clone(e[0])), append(values, slices.Clone(e[1][:len(e[1])-len(d.b)]))
		}
		for i := range keys {
			if err := old.Put(keys[i], values[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []*memDisk{p.a, p.b} {
		d.removeAll(d.marks()[0])
	}
	// The time may have been counted for months, if both versions are used in
	// turns.
	if err := p.s.st.write(&batch{clock: &passed{total: int64(90 * 24 * time.Hour), last: p.now.UnixNano()}}); err != nil {
		t.Fatal(err)
	}
	p.now = p.now.Add(29 * 24 * time.Hour)
	p.a.removeAll("y")
	if d := p.stopped(); d != nil {
		t.Fatal(d)
	}
	if len(p.a.marks()) != 1 || len(p.b.marks()) != 1 {
		t.Error("no markers")
	}
	if got := p.kept(); len(got) != 2 {
		t.Errorf("old versions: %v", got)
	}
	for range 31 {
		p.now = p.now.Add(24 * time.Hour)
		p.later()
	}
	if got := p.kept(); len(got) != 0 {
		t.Errorf("old versions after a month: %v", got)
	}
}

// The drive is changed for an older copy between Plan and Apply. Nothing about
// the top folder need tell that.
func TestSwappedAfterPlan(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.later()
	older := p.b.root.clone()
	p.save(p.a, "x", "two")
	p.later()
	p.save(p.a, "z", "new")
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.b.root = older
	before := p.all()
	if _, err := p.s.Apply(ctx, pl); !errors.Is(err, ErrStalePlan) || p.all() != before {
		t.Errorf("Apply: %v", err)
	}
	if d := p.stopped(); d == nil || !d.Unmarked {
		t.Errorf("got %+v", d)
	}
	if got := p.a.files(false)["x"]; got != "two" {
		t.Errorf("A: x = %q", got)
	}
	// And in the last moment.
	p.allow()
	older = p.b.root.clone()
	p.save(p.a, "x", "three")
	p.later()
	p.save(p.a, "w", "new")
	wrap := p.s.wrap
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if _, _, ok := cutMark(paths[0]); ok && side == B && op == "move" {
				p.b.root = older
			}
			return nil
		}}
	}
	p.later()
	p.s.wrap = wrap
	if d := p.stopped(); d == nil || !d.Unmarked || p.a.files(false)["x"] != "three" {
		t.Errorf("got %+v, x = %q", d, p.a.files(false)["x"])
	}
}

// The same change on both sides copies nothing, but an older copy of one of
// them is out of date after it.
func TestOlderThanEqualChange(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.later()
	older := p.b.root.clone()
	p.save(p.a, "x", "two")
	p.save(p.b, "x", "two")
	p.later()
	p.b.root = older
	if d := p.stopped(); d == nil || !d.Unmarked || d.Replaces != 1 {
		t.Errorf("got %+v", d)
	}
}

// What a sync leaves undone keeps a folder from getting a marker, unless the
// user has agreed. A sync that only puts files back never gives one.
func TestWhenMarked(t *testing.T) {
	setup := func() *memPair {
		p := newMemPair(t, 1)
		p.b.noSwap = true
		for _, f := range []string{"x", "y", "z"} {
			p.save(p.a, f, "one")
		}
		p.later()
		return p
	}
	unmark := func(p *memPair) { p.b.removeAll(p.b.marks()[0]) }
	noOpen := func(side Side, op string, paths ...string) error {
		if op == "open" && paths[0] == "new" {
			return fs.ErrPermission
		}
		return nil
	}

	p := setup()
	unmark(p)
	p.save(p.b, "new", "of another size")
	p.b.removeAll("x")
	p.hook = noOpen
	if d := p.stopped(); d == nil {
		t.Error("not stopped")
	}
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pl.AllowDeletes = true
	if _, err := p.s.Apply(ctx, pl); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	p.b.removeAll("y")
	if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
		t.Errorf("asked again: %v", err)
	}

	// Canceled halfway.
	p = setup()
	unmark(p)
	p.save(p.a, "new", "new")
	c, cancel := context.WithCancel(ctx)
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "create" {
			cancel()
		}
		return nil
	}
	if _, err := p.s.Sync(c); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(p.b.marks()) != 0 {
		t.Error("marked by a sync that was canceled")
	}

	// A file is moved aside when a run is cut off, and has to be put back.
	p = setup()
	p.save(p.a, "x", "two")
	cut := false
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && paths[0] == "x" {
			cut = true
		} else if cut {
			return errCrash
		}
		return nil
	}
	p.later()
	p.hook = nil
	unmark(p)
	pl, err = p.s.Plan(ctx)
	if err != nil || !pl.Recovery {
		t.Fatalf("Plan: %+v, %v", pl, err)
	}
	if _, err := p.s.Apply(ctx, pl); err != nil {
		t.Fatal(err)
	}
	if len(p.b.marks()) != 0 {
		t.Error("marked by a sync that only put files back")
	}
}

// Once the user has agreed, a folder that cannot get a marker any more is not
// asked about again.
func TestNoMarkerAnyMore(t *testing.T) { noMarkerAnyMore(t, fs.ErrPermission) }

// noMarkerAnyMore is TestNoMarkerAnyMore for one of the errors that say that a
// folder is only for reading.
func noMarkerAnyMore(t *testing.T, readOnly error) {
	p := newMemPair(t, 1)
	for _, f := range []string{"w", "x", "y", "z"} {
		p.save(p.a, f, "one")
	}
	p.later()
	p.b.removeAll(p.b.marks()[0])
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if _, _, ok := cutMark(paths[0]); ok && side == B {
				return readOnly
			}
			return nil
		}}
	}
	p.b.removeAll("x")
	if d := p.stopped(); d == nil {
		t.Error("not stopped")
	}
	p.allow()
	p.b.removeAll("y")
	if d := p.stopped(); d != nil {
		t.Errorf("asked again: %v", d)
	}
}

// The user agrees once, and the new marker cannot be written just then: the
// folder is not one that can never have a marker, so the state goes on
// expecting one, and the next folder that turns up there is asked about (#302).
func TestMarkerNotForgotten(t *testing.T) {
	for name, c := range map[string]struct {
		unmarked bool // B comes back without a marker, else as an older copy
		op       string
		err      error
	}{
		"disk full":             {unmarked: true},
		"old marker held":       {op: "move", err: errors.New("somebody has it open")},
		"drive pulled":          {op: "move", err: syscall.EIO},
		"drive pulled, no name": {unmarked: true, op: "create", err: syscall.EIO},
	} {
		t.Run(name, func(t *testing.T) {
			p := newMemPair(t, 1)
			for i := range 30 {
				p.save(p.a, fmt.Sprintf("f%02d", i), "version 1")
			}
			p.later()
			older := p.b.root.clone() // a second drive, copied from the first
			for i := range 8 {
				p.save(p.a, fmt.Sprintf("f%02d", i), "version 2, newer")
			}
			p.later()
			if c.unmarked {
				delete(p.b.root.kids, p.b.marks()[0])
				p.b.removeAll("f29")
			} else {
				p.b.root = older.clone()
			}
			if d := p.stopped(); d == nil || !d.Unmarked {
				t.Fatalf("no stop: %+v", d)
			}
			wrap := p.s.wrap
			if c.err == nil {
				p.b.free = 0
			} else {
				p.s.wrap = func(side Side, tr tree) tree {
					return hookTree{tr, func(op string, paths ...string) error {
						if _, _, ok := cutMark(paths[0]); ok && side == B && op == c.op {
							return c.err
						}
						return nil
					}}
				}
			}
			p.allow()
			p.s.wrap, p.b.free = wrap, -1

			right := p.b.root
			p.b.root = older // the other drive is put in, a file short
			p.b.removeAll("f28")
			before := p.a.files(false)
			if d := p.stopped(); d == nil || !d.Unmarked {
				t.Errorf("another drive: got %+v", d)
			}
			if after := p.a.files(false); !reflect.DeepEqual(before, after) {
				t.Errorf("A:\n%s", show(after))
			}
			// The one that the user allowed gets its marker when it can, and
			// then nothing more is asked.
			p.b.root = right
			p.later()
			if len(p.b.marks()) != 1 {
				t.Fatalf("markers on B: %v", p.b.marks())
			}
			p.b.removeAll("f10")
			if d := p.stopped(); d != nil {
				t.Errorf("with its marker: %v", d)
			}
		})
	}
}

// The disk fills while an allowed sync copies, and there is no room for the
// marker either. The next syncs delete nothing, and copy what is left once
// there is room (#302).
func TestAllowedSyncDiskFull(t *testing.T) {
	p := newMemPair(t, 1)
	for i := range 10 {
		p.save(p.a, fmt.Sprintf("f%02d", i), "one")
	}
	p.later()
	p.b.removeAll(p.b.marks()[0])
	p.b.removeAll("f00")
	for i := range 5 {
		p.save(p.a, fmt.Sprintf("new%d", i), strings.Repeat("n", 100))
	}
	p.b.free = 250 // two of the new files
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pl.AllowDeletes = true
	if _, err := p.s.Apply(ctx, pl); !errors.Is(err, ErrDiskFull) || len(p.b.marks()) != 0 {
		t.Fatalf("Apply: %v, markers %v", err, p.b.marks())
	}
	for range 2 {
		if _, err := p.later(); !errors.Is(err, ErrDiskFull) {
			t.Fatalf("still full: %v", err)
		}
	}
	p.b.free = -1
	if _, err := p.later(); err != nil {
		t.Fatal(err)
	}
	if a, b := p.a.files(false), p.b.files(false); len(a) != 14 || !reflect.DeepEqual(a, b) || len(p.b.marks()) != 1 {
		t.Errorf("A:\n%sB:\n%s%v", show(a), show(b), p.b.marks())
	}
}

// onMarks has fn called for what a sync does with the markers of a side.
func (p *memPair) onMarks(side Side, fn func(op string) error, run func()) {
	wrap := p.s.wrap
	defer func() { p.s.wrap = wrap }()
	p.s.wrap = func(s Side, tr tree) tree {
		return hookTree{wrap(s, tr), func(op string, paths ...string) error {
			if _, _, ok := cutMark(paths[0]); ok && s == side {
				return fn(op)
			}
			return nil
		}}
	}
	run()
}

// A sync changes files in a folder without the marker, and does not get to
// giving it one. The folder that has the last one is not the right one then.
func TestLastMarkerComesBack(t *testing.T) {
	full := func(op string) error {
		if op == "create" {
			return ErrDiskFull
		}
		return nil
	}
	allow := func(p *memPair) { p.onMarks(B, full, p.allow) }
	for _, tc := range []struct {
		name    string
		sync    func(p *memPair)
		another bool // file on B, and none that is gone
		again   bool // the deletion was not done, so the user is asked again
	}{
		{name: "allowed, disk full", sync: allow},
		{name: "allowed, canceled", again: true, sync: func(p *memPair) {
			pl, err := p.s.Plan(ctx)
			if err != nil {
				t.Fatal(err)
			}
			pl.AllowDeletes = true
			c, cancel := context.WithCancel(ctx)
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "move" && paths[len(paths)-1] == "zz" {
					cancel()
				}
				return nil
			}
			if _, err := p.s.Apply(c, pl); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			p.hook = nil
		}},
		{name: "only new files, disk full", another: true, sync: func(p *memPair) {
			p.onMarks(B, full, func() {
				if d := p.stopped(); d != nil {
					t.Fatal(d)
				}
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newMemPair(t, 1)
			for _, f := range []string{"w", "x", "y", "z"} {
				p.save(p.a, f, "one")
			}
			p.later()
			last := p.b.root.clone()
			p.b.removeAll(p.b.marks()[0])
			if tc.another {
				p.save(p.b, "new", "on another drive")
			} else {
				p.b.removeAll("y")
				p.save(p.a, "z", "newer")
				p.save(p.a, "zz", "new")
			}
			tc.sync(p)
			right := p.b.root
			p.b.root = last
			if d := p.stopped(); d == nil || !d.Unmarked {
				t.Errorf("got %+v, A:\n%s", d, show(p.a.files(false)))
			}
			p.b.root = right
			p.save(p.a, "more", "new")
			if d := p.stopped(); (d != nil) != tc.again {
				t.Errorf("the right one: %v", d)
			} else if tc.again {
				p.allow()
			}
			p.b.removeAll("w")
			if d := p.stopped(); d != nil {
				t.Errorf("the right one, marked: %v", d)
			}
		})
	}
}

// The file system has no way to make a file.
func TestNoMarkerUnsupported(t *testing.T) { noMarkerAnyMore(t, errors.ErrUnsupported) }

// A marker that cannot be renamed gets a new one beside it.
func TestMarkerNotRenamed(t *testing.T) {
	setup := func() (p *memPair, older *memNode) {
		p = newMemPair(t, 1)
		for _, f := range []string{"u", "v", "w", "x", "y", "z"} {
			p.save(p.a, f, "one")
		}
		p.later()
		older = p.b.root.clone()
		p.save(p.a, "x", "newer")
		p.later()
		return p, older
	}
	held := errors.New("somebody has it open")
	for _, tc := range []struct {
		name   string
		move   error
		remove error
	}{
		{"held", held, held},
		{"names are for good", fs.ErrPermission, fs.ErrPermission},
	} {
		fail := func(op string) error {
			switch op {
			case "move":
				return tc.move
			case "remove":
				return tc.remove
			}
			return nil
		}
		t.Run(tc.name, func(t *testing.T) {
			// In an older copy, the user is asked once.
			p, older := setup()
			p.b.root = older
			asked := 0
			p.onMarks(B, fail, func() {
				for _, f := range []string{"u", "v", "w"} {
					p.b.removeAll(f)
					if d := p.stopped(); d != nil {
						asked++
						p.allow()
					}
				}
			})
			if n := len(p.b.marks()); asked != 1 || tc.move != held && n != 2 {
				t.Errorf("asked %d times, %d markers", asked, n)
			}
			p.save(p.a, "y", "newer")
			p.later()
			if m := p.b.marks(); len(m) != 1 {
				t.Errorf("markers %v are left", m)
			}
		})
	}
	// In the right folder: a copy from before that sync is an older one.
	p, _ := setup()
	before := p.b.root.clone()
	p.save(p.a, "y", "newer")
	p.onMarks(B, func(op string) error {
		if op == "move" || op == "remove" {
			return held
		}
		return nil
	}, func() { p.later() })
	p.b.root = before
	if d := p.stopped(); d == nil || !d.Unmarked {
		t.Errorf("got %+v", d)
	}
}

// A folder that is for reading only now has a marker, or had one. Without the
// user's word it stays expected.
func TestReadOnlyWithoutMarker(t *testing.T) {
	p := newMemPair(t, 1)
	for _, f := range []string{"x", "y"} {
		p.save(p.a, f, "one")
	}
	p.later()
	p.b.removeAll(p.b.marks()[0])
	p.save(p.b, "new", "new")
	p.onMarks(B, func(string) error { return fs.ErrPermission }, func() {
		if d := p.stopped(); d != nil {
			t.Fatal(d)
		}
		p.b.removeAll("x")
		if d := p.stopped(); d == nil || !d.Unmarked {
			t.Errorf("got %+v", d)
		}
	})
}

// TestWrongFolders swaps the folders between syncs for copies of them and for
// empty ones, while syncs are cut off and markers cannot be renamed, removed or
// written. A folder that is older than the state never passes for the right one,
// and the right one always does.
func TestWrongFolders(t *testing.T) {
	older, right := 0, 0
	eachWorld(t, 150, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.remounted = true
		type drive struct {
			root *memNode
			at   int // the state of which it is as new
		}
		var drives [2][]*drive
		var in [2]*drive // that is there now
		var now [2]int   // counts the states
		var marked [2]*drive
		for i, d := range w.mem {
			in[i] = &drive{root: d.root}
			drives[i] = []*drive{in[i]}
		}
		records := func() map[string]string {
			files, _, _, err := w.syncer().st.load()
			if err != nil {
				w.fatalf("%v", err)
			}
			m := map[string]string{}
			for p, r := range files {
				if r.kind == kindFile {
					m[p] = string(r.hash[:])
				}
			}
			return m
		}
		for range 25 {
			for range w.r.Intn(5) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			i := w.r.Intn(2)
			d := w.mem[i]
			in[i].root = d.root
			switch w.r.Intn(8) {
			case 0, 1:
				w.logf("%v: copied", Side(i))
				drives[i] = append(drives[i], &drive{root: d.root.clone(), at: in[i].at})
			case 2:
				w.logf("%v: an empty folder", Side(i))
				id := d.root.id
				in[i] = &drive{root: d.node(kindDir), at: -1}
				in[i].root.id = id
				drives[i] = append(drives[i], in[i])
			case 3, 4, 5:
				n := w.r.Intn(len(drives[i]))
				in[i] = drives[i][n]
				w.logf("%v: folder %d, as of %d of %d", Side(i), n, in[i].at, now[i])
			}
			d.root = in[i].root
			d.settle()

			w.now = w.now.Add(4 * time.Second)
			w.syncer().opt.MaxDeletes, w.s.opt.MaxReplaces = -1, -1
			p, err := w.s.Plan(ctx)
			if err != nil {
				w.fatalf("%v", err)
			}
			for i := range in {
				if p.marks[i].cur == "" {
					continue
				}
				if in[i].at < now[i] {
					older++
					if p.marked[i] {
						w.fatalf("%v passes, as of %d of %d", Side(i), in[i].at, now[i])
					}
				}
				if marked[i] == in[i] {
					right++
					if !p.marked[i] {
						w.fatalf("%v is the right one and does not pass", Side(i))
					}
				}
			}
			p.AllowDeletes = w.r.Intn(3) == 0

			c, cancel := context.WithCancel(ctx)
			killed, faulty, n := false, false, 1<<30
			how, faults := w.r.Intn(4), [][]string{nil, nil, {"move"}, {"remove"}, {"move", "remove"}, {"create"}, {"write"}}[w.r.Intn(7)]
			if how > 0 {
				n = w.r.Intn(1 + w.r.Intn(120))
			}
			step := func() error {
				if n--; n >= 0 {
					return nil
				}
				if how == 1 {
					cancel()
					return nil
				}
				killed = true
				return errCrash
			}
			w.hook = func(side Side, op string, paths ...string) error {
				if _, _, ok := cutMark(paths[0]); ok && slices.Contains(faults, op) {
					faulty = true
					return errors.New("not now")
				}
				return step()
			}
			w.s.beforeCommit = step
			before := records()
			res, err := w.s.Apply(c, p)
			cancel()
			w.hook, w.s.beforeCommit = nil, nil
			w.logf("allowed %v, no %v: %v, %v", p.AllowDeletes, faults, res.Done, err)
			if killed {
				w.s.Close()
				w.s = nil
				if how == 3 {
					w.logf("power cut")
					for _, d := range w.mem {
						d.powerCut(w.r)
					}
				}
			}
			var stop *DeleteError
			if errors.As(err, &stop) {
				continue
			}
			state, err2 := w.syncer().st.loadMarks()
			if err2 != nil {
				w.fatalf("%v", err2)
			}
			// Without a record, nothing is deleted: only new ones make a copy older.
			fresh := false
			for p, h := range records() {
				fresh = fresh || before[p] != h
			}
			for i, d := range w.mem {
				// A new marker alone makes the others older, too.
				got := (!p.marked[i] || p.marks[i].cur == "") && slices.Contains(d.marks(), markName(w.s.st.pair, state[i].cur))
				if got || fresh {
					now[i]++
					in[i].at = now[i]
				} else if err == nil && !p.Recovery {
					in[i].at = now[i]
				}
				switch {
				case p.marked[i] && p.marks[i].cur != "":
					marked[i] = in[i]
				case p.Recovery:
				case err == nil && !faulty:
					marked[i] = in[i]
				default:
					marked[i] = nil
				}
			}
		}
		w.settle()
		if a, b := show(w.mem[A].files(false)), show(w.mem[B].files(false)); a != b {
			w.fatalf("the folders differ")
		}
	})
	if *seedFlag == 0 && (older == 0 || right == 0) {
		t.Errorf("%d older ones, %d right ones", older, right)
	}
}

// A copy of a folder that belongs to another pair has a marker, and maybe one
// of the "._" files of macOS. Neither is synced, or keeps the folder.
func TestMarkerOfAnotherPair(t *testing.T) {
	p := newMemPair(t, 1)
	other := markName("0123456789ab", "0123456789abcdef")
	p.save(p.a, "x", "one")
	p.save(p.b, "._"+other, "attributes")
	p.mkdir(p.a, "stick")
	p.save(p.a, "stick/f", "one")
	p.save(p.a, "stick/"+other, markText)
	p.save(p.a, "stick/._"+other, "attributes")
	r, err := p.later()
	if err != nil || len(r.Skipped) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(false); len(got) != 4 || got["._"+other] != "attributes" || got["stick/f"] != "one" {
		t.Errorf("B:\n%s", show(got))
	}
	p.b.removeAll("stick")
	if r, err = p.later(); err != nil || len(r.Skipped) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.a.files(false); len(got) != 1 {
		t.Errorf("A:\n%s", show(got))
	}
}

// Some keep old versions for no time at all.
func TestKeepOldTiny(t *testing.T) {
	p := newMemPair(t, 1)
	p.s.opt.KeepOld = 1
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.later()
	p.later()
	if got := p.kept(); len(got) != 0 {
		t.Errorf("old versions: %v", got)
	}
}

// The marker on real folders, with an older copy of one of them.
func TestMarkerOnDisk(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "y=1")
	p.sync()
	older := realDisk{dir: filepath.Join(p.dir, "older")}
	if err := os.CopyFS(older.dir, os.DirFS(p.b.dir)); err != nil {
		t.Fatal(err)
	}
	p.write(p.a, "x=22")
	p.sync()
	if len(p.a.marks()) != 1 || len(p.b.marks()) != 1 || p.a.marks()[0] != p.b.marks()[0] || p.b.marks()[0] == older.marks()[0] {
		t.Fatalf("markers: %v, %v, the older copy %v", p.a.marks(), p.b.marks(), older.marks())
	}
	text, err := os.ReadFile(p.b.p(p.b.marks()[0]))
	if err != nil || string(text) != markText {
		t.Errorf("the marker holds %q, %v", text, err)
	}
	p.s.Close()
	for _, m := range [][2]string{{p.b.dir, p.b.dir + "2"}, {older.dir, p.b.dir}} {
		if err := os.Rename(m[0], m[1]); err != nil {
			t.Fatal(err)
		}
	}
	p.open(nil)
	var stop *DeleteError
	if _, err := p.s.Sync(ctx); !errors.As(err, &stop) || !stop.Unmarked || stop.Side != A || stop.Replaces != 1 {
		t.Errorf("Sync: %v", err)
	}
	p.want(p.a, "x=22", "y=1")
}

// again repeats a sync that found a file to be another one than it seemed. In
// an older copy of a folder on a drive without file numbers, a file may have
// the size and time that another one was recorded with. The sync notices only
// when it reads the file, to replace or delete it. It leaves it alone then, and
// the next one knows.
func (w *world) again(res *Result, err error) (*Result, error) {
	if !errors.Is(err, ErrIncomplete) {
		return res, err
	}
	for _, p := range res.Failed {
		if !errors.Is(p.Err, ErrChanged) || !w.mem[p.Side].plain {
			return res, err
		}
	}
	w.logf("sync: %v %v", res.Done, err)
	next, err := w.s.Sync(context.Background())
	next.Done = append(res.Done, next.Done...)
	return next, err
}

// TestRemount puts older copies of a drive in its place, or an empty one.
// Without the user's word, none of that takes anything away on the other side.
func TestRemount(t *testing.T) {
	stops, runs := 0, 0
	eachWorld(t, 200, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.remounted = true
		type copied struct {
			root *memNode
			at   int
		}
		var older [2][]copied
		var changes [2]int // how often each folder got a new marker
		for i := range older {
			older[i] = append(older[i], copied{w.mem[i].node(kindDir), -1})
		}
		work := func() {
			for range w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
		}
		for range 12 {
			work()
			if side := w.r.Intn(2); w.r.Intn(3) == 0 {
				older[side] = append(older[side], copied{w.mem[side].root.clone(), changes[side]})
			}
			if w.r.Intn(3) > 0 {
				w.now = w.now.Add(4 * time.Second)
				if res, err := w.again(w.sync()); err != nil {
					w.fatalf("Sync: %v", err)
				} else if len(res.Done) > 0 {
					changes[A]++
					changes[B]++
				}
				continue
			}
			side := Side(w.r.Intn(2))
			c := older[side][w.r.Intn(len(older[side]))]
			right := w.mem[side].root
			w.mem[side].root = c.root.clone()
			w.mem[side].settle()
			if c.at < 0 && w.r.Intn(2) == 0 {
				w.mem[side].write("a", "in the empty folder", false)
			}
			w.logf("folder %v is as after change %d of %d", side, c.at, changes[side])
			w.now = w.now.Add(4 * time.Second)
			before := w.mem[side.other()].files(false)
			whole := show(w.mem[A].files(true)) + show(w.mem[B].files(true))
			w.syncer().opt.MaxDeletes, w.s.opt.MaxReplaces = -1, -1
			p, err := w.s.Plan(context.Background())
			if err != nil {
				w.fatalf("Plan: %v", err)
			}
			if c.at < changes[side] && changes[side] > 0 && p.marked[side] {
				w.fatalf("an older copy passes for the folder")
			}
			fits := p.marked == both
			res, err := w.again(w.s.Apply(context.Background(), p))
			w.logf("sync: %v %v", res.Done, err)
			var stop *DeleteError
			switch {
			case errors.As(err, &stop):
				stops++
				if now := show(w.mem[A].files(true)) + show(w.mem[B].files(true)); now != whole {
					w.fatalf("a stopped sync changed something")
				}
				if fits && !stop.Emptied {
					w.fatalf("stopped with the right markers: %v", stop)
				}
				w.mem[side].root = right
				w.mem[side].settle()
				if p, err := w.s.Plan(context.Background()); err != nil || p.marked != both {
					w.fatalf("the right folder does not pass: %v, %v", p.marked, err)
				}
				continue
			case err != nil:
				w.fatalf("Sync: %v", err)
			case !fits:
				runs++
				have := map[string]bool{}
				for _, c := range w.mem[side.other()].files(false) {
					have[c] = true
				}
				for p, c := range before {
					if !have[c] && !strings.HasSuffix(p, "/") {
						w.fatalf("LOST on %v: %s = %q", side.other(), p, c)
					}
				}
			}
			// Go on with this one. If anything changed, the copies are older.
			for i, fits := range p.marked {
				if len(res.Done) > 0 || !fits {
					changes[i]++
				}
			}
			w.saved, w.gone = map[string]bool{}, map[string]bool{}
			for _, d := range w.mem {
				for _, c := range d.files(false) {
					w.saved[c] = true
				}
			}
		}
		w.settle()
		w.check()
	})
	if *seedFlag == 0 && (stops == 0 || runs == 0) {
		t.Errorf("%d stops, %d syncs", stops, runs)
	}
}
