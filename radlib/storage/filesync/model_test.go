package filesync

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/text/glob"
)

var (
	rounds   = flag.Int("filesync.rounds", 0, "random worlds per test (0: a few)")
	seedFlag = flag.Int64("filesync.seed", 0, "run only this world, or with -filesync.rounds the first one")
)

// disk is what the simulated user needs of a side: memDisk or realDisk.
type disk interface {
	write(p, data string, inPlace bool) error
	mkdir(p string) error
	removeAll(p string) error
	rename(p, q string) error
	files(all bool) map[string]string
	marks() []string
}

// world is a pair of folders with a user who works in both.
type world struct {
	t     testing.TB
	r     *rand.Rand
	disks [2]disk
	mem   [2]*memDisk // nil for real folders
	open  func() (*Syncer, error)
	s     *Syncer
	now   time.Time
	n     int
	log   []string

	saved  map[string]bool // contents that the user saved
	gone   map[string]bool // ... and later replaced or deleted
	names  []string
	near   string
	noSwap bool // real folders without swap
	batch  int  // see Syncer.maxBatch
	// strict means that a content is given up only with the last file on
	// that side that has it.
	strict    bool
	remounted bool // a folder may lack the marker of the last sync
	hook      func(side Side, op string, paths ...string) error
	hidden    map[heldAt]bool // what cutSync cannot read
}

func newWorld(t testing.TB, seed int64) *world {
	w := &world{
		t: t, r: rand.New(rand.NewSource(seed)),
		now:   time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		saved: map[string]bool{}, gone: map[string]bool{},
		names: []string{"a", "b", "c.txt", "d", "Aa", "aA"},
	}
	clock := func() time.Time { return w.now }
	for i := range w.mem {
		d := newMemDisk(Side(i).String(), clock)
		d.tick = []time.Duration{1, time.Millisecond, time.Second, 2 * time.Second}[w.r.Intn(4)]
		d.skew = []time.Duration{0, 0, 61*time.Minute + 17*time.Second, -7*time.Hour + 23*time.Second, 400*24*time.Hour + time.Minute}[w.r.Intn(5)]
		d.noSwap = w.r.Intn(2) == 0
		d.plain = w.r.Intn(4) == 0
		d.sidecars = seed%int64(4+i) == 0
		d.madeUp = seed%int64(5+2*i) == 1
		w.mem[i], w.disks[i] = d, d
	}
	path := filepath.Join(t.TempDir(), "state")
	w.batch = 1 + w.r.Intn(6)
	opt := &Options{MaxDeletes: -1}
	if w.r.Intn(4) == 0 {
		opt.KeepOld = -1
	}
	w.open = func() (*Syncer, error) { return New(memFolder{w.mem[A]}, memFolder{w.mem[B]}, path, opt) }
	t.Cleanup(func() {
		if w.s != nil {
			w.s.Close()
		}
	})
	return w
}

func (w *world) logf(f string, a ...any) { w.log = append(w.log, fmt.Sprintf(f, a...)) }

func (w *world) fatalf(f string, a ...any) {
	w.t.Helper()
	w.t.Fatalf("%s\nlog:\n  %s\nA:\n%sB:\n%s", fmt.Sprintf(f, a...), strings.Join(w.log, "\n  "),
		show(w.disks[A].files(true)), show(w.disks[B].files(true)))
}

// syncer opens the Syncer when needed.
func (w *world) syncer() *Syncer {
	if w.s == nil {
		s, err := w.open()
		if err != nil {
			w.fatalf("New: %v", err)
		}
		s.now = func() time.Time { return w.now }
		s.wrap = func(side Side, t tree) tree {
			if w.noSwap {
				t = noSwapTree{t}
			}
			return hookTree{t, func(op string, paths ...string) error {
				if w.hook != nil {
					return w.hook(side, op, paths...)
				}
				return nil
			}}
		}
		s.maxBatch = w.batch
		w.s = s
	}
	return w.s
}

func (w *world) pick(side Side, wantDir bool) string {
	var list []string
	for p := range w.disks[side].files(false) {
		if d, isDir := strings.CutSuffix(p, "/"); isDir == wantDir {
			list = append(list, d)
		}
	}
	if len(list) == 0 {
		return ""
	}
	sort.Strings(list)
	return list[w.r.Intn(len(list))]
}

func (w *world) newPath(side Side) string {
	dir := ""
	if w.r.Intn(2) == 0 {
		dir = w.pick(side, true)
	}
	return join(dir, w.names[w.r.Intn(len(w.names))])
}

// lose notes what the user knowingly gives up at p. A folder is deleted with
// everything in it, so that includes a file the sync has just moved aside
// there, unless it is the other side's version on its way in.
func (w *world) lose(side Side, p string) {
	other := map[string]bool{}
	for _, c := range w.disks[side.other()].files(false) {
		other[c] = true
	}
	for q, c := range w.disks[side].files(true) {
		if strings.HasPrefix(q, p+"/") && strings.Contains(path.Base(q), "-h") && strings.HasPrefix(path.Base(q), reserved) && !other[c] {
			w.gone[c] = true
		}
	}
	for q, c := range w.disks[side].files(false) {
		if w.mem[side] != nil && w.mem[side].fold {
			q, p = strings.ToLower(q), strings.ToLower(p)
		}
		if q == p || strings.HasPrefix(q, p+"/") {
			w.gone[c] = w.gone[c] || !w.strict || !w.elsewhere(side, p, c)
		}
	}
}

// elsewhere reports whether a side has a content outside of p too.
func (w *world) elsewhere(side Side, p, content string) bool {
	for q, c := range w.disks[side].files(false) {
		if w.mem[side] != nil && w.mem[side].fold {
			q = strings.ToLower(q)
		}
		if c == content && q != p && !strings.HasPrefix(q, p+"/") {
			return true
		}
	}
	return false
}

// content returns what is in the file p, which may be listed in another
// spelling.
func (w *world) content(side Side, p string) (string, bool) {
	files := w.disks[side].files(false)
	if c, ok := files[p]; ok || w.mem[side] == nil || !w.mem[side].fold {
		return c, ok
	}
	for q, c := range files {
		if strings.EqualFold(p, q) {
			return c, true
		}
	}
	return "", false
}

func (w *world) save(side Side, p string) {
	w.n++
	data := fmt.Sprintf("%05d", w.n) // all the same size, the hard case
	if w.r.Intn(4) == 0 {
		data += strings.Repeat("x", w.r.Intn(9))
	}
	old, had := w.content(side, p)
	inPlace := w.r.Intn(2) == 0
	if err := w.disks[side].write(p, data, inPlace); err != nil {
		return
	}
	if had {
		w.gone[old] = true
	}
	w.saved[data] = true
	w.logf("user %v: save %s = %s (in place %v)", side, p, data, inPlace)
}

// act does one thing a user might do. near is a path of interest, or "".
func (w *world) act(side Side, near string) {
	d := w.disks[side]
	file := near
	if file == "" || w.r.Intn(4) == 0 {
		file = w.pick(side, false)
	}
	k := w.r.Intn(12)
	switch {
	case k < 3:
		w.save(side, w.newPath(side))
	case k < 6 && file != "":
		w.save(side, file)
	case k < 8 && file != "":
		w.lose(side, file)
		w.logf("user %v: delete %s", side, file)
		d.removeAll(file)
	case k == 8 && file != "":
		q := w.newPath(side)
		if _, ok := w.content(side, q); ok && !strings.EqualFold(file, q) && (w.mem[side] != nil || realChangeTimes(d)) {
			// Over another file.
			w.lose(side, q)
			d.removeAll(q)
		}
		err := d.rename(file, q)
		w.logf("user %v: rename %s to %s: %v", side, file, q, err)
	case k == 9:
		p := w.newPath(side)
		err := d.mkdir(p)
		w.logf("user %v: mkdir %s: %v", side, p, err)
	case k == 10:
		if p := w.pick(side, true); p != "" {
			q := w.newPath(side)
			err := d.rename(p, q)
			w.logf("user %v: rename folder %s to %s: %v", side, p, q, err)
		}
	case k == 11:
		if p := w.pick(side, true); p != "" && w.r.Intn(3) == 0 {
			w.lose(side, p)
			w.logf("user %v: delete folder %s", side, p)
			d.removeAll(p)
		}
	}
}

func (w *world) pass() {
	w.now = w.now.Add([]time.Duration{0, 1, time.Millisecond, time.Second, 5 * time.Second, time.Hour}[w.r.Intn(6)])
}

func (w *world) sync() (*Result, error) {
	res, err := w.plainSync(context.Background())
	for _, a := range res.Done {
		w.logf("sync: %v", a)
	}
	for _, p := range res.Failed {
		w.logf("sync failed: %v", p)
	}
	w.logf("sync: %v", err)
	return res, err
}

func (w *world) plainSync(ctx context.Context) (*Result, error) {
	// As Sync, but the user agrees to every deletion.
	var res *Result
	var err error
	for again := true; again; {
		var p *Plan
		if p, err = w.syncer().Plan(ctx); err != nil {
			res = &Result{}
			break
		}
		if p.marked != both && !w.remounted {
			w.fatalf("the marker of the last sync is missing: %v, state %+v", w.marks(), p.marks)
		}
		p.AllowDeletes = true
		res, err = w.syncer().Apply(ctx, p)
		if again = p.Recovery && err == nil; again {
			w.logf("sync: %v", res.Done)
		}
	}
	return res, err
}

// marks returns the markers of both sides.
func (w *world) marks() [2][]string { return [2][]string{w.disks[A].marks(), w.disks[B].marks()} }

// settle syncs until there is nothing left to do, with nobody else at work.
func (w *world) settle() {
	w.hook = nil
	for i := 0; ; i++ {
		w.now = w.now.Add(10 * time.Second)
		res, err := w.sync()
		if err == nil && len(res.Done) == 0 {
			break
		}
		if err != nil && !errors.Is(err, ErrIncomplete) {
			w.fatalf("Sync: %v", err)
		}
		if i == 8 {
			w.fatalf("does not settle: %v", err)
		}
	}
}

// check looks at the folders after settle.
func (w *world) check() {
	a, b := w.disks[A].files(false), w.disks[B].files(false)
	if !maps.Equal(a, b) {
		w.fatalf("the folders differ")
	}
	live := map[string]bool{}
	for _, c := range a {
		live[c] = true
	}
	for c := range w.saved {
		if !w.gone[c] && !live[c] {
			w.fatalf("LOST: %q", c)
		}
	}
	for i, d := range w.disks {
		for p := range d.files(true) {
			if strings.Contains(p, reserved) && !strings.HasPrefix(p, oldName) {
				w.fatalf("left over in %v: %s", Side(i), p)
			}
		}
	}
	p, err := w.syncer().Plan(context.Background())
	if err != nil || !p.Empty() {
		w.fatalf("Plan after Sync: %+v, %v", p, err)
	}
	if p.marked != both {
		w.fatalf("a marker is missing")
	}
	if _, _, m, err := w.s.st.load(); err != nil || len(m) > 0 {
		w.fatalf("moves still remembered: %v, %v", m, err)
	}
}

func eachWorld(t *testing.T, short int, fn func(t *testing.T, seed int64)) {
	eachWorldIn(t, short, 1, fn)
}

// eachWorldAtOnce is eachWorld with the worlds in parts that run at once,
// each a subtest. fn may share only what is safe for that.
func eachWorldAtOnce(t *testing.T, short int, fn func(t *testing.T, seed int64)) {
	eachWorldIn(t, short, 8, fn)
}

func eachWorldIn(t *testing.T, short, parts int, fn func(t *testing.T, seed int64)) {
	old := stateOptions
	stateOptions = &kv.Options{NoSync: true}
	defer func() { stateOptions = old }()
	if *seedFlag != 0 && *rounds == 0 {
		fn(t, *seedFlag)
		return
	}
	n := *rounds
	if n == 0 {
		n = short
		switch {
		case testing.Short():
		case runtime.GOOS == "windows":
			n *= 2 // its files take so long that five times as many can miss the 20 minutes
		default:
			n *= 5
		}
	}
	first := max(*seedFlag, 1)
	run := func(t *testing.T, from int64) {
		for i := from; i < first+int64(n); i += int64(parts) {
			if !t.Run(fmt.Sprint(i), func(t *testing.T) { fn(t, i) }) {
				return
			}
		}
	}
	if parts == 1 {
		run(t, first)
		return
	}
	// The group returns once every part has, with stateOptions still set.
	t.Run("parts", func(t *testing.T) {
		for k := range parts {
			t.Run(fmt.Sprint(k), func(t *testing.T) {
				t.Parallel()
				run(t, first+int64(k))
			})
		}
	})
}

// expected is the plain rule for files, path by path, or ok false when a
// path is a file on one side and a folder on the other, or case matters.
func expected(base, a, b map[string]string, now time.Time) (map[string]string, bool) {
	out := map[string]string{}
	paths := map[string]bool{}
	for _, m := range []map[string]string{base, a, b} {
		for p := range m {
			paths[strings.TrimSuffix(p, "/")] = true
		}
	}
	for p := range paths {
		_, ad := a[p+"/"]
		_, bd := b[p+"/"]
		_, od := base[p+"/"]
		av, af := a[p]
		bv, bf := b[p]
		ov, of := base[p]
		if (ad || bd || od) && (af || bf || of) {
			return nil, false
		}
		if ad || bd || od {
			continue
		}
		same := func(x string, xf bool, y string, yf bool) bool { return xf == yf && x == y }
		put := func(v string, f bool) {
			if f {
				out[p] = v
			}
		}
		switch {
		case same(av, af, bv, bf):
			put(av, af)
		case same(av, af, ov, of):
			put(bv, bf)
		case same(bv, bf, ov, of):
			put(av, af)
		case !af:
			put(bv, bf)
		case !bf:
			put(av, af)
		default:
			out[p] = av
			for n := 1; ; n++ {
				c := conflictName(p, now, n)
				if _, taken := a[c]; taken {
					continue
				}
				if _, taken := b[c]; taken {
					continue
				}
				if _, taken := base[c]; taken {
					continue
				}
				out[c] = bv
				break
			}
		}
	}
	return out, true
}

func onlyFiles(m map[string]string) map[string]string {
	out := map[string]string{}
	for p, c := range m {
		if !strings.HasSuffix(p, "/") {
			out[p] = c
		}
	}
	return out
}

// TestModel compares each sync with the plain rule.
func TestModel(t *testing.T) {
	eachWorld(t, 150, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		base := map[string]string{}
		checked := 0
		for range 6 {
			for range w.r.Intn(8) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			w.pass()
			want, ok := expected(base, w.disks[A].files(false), w.disks[B].files(false), w.now)
			// An edit in the very clock tick in which a sync read the
			// file is seen by the next sync that is 3 seconds later.
			w.now = w.now.Add(4 * time.Second)
			before := [2]string{show(w.disks[A].files(true)), show(w.disks[B].files(true))}
			p, err := w.syncer().Plan(context.Background())
			if err != nil {
				w.fatalf("Plan: %v", err)
			}
			if before != [2]string{show(w.disks[A].files(true)), show(w.disks[B].files(true))} {
				w.fatalf("Plan changed something")
			}
			p.AllowDeletes = true
			res, err := w.syncer().Apply(context.Background(), p)
			w.logf("sync: %v %v", res.Done, err)
			if err != nil {
				w.fatalf("Apply: %v", err)
			}
			if fmt.Sprint(res.Done) != fmt.Sprint(p.Actions) {
				w.fatalf("Apply did %v, the plan was %v", res.Done, p.Actions)
			}
			w.check()
			got := onlyFiles(w.disks[A].files(false))
			if ok {
				checked++
				if !maps.Equal(got, want) {
					w.fatalf("got\n%swant\n%s", show(got), show(want))
				}
			}
			base = w.disks[A].files(false)
		}
	})
}

// TestCaseFolding is TestModel's invariants with a side that ignores case.
func TestCaseFolding(t *testing.T) {
	eachWorld(t, 150, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.names = []string{"a", "A", "b", "B", "c"}
		w.mem[A].fold = w.r.Intn(3) != 0
		w.mem[B].fold = w.r.Intn(2) != 0 || !w.mem[A].fold
		for range 5 {
			for range w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			w.settle()
			w.checkFold()
		}
	})
}

// TestClashingFolders is about whole folders whose names differ only in
// case, where one side has room for one of them.
func TestClashingFolders(t *testing.T) {
	eachWorld(t, 150, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		w.strict = true
		w.names = []string{"a", "A", "b"}
		w.mem[B].fold = true
		for _, p := range []string{"a", "A"} {
			w.mem[A].mkdir(p)
			for range 1 + w.r.Intn(2) {
				w.save(A, p+"/"+w.names[w.r.Intn(3)])
			}
		}
		for range 6 {
			w.settle()
			w.checkFold()
			for range w.r.Intn(4) {
				w.pass()
				side := Side(w.r.Intn(2))
				if p := w.pick(side, true); p != "" && w.r.Intn(3) == 0 {
					w.lose(side, p)
					w.logf("user %v: delete folder %s", side, p)
					w.disks[side].removeAll(p)
					continue
				}
				w.act(side, "")
			}
		}
	})
}

// foldWorld is a world whose names differ in case, on disks of which each may
// ignore that.
func foldWorld(t *testing.T, seed int64) *world {
	w := newWorld(t, seed)
	w.names = []string{"a", "A", "b", "B", "c"}
	w.mem[A].fold = w.r.Intn(3) == 0
	w.mem[B].fold = w.r.Intn(3) != 0
	return w
}

// realSync is Sync itself, with its loop.
func (w *world) realSync() {
	w.syncer().opt.MaxDeletes = -1
	res, err := w.syncer().Sync(context.Background())
	w.logf("Sync: %v %v", res.Done, err)
}

// TestFoldFaults makes single operations fail while names clash.
func TestFoldFaults(t *testing.T) {
	eachWorld(t, 60, func(t *testing.T, seed int64) {
		w := foldWorld(t, seed)
		errIO := errors.New("I/O error")
		for range 6 {
			for range w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			for range 1 + w.r.Intn(3) {
				rate := 5 + w.r.Intn(60)
				w.hook = func(side Side, op string, paths ...string) error {
					if w.r.Intn(rate) == 0 {
						w.logf("fault: %s %v %v", op, side, paths)
						return errIO
					}
					return nil
				}
				w.realSync()
				w.pass()
				if w.r.Intn(2) == 0 {
					w.act(Side(w.r.Intn(2)), "")
				}
			}
			w.settle()
			w.checkFold()
		}
	})
}

// TestStuckFiles keeps files that were moved aside from being put back for
// several syncs, while the user works.
func TestStuckFiles(t *testing.T) {
	stuck := 0
	eachWorld(t, 60, func(t *testing.T, seed int64) {
		w := foldWorld(t, seed)
		w.mem[A].noSwap, w.mem[B].noSwap = true, true
		errIO := errors.New("I/O error")
		for range 5 {
			for range w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			bad, blind := false, w.r.Intn(3) == 0
			for i := range 2 + w.r.Intn(4) {
				w.hook = func(side Side, op string, paths ...string) error {
					held := strings.Contains(paths[0], "-h")
					switch {
					case i == 0 && !bad && op == "move" && w.r.Intn(3) == 0 && !held && strings.Contains(paths[1], "-h"):
						bad = true
						return nil
					case i == 0 && bad && op == "move":
						return errIO
					case i > 0 && bad && op == "move" && held:
						stuck++
						return errIO
					case i > 0 && blind && op == "lstat" && held:
						return errIO
					}
					return nil
				}
				w.realSync()
				w.pass()
				for range w.r.Intn(3) {
					w.act(Side(w.r.Intn(2)), "")
				}
			}
			w.settle()
			w.checkFold()
		}
	})
	if *seedFlag == 0 && stuck == 0 {
		t.Error("nothing was stuck")
	}
}

// TestIgnoreOnAndOff changes the ignore rules between syncs.
func TestIgnoreOnAndOff(t *testing.T) {
	eachWorld(t, 60, func(t *testing.T, seed int64) {
		w := foldWorld(t, seed)
		for range 8 {
			ig := glob.NewIgnore(nil)
			if w.r.Intn(2) == 0 {
				ig.AddLines("", w.names[w.r.Intn(5)])
			}
			w.syncer().opt.Ignore = ig
			w.logf("ignore %v", ig.Rules())
			w.settle()
			w.nothingLost()
			for range w.r.Intn(6) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
		}
		w.syncer().opt.Ignore = nil
		w.settle()
		w.checkFold()
	})
}

// checkFold is check for folders where a clash of names may stay.
func (w *world) checkFold() {
	p, err := w.syncer().Plan(context.Background())
	if err != nil {
		w.fatalf("Plan: %v", err)
	}
	clash := false
	for _, s := range p.Skipped {
		clash = clash || errors.Is(s, ErrNameClash)
	}
	if !clash {
		w.check()
		return
	}
	if w.mem[A].fold && w.mem[B].fold {
		// Only a file against a folder can clash here.
		w.logf("clash: %v", p.Skipped)
	}
	w.nothingLost()
	if !p.Empty() {
		w.fatalf("Plan after Sync: %v", p.Actions)
	}
}

// nothingLost checks that what the user saved last is on some side.
func (w *world) nothingLost() {
	w.t.Helper()
	live := map[string]bool{}
	for _, d := range w.disks {
		for _, c := range d.files(false) {
			live[c] = true
		}
	}
	for c := range w.saved {
		if !w.gone[c] && !live[c] {
			w.fatalf("LOST: %q", c)
		}
	}
}

var errCrash = errors.New("crash")

// crashAfter makes the n-th operation from now, and all after it, fail. If
// also is set, the operation itself still happens.
func (w *world) crashAfter(n int, user func(side Side, op string, paths []string)) *bool {
	crashed := new(bool)
	step := func() error {
		if *crashed {
			return errCrash
		}
		if n--; n < 0 {
			*crashed = true
			return errCrash
		}
		return nil
	}
	w.hook = func(side Side, op string, paths ...string) error {
		if err := step(); err != nil {
			return err
		}
		if user != nil {
			user(side, op, paths)
		}
		return nil
	}
	w.syncer().beforeCommit = step
	return crashed
}

// TestCrash cuts the power at a random step of a sync, over and over.
func TestCrash(t *testing.T) { testCrash(t, false) }

// TestCrashWithEdits does that while the user goes on working.
func TestCrashWithEdits(t *testing.T) { testCrash(t, true) }

func testCrash(t *testing.T, edits bool) {
	crashes := 0
	eachWorld(t, 100, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		if w.r.Intn(4) == 0 {
			w.names = []string{"a", "A", "b", "B", "c"}
			w.mem[A].fold, w.mem[B].fold = true, true
		}
		for range 5 {
			for range w.r.Intn(8) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			for range 1 + w.r.Intn(3) {
				w.pass()
				var user func(Side, string, []string)
				if edits {
					user = w.meddle
				}
				crashed := w.crashAfter(w.r.Intn(1+w.r.Intn(250)), user)
				if w.r.Intn(5) == 0 {
					w.mem[w.r.Intn(2)].free = int64(w.r.Intn(30))
				}
				w.sync()
				w.mem[A].free, w.mem[B].free = -1, -1
				w.hook = nil
				if !*crashed {
					w.s.beforeCommit = nil
					continue
				}
				crashes++
				w.s.Close()
				w.s = nil
				if w.r.Intn(3) > 0 {
					w.logf("power cut")
					for _, d := range w.mem {
						d.powerCut(w.r)
					}
				} else {
					w.logf("killed")
				}
			}
			w.settle()
			w.checkFold()
		}
	})
	if *seedFlag == 0 && crashes == 0 {
		t.Error("no crash happened")
	}
}

// meddle lets the user act right before an operation, often on the file it
// is about.
func (w *world) meddle(side Side, op string, paths []string) {
	if w.r.Intn(12) != 0 {
		return
	}
	near := paths[w.r.Intn(len(paths))]
	if i := strings.Index(near, reserved); i >= 0 || near == "" {
		near = w.near
	} else {
		w.near = near
	}
	if w.r.Intn(4) == 0 {
		side = side.other()
	}
	if w.r.Intn(3) == 0 {
		w.pass()
	}
	w.logf("(before %s %v %v)", op, side, paths)
	w.act(side, near)
}

// TestEdits lets the user work while syncs run.
func TestEdits(t *testing.T) {
	eachWorld(t, 150, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		for range 5 {
			for range w.r.Intn(8) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			for range 1 + w.r.Intn(2) {
				w.hook = func(side Side, op string, paths ...string) error {
					w.meddle(side, op, paths)
					return nil
				}
				w.sync()
			}
			w.settle()
			w.checkFold()
		}
	})
}

// TestFaults makes single operations fail.
func TestFaults(t *testing.T) {
	eachWorld(t, 100, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		errIO := errors.New("I/O error")
		for range 5 {
			for range w.r.Intn(8) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			rate := 5 + w.r.Intn(100)
			w.hook = func(side Side, op string, paths ...string) error {
				if w.r.Intn(rate) == 0 {
					w.logf("fault: %s %v %v", op, side, paths)
					return errIO
				}
				return nil
			}
			w.sync()
			w.settle()
			w.checkFold()
		}
	})
}

// TestDiskFull runs out of space.
func TestDiskFull(t *testing.T) {
	eachWorld(t, 50, func(t *testing.T, seed int64) {
		w := newWorld(t, seed)
		for range 4 {
			for range 3 + w.r.Intn(8) {
				w.pass()
				w.act(Side(w.r.Intn(2)), "")
			}
			d := w.mem[w.r.Intn(2)]
			d.free = int64(w.r.Intn(30))
			if _, err := w.sync(); err != nil && !errors.Is(err, ErrDiskFull) {
				w.fatalf("Sync: %v", err)
			}
			d.free = -1
			w.settle()
			w.check()
		}
	})
}
