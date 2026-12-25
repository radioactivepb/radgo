package filesync

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/text/glob"
)

var ctx = context.Background()

// pair is two real folders and their Syncer.
type pair struct {
	t     *testing.T
	dir   string
	a, b  realDisk
	s     *Syncer
	clock time.Duration // added to the real time
}

func newPair(t *testing.T, opt *Options) *pair {
	t.Helper()
	dir := tempDir(t)
	p := &pair{t: t, dir: dir, a: realDisk{dir: filepath.Join(dir, "a")}, b: realDisk{dir: filepath.Join(dir, "b")}}
	for _, d := range []realDisk{p.a, p.b} {
		if err := os.Mkdir(d.dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p.open(opt)
	t.Cleanup(func() { p.s.Close() })
	return p
}

func (p *pair) folder(d realDisk) Folder {
	f, err := Dir(d.dir, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	return f
}

func (p *pair) open(opt *Options) {
	p.t.Helper()
	s, err := New(p.folder(p.a), p.folder(p.b), filepath.Join(p.dir, "state"), opt)
	if err != nil {
		p.t.Fatal(err)
	}
	s.now = func() time.Time { return time.Now().Add(p.clock) }
	p.s = s
}

func (p *pair) write(d realDisk, files ...string) {
	p.t.Helper()
	for _, f := range files {
		name, data, _ := strings.Cut(f, "=")
		if err := os.MkdirAll(filepath.Dir(d.p(name)), 0o755); err != nil {
			p.t.Fatal(err)
		}
		if err := d.write(name, data, false); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *pair) sync() *Result {
	p.t.Helper()
	r, err := p.s.Sync(ctx)
	if err != nil {
		p.t.Fatalf("Sync: %v", err)
	}
	return r
}

// syncFor syncs each day for some days.
func (p *pair) syncFor(days int) {
	p.t.Helper()
	for range days {
		p.clock += 24 * time.Hour
		p.sync()
	}
}

func (p *pair) want(d realDisk, files ...string) {
	p.t.Helper()
	want := map[string]string{}
	for _, f := range files {
		name, data, _ := strings.Cut(f, "=")
		want[name] = data
		for x := dirOf(name); x != ""; x = dirOf(x) {
			want[x+"/"] = ""
		}
	}
	if got := d.files(false); !reflect.DeepEqual(got, want) {
		p.t.Errorf("%s holds\n%swant\n%s", filepath.Base(d.dir), show(got), show(want))
	}
}

func (p *pair) wantBoth(files ...string) {
	p.t.Helper()
	p.want(p.a, files...)
	p.want(p.b, files...)
}

func (p *pair) actions() []string {
	p.t.Helper()
	pl, err := p.s.Plan(ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, a := range pl.Actions {
		out = append(out, a.String())
	}
	return out
}

func has(ps []Problem, side Side, path string, err error) bool {
	for _, p := range ps {
		if p.Side == side && p.Path == path && errors.Is(p, err) {
			return true
		}
	}
	return false
}

func TestSync(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "a.txt=1", "sub/b.txt=2", "same=x")
	p.write(p.b, "c.txt=3", "same=x")
	want := []string{"mkdir B sub", "copy B a.txt", "copy A c.txt", "copy B sub/b.txt"}
	if got := p.actions(); !reflect.DeepEqual(got, want) {
		t.Errorf("plan is %q, want %q", got, want)
	}
	r := p.sync()
	if len(r.Done) != 4 || r.Bytes != 3 {
		t.Errorf("Result = %+v", r)
	}
	p.wantBoth("a.txt=1", "sub/b.txt=2", "c.txt=3", "same=x")

	p.write(p.a, "a.txt=1a")
	p.write(p.b, "sub/b.txt=2b")
	p.a.removeAll("c.txt")
	p.sync()
	p.wantBoth("a.txt=1a", "sub/b.txt=2b", "same=x")

	// An edit beats a deletion; two edits are both kept, and A's keeps the
	// name.
	p.write(p.a, "a.txt=A", "sub/b.txt=new")
	p.write(p.b, "a.txt=B")
	p.b.removeAll("sub")
	p.sync()
	c := "a (conflict " + time.Now().Format("2006-01-02") + ").txt"
	p.wantBoth("a.txt=A", c+"=B", "sub/b.txt=new", "same=x")
	if got := p.actions(); got != nil {
		t.Errorf("still to do: %q", got)
	}
}

func TestTimesAndModes(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "tool=1")
	old := time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC) // FAT has only even seconds
	os.Chtimes(p.a.p("x"), old, old)
	os.Chmod(p.a.p("tool"), 0o700)
	p.sync()
	fi, err := os.Stat(p.b.p("x"))
	if err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("time is %v, %v", fi.ModTime(), err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	mode := func(path string) fs.FileMode {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode()
	}
	if mode(p.a.p("tool")) != 0o700 {
		t.Skip("no permissions here")
	}
	if m := mode(p.b.p("tool")); m != 0o700 {
		t.Errorf("mode of a new file is %v", m)
	}
	// A replaced file keeps the mode it has on its side.
	os.Chmod(p.b.p("x"), 0o640)
	if mode(p.b.p("x")) != 0o640 {
		t.Skip("no permissions here")
	}
	p.write(p.a, "x=2")
	p.sync()
	p.wantBoth("x=2", "tool=1")
	if m := mode(p.b.p("x")); m != 0o640 {
		t.Errorf("mode of a replaced file is %v", m)
	}
}

// TestDeleteStop checks both stops and what passes them.
func TestDeleteStop(t *testing.T) {
	names := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("f%03d=%d", i, i))
		}
		return
	}
	stop := func(p *pair) *DeleteError {
		t.Helper()
		before := p.b.files(true)
		_, err := p.s.Sync(ctx)
		var d *DeleteError
		if err != nil && (!errors.As(err, &d) || !errors.Is(err, ErrTooManyDeletes)) {
			t.Fatal(err)
		}
		if d != nil && !reflect.DeepEqual(before, p.b.files(true)) {
			t.Error("a stopped sync changed something")
		}
		return d
	}
	p := newPair(t, nil)
	p.write(p.a, names(40)...)
	p.sync()
	for i := range 11 {
		p.a.removeAll(fmt.Sprintf("f%03d", i))
	}
	want := &DeleteError{Side: B, Deletes: 11, Known: 40, Limit: 10}
	if d := stop(p); !reflect.DeepEqual(d, want) {
		t.Fatalf("got %+v", d)
	}
	pl, err := p.s.Plan(ctx)
	if err != nil || pl.Stop == nil || pl.Deletes != [2]int{0, 11} {
		t.Fatalf("Plan: %+v, %v", pl, err)
	}
	pl.AllowDeletes = true
	if _, err := p.s.Apply(ctx, pl); err != nil {
		t.Fatal(err)
	}
	p.wantBoth(names(40)[11:]...)
	for i := 11; i < 21; i++ {
		p.a.removeAll(fmt.Sprintf("f%03d", i))
	}
	if d := stop(p); d != nil {
		t.Fatalf("10 deletions: %v", d)
	}

	// Moving files is not deleting them.
	p.a.mkdir("sub")
	for i := 21; i < 40; i++ {
		os.Rename(p.a.p(fmt.Sprintf("f%03d", i)), p.a.p(fmt.Sprintf("sub/f%03d", i)))
	}
	if d := stop(p); d != nil {
		t.Fatalf("moves: %v", d)
	}
	if n := len(p.b.files(false)); n != 20 {
		t.Errorf("%d files and folders", n)
	}

	// An empty folder stops a sync whatever the limit is.
	p.s.Close()
	p.open(&Options{MaxDeletes: -1})
	p.a.removeAll("sub")
	want = &DeleteError{Side: B, Emptied: true, Deletes: 19, Known: 19}
	if d := stop(p); !reflect.DeepEqual(d, want) {
		t.Fatalf("got %+v", d)
	}
	pl, _ = p.s.Plan(ctx)
	pl.AllowDeletes = true
	if _, err := p.s.Apply(ctx, pl); err != nil {
		t.Fatal(err)
	}
	p.wantBoth()
}

func TestDeleteLimit(t *testing.T) {
	for _, c := range []struct{ known, opt, deletes, limit int }{
		{5, 0, 10, 10}, {5, 0, 11, 10}, {500, 0, 50, 50}, {500, 0, 51, 50},
		{5000, 0, 100, 100}, {5000, 0, 101, 100}, {5000, 3, 3, 3}, {5000, 3, 4, 3}, {10, -1, 5000, 0},
	} {
		files := map[string]*record{"dir": {kind: kindDir}}
		for i := range c.known {
			files[fmt.Sprint(i)] = &record{kind: kindFile}
		}
		pl := &planner{run: &run{s: &Syncer{opt: Options{MaxDeletes: c.opt}}}, deletes: [2]int{0, c.deletes}}
		pl.sides = [2]*scanned{{files: 1}, {files: 1}}
		pl.same = [2]int{1, 1}
		d, _, _ := pl.stop(files)
		if over := c.limit > 0 && c.deletes > c.limit; over != (d != nil) || over && (d.Limit != c.limit || d.Side != B) {
			t.Errorf("%+v: %v", c, d)
		}
	}
}

func TestMissingFolder(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1")
	p.sync()
	os.Rename(p.a.dir, p.a.dir+"2")
	if _, err := p.s.Sync(ctx); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Sync: %v", err)
	}
	p.want(p.b, "x=1")
	if _, err := os.Stat(p.a.dir); err == nil {
		t.Error("the missing folder was made")
	}
}

func TestStalePlan(t *testing.T) {
	p, q := newPair(t, nil), newPair(t, nil)
	p.write(p.a, "x=1")
	p1, _ := p.s.Plan(ctx)
	p2, _ := p.s.Plan(ctx)
	if _, err := q.s.Apply(ctx, p1); !errors.Is(err, ErrStalePlan) {
		t.Errorf("another Syncer: %v", err)
	}
	if _, err := p.s.Apply(ctx, p1); err != nil {
		t.Error(err)
	}
	for _, old := range []*Plan{p1, p2, nil, {}} {
		if _, err := p.s.Apply(ctx, old); !errors.Is(err, ErrStalePlan) {
			t.Errorf("old plan: %v", err)
		}
	}
	// Another folder at the same path.
	p.write(p.a, "y=1")
	p3, _ := p.s.Plan(ctx)
	os.Rename(p.b.dir, p.b.dir+"2")
	os.Mkdir(p.b.dir, 0o755)
	if _, err := p.s.Apply(ctx, p3); !errors.Is(err, ErrStalePlan) {
		t.Errorf("folder replaced: %v", err)
	}
}

// TestPlanIsAPromise changes every kind of path between Plan and Apply.
func TestPlanIsAPromise(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "del=1", "rep=1", "keep=1")
	p.sync()
	p.a.removeAll("del")
	p.write(p.a, "rep=2 from a", "new=5", "src=6")
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.write(p.b, "del=edited", "rep=edited", "new=also here")
	p.write(p.a, "src=edited")
	p.a.removeAll("keep")
	r, err := p.s.Apply(ctx, pl)
	if !errors.Is(err, ErrIncomplete) || len(r.Done) != 0 {
		t.Errorf("Apply: %+v, %v", r, err)
	}
	for side, path := range map[string]Side{"del": B, "rep": B, "new": B, "src": B} {
		if !has(r.Failed, path, side, ErrChanged) {
			t.Errorf("%s is not in %v", side, r.Failed)
		}
	}
	p.want(p.b, "del=edited", "rep=edited", "new=also here", "keep=1")
	p.want(p.a, "rep=2 from a", "new=5", "src=edited")
	p.sync()
	day := time.Now().Format("2006-01-02")
	p.wantBoth("del=edited", "rep=2 from a", "rep (conflict "+day+")=edited", "new=5", "new (conflict "+day+")=also here", "src=edited")
}

func TestIgnore(t *testing.T) {
	ig := glob.NewIgnore(nil)
	ig.AddLines("", "*.tmp", "cache/")
	p := newPair(t, &Options{Ignore: ig})
	p.write(p.a, "a=1", "x.tmp=1", "cache/y=1", "d/z=1", "d/z.tmp=1")
	p.write(p.b, "cache=a file")
	p.sync()
	p.want(p.b, "a=1", "d/z=1", "cache=a file")

	// A deleted folder with ignored files in it stays, and does not come
	// back.
	p.b.removeAll("d")
	r := p.sync()
	if !has(r.Skipped, A, "d", ErrNotEmpty) {
		t.Errorf("skipped: %v", r.Skipped)
	}
	p.want(p.a, "a=1", "x.tmp=1", "cache/y=1", "d/z.tmp=1")
	p.sync()
	p.want(p.b, "a=1", "cache=a file")

	// A file that is ignored from now on is neither deleted nor synced.
	p.s.Close()
	ig.AddLines("", "/a")
	p.a.removeAll("a")
	p.open(&Options{Ignore: ig})
	p.sync()
	p.want(p.b, "a=1", "cache=a file")
}

// symlink skips the test where links cannot be made, such as on a FAT drive.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		testutil.SkipIfSymlinkPrivilege(t, err)
		t.Fatal(err)
	}
}

func TestLinks(t *testing.T) {
	p := newPair(t, nil)
	out := filepath.Join(p.dir, "outside")
	os.Mkdir(out, 0o755)
	os.WriteFile(filepath.Join(out, "f"), []byte("mine"), 0o644)
	p.write(p.a, "f=1", "d/g=1", "h=1")
	p.sync()
	// Files and folders that turned into links are not deleted ones.
	p.a.removeAll("f")
	p.a.removeAll("d")
	symlink(t, filepath.Join(out, "f"), p.a.p("f"))
	symlink(t, out, p.a.p("d"))
	symlink(t, "nowhere", p.a.p("dangling"))
	r := p.sync()
	for _, l := range []string{"f", "d", "dangling"} {
		if !has(r.Skipped, A, l, ErrLink) {
			t.Errorf("%s is not in %v", l, r.Skipped)
		}
	}
	p.want(p.b, "f=1", "d/g=1", "h=1")
	// Nor are they written through.
	p.write(p.b, "f=2", "d/g=2", "d/new=2")
	p.sync()
	if got := (realDisk{dir: out}).files(true); !reflect.DeepEqual(got, map[string]string{"f": "mine"}) {
		t.Errorf("outside: %v", got)
	}
}

// TestLinkSwappedIn puts a link in the place of a folder in the middle of a
// sync.
func TestLinkSwappedIn(t *testing.T) {
	for _, op := range []string{"create", "write", "move", "swap", "syncdir"} {
		t.Run(op, func(t *testing.T) {
			p := newPair(t, nil)
			out := filepath.Join(p.dir, "outside")
			os.Mkdir(out, 0o755)
			os.WriteFile(filepath.Join(out, "x"), []byte("old"), 0o644)
			symlink(t, out, filepath.Join(p.dir, "probe"))
			p.write(p.a, "d/x=old", "d/y=old")
			p.sync()
			p.write(p.a, "d/x=new", "d/z=new")
			p.a.removeAll("d/y")
			done := false
			p.s.wrap = func(side Side, tr tree) tree {
				return hookTree{tr, func(o string, paths ...string) error {
					if o == op && side == B && !done && strings.HasPrefix(paths[0], "d") {
						done = true
						os.Rename(p.b.p("d"), p.b.p("moved"))
						os.Symlink(out, p.b.p("d"))
					}
					return nil
				}}
			}
			_, err := p.s.Sync(ctx)
			if !done {
				t.Skip("not reached here")
			}
			if err != nil && !errors.Is(err, ErrIncomplete) {
				t.Errorf("Sync: %v", err)
			}
			if got := (realDisk{dir: out}).files(true); !reflect.DeepEqual(got, map[string]string{"x": "old"}) {
				t.Errorf("outside: %v", got)
			}
		})
	}
}

func TestOldVersions(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "d/y=1", "z=1")
	p.sync()
	p.write(p.a, "x=2")
	p.a.removeAll("d")
	p.sync()
	dirs := matches(t, p.b.dir, oldName, "*")
	if len(dirs) != 1 {
		t.Fatalf("old versions in %v", dirs)
	}
	old := realDisk{dir: dirs[0]}
	if got := old.files(true); !reflect.DeepEqual(got, map[string]string{"x": "1", "d/": "", "d/y": "1"}) {
		t.Errorf("old versions: %v", got)
	}

	p.syncFor(29)
	if len(old.files(true)) != 3 {
		t.Error("cleaned up too early")
	}

	// Things that are not ours stay: a user's file, one of ours that was
	// edited, a folder that is a link now, and folders of other names.
	os.WriteFile(old.p("d/mine"), []byte("mine"), 0o644)
	os.WriteFile(old.p("x"), []byte("edited"), 0o644)
	other := realDisk{dir: filepath.Join(p.b.dir, oldName, "notes")}
	os.Mkdir(other.dir, 0o755)
	os.WriteFile(other.p("n"), []byte("mine"), 0o644)
	p.syncFor(2)
	if got := old.files(true); !reflect.DeepEqual(got, map[string]string{"x": "edited", "d/": "", "d/mine": "mine"}) {
		t.Errorf("after the clean-up: %v", got)
	}
	if len(other.files(true)) != 1 {
		t.Error("the user's own folder is gone")
	}
	p.syncFor(59)
	if got := old.files(true); len(got) != 3 {
		t.Errorf("after another clean-up: %v", got)
	}

	// Without anything else in it, the folder goes too.
	q := newPair(t, nil)
	q.write(q.a, "x=1", "z=1")
	q.sync()
	q.a.removeAll("x")
	q.sync()
	q.syncFor(31)
	if _, err := os.Lstat(q.b.p(oldName)); err == nil {
		t.Error("empty folder of old versions stays")
	}
}

func TestOldVersionsLink(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "d/x=1", "z=1")
	p.sync()
	p.a.removeAll("d")
	p.sync()
	dirs := matches(t, p.b.dir, oldName, "*")
	// The folder d moves out, and a link leads to it.
	out := filepath.Join(p.dir, "outside")
	if err := os.Rename(filepath.Join(dirs[0], "d"), out); err != nil {
		t.Fatal(err)
	}
	symlink(t, out, filepath.Join(dirs[0], "d"))
	p.syncFor(31)
	if got := (realDisk{dir: out}).files(true); got["x"] != "1" {
		t.Errorf("outside: %v", got)
	}
}

func TestOldPath(t *testing.T) {
	for p, want := range map[string]bool{
		".filesync-old/2026-12-22 15.04.05/x":     true,
		".filesync-old/2026-12-22 15.04.05 2/a/x": true,
		".filesync-old/2026-13-22 15.04.05/x":     false,
		".filesync-old/notes/x":                   false,
		".filesync-old/x":                         false,
		"2026-12-22 15.04.05/x":                   false,
		"":                                        false,
	} {
		if oldPath(p) != want {
			t.Errorf("oldPath(%q) = %v", p, !want)
		}
	}
}

func TestDontKeepOld(t *testing.T) {
	p := newPair(t, &Options{KeepOld: -1})
	p.write(p.a, "x=1", "y=1", "z=1")
	p.sync()
	p.write(p.a, "x=2")
	p.a.removeAll("y")
	p.sync()
	p.wantBoth("x=2", "z=1")
	if len(p.b.files(true)) != 2 {
		t.Errorf("left over: %v", p.b.files(true))
	}
}

// TestCrossDevice has the folder of old versions on another file system.
func TestCrossDevice(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "d/x=old", "z=1")
	p.sync()
	p.a.removeAll("d/x")
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if op == "move" && dirOf(paths[0]) != dirOf(paths[1]) {
				return errCrossDevice
			}
			return nil
		}}
	}
	p.sync()
	m := matches(t, p.b.dir, oldName, "*", "d", "x")
	if len(m) != 1 {
		t.Errorf("old version: %v, %v", m, p.b.files(true))
	}
	if len(p.b.files(false)) != 2 {
		t.Errorf("left: %v", p.b.files(true))
	}
}

func TestStateFile(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "y=1")
	p.sync()
	state := filepath.Join(p.dir, "state")
	fa, fb := p.folder(p.a), p.folder(p.b)
	if _, err := New(fa, fb, state, nil); !errors.Is(err, kv.ErrLocked) {
		t.Errorf("open twice: %v", err)
	}
	p.s.Close()
	if err := p.s.Close(); !errors.Is(err, ErrClosed) {
		t.Errorf("Close: %v", err)
	}
	if _, err := p.s.Sync(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("Sync after Close: %v", err)
	}
	c := realDisk{dir: filepath.Join(p.dir, "c")}
	os.Mkdir(c.dir, 0o755)
	if _, err := New(fa, p.folder(c), state, nil); !errors.Is(err, ErrOtherPair) {
		t.Errorf("another folder: %v", err)
	}
	if _, err := New(fb, fa, state, nil); !errors.Is(err, ErrOtherPair) {
		t.Errorf("swapped: %v", err)
	}
	os.WriteFile(filepath.Join(p.dir, "bad"), []byte(strings.Repeat("no database", 2000)), 0o644)
	if _, err := New(fa, fb, filepath.Join(p.dir, "bad"), nil); !errors.Is(err, ErrState) {
		t.Errorf("damaged: %v", err)
	}
	// Without the state nothing is deleted, and nothing is lost.
	os.Remove(state)
	p.a.removeAll("x")
	p.write(p.b, "y=2")
	p.open(nil)
	p.sync()
	p.wantBoth("x=1", "y=1", "y (conflict "+time.Now().Format("2006-01-02")+")=2")
}

func TestFolderID(t *testing.T) {
	dir := tempDir(t)
	a, b, c := realDisk{dir: filepath.Join(dir, "a")}, realDisk{dir: filepath.Join(dir, "b")}, realDisk{dir: filepath.Join(dir, "c")}
	os.Mkdir(a.dir, 0o755)
	os.Mkdir(b.dir, 0o755)
	open := func(d realDisk) *Syncer {
		fa, err := Dir(a.dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		fb, err := Dir(d.dir, &DirOptions{ID: "stick"})
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(fa, fb, filepath.Join(dir, "state"), nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	open(b).Close()
	os.Rename(b.dir, c.dir)
	open(c).Close()
}

func TestOverlap(t *testing.T) {
	dir := tempDir(t)
	sub := filepath.Join(dir, "a", "sub")
	os.MkdirAll(sub, 0o755)
	os.Mkdir(filepath.Join(dir, "ab"), 0o755)
	mk := func(p string) Folder {
		f, err := Dir(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	a, b := mk(filepath.Join(dir, "a")), mk(filepath.Join(dir, "ab"))
	state := filepath.Join(dir, "state")
	for i, c := range []struct {
		a, b  Folder
		state string
	}{
		{a, a, state}, {a, mk(sub), state}, {mk(sub), a, state},
		{a, b, filepath.Join(sub, "state")}, {b, a, filepath.Join(sub, "state")},
	} {
		if _, err := New(c.a, c.b, c.state, nil); !errors.Is(err, ErrOverlap) {
			t.Errorf("%d: %v", i, err)
		}
	}
	s, err := New(a, b, state, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Dir(filepath.Join(dir, "none"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing folder: %v", err)
	}
	if _, err := Dir(state, nil); err == nil {
		t.Error("a file is no folder")
	}
}

func TestNames(t *testing.T) {
	for _, n := range []string{"a", ".a", "a.b", "é", "console", "com", "com10", "COM", "a b", "aux1"} {
		if err := windowsName(n); err != nil {
			t.Error(err)
		}
	}
	for _, n := range []string{"a:b", "a.", "a ", "con", "CON.txt", "nul .x", "com1", "LPT9.a.b", "lpt²", "a\\b", "a\x01", "a?", "conin$"} {
		if err := windowsName(n); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", n, err)
		}
	}
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"a.txt", 1, "a (conflict 2026-12-22).txt"},
		{"d.e/a", 1, "d.e/a (conflict 2026-12-22)"},
		{"d/.profile", 2, "d/.profile (conflict 2026-12-22 2)"},
		{"a.tar.gz", 1, "a.tar (conflict 2026-12-22).gz"},
		{strings.Repeat("é", 127), 1, strings.Repeat("é", 116) + " (conflict 2026-12-22)"},
	} {
		got := conflictName(c.in, now, c.n)
		if got != c.want || len(got[strings.LastIndexByte(got, '/')+1:]) > maxName {
			t.Errorf("conflictName(%q) = %q", c.in, got)
		}
	}
}

// refuseTree is a side that cannot hold some names.
type refuseTree struct{ tree }

func (refuseTree) checkName(n string) error { return windowsName(n) }

func TestNamesRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("such names cannot be made here")
	}
	p := newPair(t, nil)
	p.s.wrap = func(side Side, tr tree) tree {
		if side == B {
			return refuseTree{tr}
		}
		return tr
	}
	if err := os.WriteFile(p.a.p("a:b"), nil, 0o644); err != nil {
		t.Skip(err)
	}
	p.write(p.a, "a:b=1", "con/x=1", "ok=1")
	for range 2 {
		r := p.sync()
		if !has(r.Skipped, A, "a:b", ErrName) || !has(r.Skipped, A, "con", ErrName) {
			t.Errorf("skipped: %v", r.Skipped)
		}
		p.want(p.b, "ok=1")
		p.want(p.a, "a:b=1", "con/x=1", "ok=1")
	}
}

func TestLimits(t *testing.T) {
	p := newPair(t, &Options{MaxEntries: 3})
	p.write(p.a, "a=1", "b=1", "c=1")
	p.sync()
	p.write(p.a, "d=1")
	if _, err := p.s.Sync(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("4 files: %v", err)
	}
}

func TestChecksum(t *testing.T) {
	for _, sum := range []bool{false, true} {
		p := newPair(t, &Options{Checksum: sum})
		p.write(p.a, "x=1111")
		old := time.Now().Add(-time.Hour)
		os.Chtimes(p.a.p("x"), old, old)
		// With no change time to give it away.
		p.s.wrap = func(_ Side, tr tree) tree { return noCtime{tr} }
		p.sync()
		os.WriteFile(p.a.p("x"), []byte("2222"), 0o644)
		os.Chtimes(p.a.p("x"), old, old)
		p.sync()
		if want := map[bool]string{false: "x=1111", true: "x=2222"}[sum]; true {
			p.want(p.b, want)
		}
	}
}

type noCtime struct{ tree }

func (t noCtime) list(p string) ([]node, error) {
	l, err := t.tree.list(p)
	for i := range l {
		l[i].ctime = 0
	}
	return l, err
}
func (t noCtime) lstat(p string) (node, error) {
	n, err := t.tree.lstat(p)
	n.ctime = 0
	return n, err
}
func (t noCtime) open(p string, want node) (source, error) {
	n, err := t.tree.lstat(p)
	if err != nil {
		return nil, err
	}
	if want.ctime = n.ctime; !want.sameStamp(n) {
		return nil, ErrChanged
	}
	return t.tree.open(p, n)
}

func TestCancel(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "a=1", "b=1", "c=1")
	c, cancel := context.WithCancel(ctx)
	p.s.opt.OnProgress = func(pr Progress) {
		if pr.Stage == Applying && pr.Done == 1 {
			cancel()
		}
	}
	r, err := p.s.Sync(c)
	if !errors.Is(err, context.Canceled) || len(r.Done) != 1 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if _, err := p.s.Plan(c); !errors.Is(err, context.Canceled) {
		t.Errorf("Plan: %v", err)
	}
	p.want(p.b, "a=1")
	if len(p.b.files(true)) != 1 {
		t.Errorf("left over: %v", p.b.files(true))
	}
	p.s.opt.OnProgress = nil
	p.sync()
	p.wantBoth("a=1", "b=1", "c=1")
}

func TestProgress(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "a=123", "d/b=4567")
	var last Progress
	stages := map[Stage]bool{}
	p.s.opt.OnProgress = func(pr Progress) { last = pr; stages[pr.Stage] = true }
	p.sync()
	if last.Done != 3 || last.Total != 3 || last.Bytes != 7 || last.TotalBytes != 7 || !stages[Scanning] {
		t.Errorf("last: %+v, stages %v", last, stages)
	}
}

// TestFailedCopyKeepsOriginal: a moved file is not deleted under its old
// name while the new one has not arrived.
func TestFailedCopyKeepsOriginal(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=precious", "y=1")
	p.sync()
	p.a.rename("x", "z")
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if op == "create" && side == B && strings.Contains(paths[0], "-t") {
				return errors.New("no")
			}
			return nil
		}}
	}
	if _, err := p.s.Sync(ctx); !errors.Is(err, ErrIncomplete) {
		t.Errorf("Sync: %v", err)
	}
	p.want(p.b, "x=precious", "y=1")
	p.s.wrap = nil
	p.sync()
	p.wantBoth("z=precious", "y=1")
}

// TestUnreadable: what cannot be listed is not deleted.
func TestUnreadable(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "d/x=1", "d/e/y=1", "z=1")
	p.sync()
	// Deleted, it seems, but A cannot say so for sure.
	p.write(p.a, "gone=1")
	p.sync()
	p.a.removeAll("gone")
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if side == A && (op == "list" && paths[0] == "d" || op == "lstat" && paths[0] == "gone") {
				return fs.ErrPermission
			}
			return nil
		}}
	}
	r, err := p.s.Sync(ctx)
	if !errors.Is(err, ErrIncomplete) || !has(r.Failed, A, "d", fs.ErrPermission) || !has(r.Failed, B, "gone", fs.ErrPermission) {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	p.want(p.b, "d/x=1", "d/e/y=1", "z=1", "gone=1")
	p.s.wrap = nil
	p.sync()
	p.wantBoth("d/x=1", "d/e/y=1", "z=1")
}

func TestLeftovers(t *testing.T) {
	p := newPair(t, nil)
	pre := reserved + p.s.st.pair + "-"
	// An unfinished copy, a file moved aside that no journal knows, and
	// files of another pair.
	p.write(p.b, "d/"+pre+"t1-1=half", "d/"+pre+"h1-1=user data", "d/.filesync-0123456789ab-h1-1=other")
	pl, err := p.s.Plan(ctx)
	if err != nil || !pl.Recovery || len(pl.Actions) != 1 || pl.Actions[0].Op != Restore {
		t.Fatalf("Plan: %+v, %v", pl, err)
	}
	r := p.sync()
	name := "d/recovered (conflict " + time.Now().Format("2006-01-02") + ")"
	p.wantBoth(name + "=user data")
	if !has(r.Skipped, B, "d/.filesync-0123456789ab-h1-1", ErrLeftover) {
		t.Errorf("skipped: %v", r.Skipped)
	}
	all := p.b.files(true)
	if len(all) != 3 || all["d/.filesync-0123456789ab-h1-1"] != "other" {
		t.Errorf("B: %v", all)
	}
}

// pausedFolder is a local folder whose process stops just before the n-th
// change to a tree, says so, and waits to be killed there.
type pausedFolder struct {
	*localFolder
	left *atomic.Int32
}

func (f pausedFolder) open() (tree, error) {
	t, err := f.localFolder.open()
	return pausedTree{t, f.left}, err
}

type pausedTree struct {
	tree
	left *atomic.Int32
}

func (t pausedTree) hold() {
	if t.left.Add(-1) == 0 {
		fmt.Println("held")
		time.Sleep(time.Hour)
	}
}

func (t pausedTree) create(p string, perm fs.FileMode, exact bool) (sink, error) {
	t.hold()
	return t.tree.create(p, perm, exact)
}
func (t pausedTree) move(from, to string) error { t.hold(); return t.tree.move(from, to) }
func (t pausedTree) swap(a, b string) error     { t.hold(); return t.tree.swap(a, b) }
func (t pausedTree) remove(p string) error      { t.hold(); return t.tree.remove(p) }
func (t pausedTree) rmdir(p string) error       { t.hold(); return t.tree.rmdir(p) }
func (t pausedTree) mkdir(p string, perm fs.FileMode) error {
	t.hold()
	return t.tree.mkdir(p, perm)
}

// TestKill kills a process in the middle of a sync, many times.
func TestKill(t *testing.T) {
	if dir := os.Getenv("FILESYNC_KILL"); dir != "" {
		killChild(t, dir)
		return
	}
	if testing.Short() {
		t.Skip("slow")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	w := newRealWorld(t, 1)
	dir := filepath.Dir(w.disks[A].(realDisk).dir)
	killed := 0
	for i := range 25 {
		for range 12 {
			w.act(Side(w.r.Intn(2)), "")
		}
		// Every other time the sync stops at a chosen change and is killed
		// there, however fast the disk is. The other times it is killed
		// when the clock says, which also lands inside a write.
		hold := 0
		if i%2 == 0 {
			hold = 1 + w.r.Intn(6)
		}
		cmd := exec.Command(exe, "-test.run=^TestKill$")
		cmd.Env = append(os.Environ(), "FILESYNC_KILL="+dir, fmt.Sprint("FILESYNC_HOLD=", hold))
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(out)
		lines.Scan() // it has started
		if hold == 0 {
			time.Sleep(time.Duration(w.r.Intn(4000)) * time.Microsecond)
		} else {
			// Until it holds still, or ends with fewer changes.
			for lines.Scan() && lines.Text() != "held" {
			}
		}
		cmd.Process.Kill()
		if cmd.Wait() != nil {
			killed++
		}
		if i%3 == 2 {
			w.settle()
			w.check()
			w.s.Close()
			w.s = nil
		}
	}
	if killed == 0 {
		t.Error("nothing was killed")
	}
}

func killChild(t *testing.T, dir string) {
	var f [2]Folder
	for i, n := range []string{"A", "B"} {
		var err error
		if f[i], err = Dir(filepath.Join(dir, n), nil); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := strconv.Atoi(os.Getenv("FILESYNC_HOLD")); n > 0 {
		left := new(atomic.Int32)
		left.Store(int32(n))
		for i := range f {
			f[i] = pausedFolder{f[i].(*localFolder), left}
		}
	}
	s, err := New(f[A], f[B], filepath.Join(dir, "state"), &Options{MaxDeletes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fmt.Println("start")
	p, err := s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.AllowDeletes = true
	s.Apply(ctx, p)
}

// TestReappeared: a file that is back on one side by the time its deletion
// would reach the other is not deleted there.
func TestReappeared(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=1", "y=1")
	p.sync()
	p.a.removeAll("x")
	pl, err := p.s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.write(p.a, "x=2")
	r, err := p.s.Apply(ctx, pl)
	if !errors.Is(err, ErrIncomplete) || !has(r.Failed, B, "x", ErrChanged) {
		t.Errorf("Apply: %+v, %v", r, err)
	}
	p.want(p.b, "x=1", "y=1")
}

// TestChangingSource: a file that is written to while it is copied is not
// put on the other side.
func TestChangingSource(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=111111")
	n := 0
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if op == "unchanged" && side == A {
				n++
				os.WriteFile(p.a.p("x"), []byte("222222"), 0o644)
				later := time.Now().Add(time.Duration(n) * 3 * time.Second) // FAT has steps of 2 s
				os.Chtimes(p.a.p("x"), later, later)
			}
			return nil
		}}
	}
	r, err := p.s.Sync(ctx)
	if !errors.Is(err, ErrIncomplete) || !has(r.Failed, B, "x", ErrChanged) || n == 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(true); len(got) != 0 {
		t.Errorf("B: %v", got)
	}
}

// TestEditRightAfterCopy: an edit between the arrival of a file and the note
// of it in the state is not taken for the synced version.
func TestEditRightAfterCopy(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "x=111111")
	hit := false
	p.s.wrap = func(side Side, tr tree) tree {
		return hookTree{tr, func(op string, paths ...string) error {
			if op == "lstat" && side == B && paths[0] == "x" && !hit {
				if b, _ := os.ReadFile(p.b.p("x")); string(b) == "111111" {
					hit = true
					os.WriteFile(p.b.p("x"), []byte("222222"), 0o644)
					old := time.Now().Add(-time.Hour)
					os.Chtimes(p.b.p("x"), old, old)
				}
			}
			return nil
		}}
	}
	p.sync()
	p.s.wrap = nil
	p.sync()
	if !hit {
		t.Fatal("no edit")
	}
	p.wantBoth("x=222222")
}
