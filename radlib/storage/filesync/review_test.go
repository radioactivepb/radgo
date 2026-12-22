package filesync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/glob"
)

// Tests for what the review before the merge found.

func (p *memPair) later() (*Result, error) {
	p.t.Helper()
	p.now = p.now.Add(time.Hour)
	return p.s.Sync(ctx)
}

func (p *memPair) mkdir(d *memDisk, path string) {
	p.t.Helper()
	if err := d.mkdir(path); err != nil {
		p.t.Fatal(err)
	}
}

// Two folders whose names differ only in case, and a side that has room for
// one. Deleting that one leaves the other alone.
func TestFoldersThatClash(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.fold = true
	p.save(p.a, "other", "o")
	p.mkdir(p.a, "Photos")
	p.mkdir(p.a, "photos")
	p.save(p.a, "Photos/1", "one")
	p.save(p.a, "photos/2", "two")
	p.later()
	r, err := p.later()
	if err != nil || !has(r.Skipped, A, "photos", ErrNameClash) {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(false); len(got) != 3 || got["Photos/1"] != "one" {
		t.Errorf("B:\n%s", show(got))
	}
	p.a.removeAll("Photos")
	for range 3 {
		p.later()
	}
	p.want("photos/2", "two")
	if _, ok := p.b.files(false)["Photos/1"]; ok {
		t.Error("Photos/1 is still on B")
	}
}

// The same, with the clash made by a rename on the other side.
func TestRenameIntoClash(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.fold = true
	p.mkdir(p.a, "A")
	p.save(p.a, "A/x", "one")
	p.later()
	p.mkdir(p.a, "a")
	p.b.rename("A", "a")
	p.later()
	p.later()
	p.a.removeAll("a")
	for range 3 {
		p.later()
	}
	p.want("A/x", "one")
}

// What happens to a file while it is ignored is not brought over later.
func TestIgnoredForAWhile(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "Videos")
	p.save(p.a, "Videos/v", "one")
	p.save(p.a, "other", "o")
	p.later()
	ig := glob.NewIgnore(nil)
	ig.AddLines("", "Videos/")
	p.s.opt.Ignore = ig
	p.later()
	p.b.removeAll("Videos")
	p.later()
	p.s.opt.Ignore = nil
	p.later()
	p.want("Videos/v", "one")
}

// Old versions that cannot be kept stop the sync before it changes anything.
func TestCannotKeepOld(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.later()
	if err := p.b.write(oldName, "a file", true); err != nil {
		t.Fatal(err)
	}
	p.save(p.a, "x", "two")
	p.a.removeAll("y")
	r, err := p.later()
	if !errors.Is(err, ErrKeepOld) || len(r.Done) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	p.b.removeAll(oldName)
	if _, err := p.later(); err != nil {
		t.Error(err)
	}
	p.want("x", "two")
	if _, ok := p.b.files(false)["y"]; ok {
		t.Error("y is still there")
	}
}

// One file that cannot be put back does not keep the others from being
// synced, and is put back when that is possible again.
func TestStuckFile(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.noSwap = true
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	cut := errors.New("cut")
	bad := false
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && (strings.Contains(paths[0], "-h") || bad || paths[1] == "x") {
			bad = true
			return cut
		}
		return nil
	}
	p.later() // x is moved aside and stays there
	held := 0
	for q := range p.b.files(true) {
		if strings.Contains(q, "-h") {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("%d files moved aside:\n%s", held, show(p.b.files(true)))
	}
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && strings.Contains(paths[0], "-h") {
			return cut
		}
		return nil
	}
	p.save(p.a, "new", "new")
	for range 2 {
		r, err := p.later()
		if !errors.Is(err, ErrIncomplete) || !errors.Is(err, cut) {
			t.Errorf("Sync: %+v, %v", r, err)
		}
		p.want("new", "new")
		if got := p.a.files(false)["x"]; got != "two" {
			t.Errorf("A: x = %q", got)
		}
	}
	p.hook = nil
	if _, err := p.later(); err != nil {
		t.Error(err)
	}
	p.want("x", "two")
}

// A folder that is not mounted holds a file of its own.
func TestEmptiedButForOne(t *testing.T) {
	p := newMemPair(t, 1)
	for _, f := range []string{"1", "2", "3", "4"} {
		p.save(p.a, f, f)
	}
	p.later()
	for _, f := range []string{"1", "2", "3", "4"} {
		p.a.removeAll(f)
	}
	p.save(p.a, ".DS_Store", "x")
	_, err := p.later()
	var stop *DeleteError
	if !errors.As(err, &stop) || !stop.Emptied || stop.Deletes != 4 {
		t.Errorf("Sync: %v", err)
	}
}

// A program has a file open that a sync replaces or deletes, and goes on
// writing to it. What it writes comes back.
func TestWrittenLate(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "d/x.txt=one", "d/y=one", "z=1")
	p.sync()
	var open []*os.File
	for _, name := range []string{"d/x.txt", "d/y"} {
		f, err := os.OpenFile(p.b.p(name), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		open = append(open, f)
	}
	p.write(p.a, "d/x.txt=two")
	os.Remove(p.a.p("d/y"))
	if _, err := p.s.Sync(ctx); err != nil {
		t.Skip("a file that is open cannot be moved here:", err)
	}
	p.want(p.b, "d/x.txt=two", "z=1")
	for _, f := range open {
		if _, err := f.WriteString("late"); err != nil {
			t.Fatal(err)
		}
	}
	p.sync()
	c, cy := conflictName("d/x.txt", time.Now(), 1), conflictName("d/y", time.Now(), 1)
	p.wantBoth("d/x.txt=two", "z=1", c+"=late", cy+"=late")
	if a := p.actions(); len(a) != 0 {
		t.Errorf("then: %v", a)
	}
}

// The source of a copy must be durable, name and content, before the state
// says that both sides have it.
func TestSourceDurable(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "z", "z")
	p.later()
	before := p.a.root.clone()
	p.save(p.a, "x", "one")
	p.a.snaps = append([]*memNode{before}, p.a.snaps...) // nobody has synced the folder
	if _, err := p.later(); err != nil {
		t.Fatal(err)
	}
	if n := len(p.a.snaps); n != 1 {
		t.Errorf("a power cut may leave %d states of A", n)
	}
}

// A source that cannot be made durable is not recorded until it is old.
func TestSourceNotDurable(t *testing.T) {
	p := newMemPair(t, 1)
	bad := errors.New("cannot flush")
	p.s.wrap = func(side Side, tr tree) tree { return noFlush{tr, bad} }
	p.save(p.a, "x", "one")
	for i, want := range []bool{false, false, true} {
		if _, err := p.s.Sync(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, err := p.s.st.has("x"); err != nil || ok != want {
			t.Errorf("%d: recorded: %v, %v", i, ok, err)
		}
		if i == 1 {
			p.now = p.now.Add(2 * time.Minute)
		}
	}
	p.want("x", "one")
}

type noFlush struct {
	tree
	err error
}

func (t noFlush) open(p string, want node) (source, error) {
	s, err := t.tree.open(p, want)
	return noFlushSource{s, t.err}, err
}

type noFlushSource struct {
	source
	err error
}

func (s noFlushSource) sync() error { return s.err }

// Old versions whose time is up make room on a full disk.
func TestFullOfOldVersions(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.later()
	p.now = p.now.Add(200 * 24 * time.Hour)
	p.b.free = 0
	p.save(p.a, "y", "three")
	if _, err := p.later(); !errors.Is(err, errFull) {
		t.Errorf("Sync: %v", err)
	}
	for q := range p.b.files(true) {
		if strings.HasPrefix(q, oldName) {
			t.Errorf("%s is still there", q)
		}
	}
}

// A file moved aside in a folder that cannot be read for a while keeps its
// name.
func TestJournalStays(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.noSwap = true
	p.mkdir(p.a, "d")
	p.save(p.a, "d/letter.txt", "one")
	p.later()
	p.save(p.a, "d/letter.txt", "two")
	cut := errors.New("cut")
	n := 0
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && paths[0] == "d/letter.txt" {
			n = 1
		} else if n > 0 {
			return cut
		}
		return nil
	}
	p.later()
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "list" && paths[0] == "d" {
			return fs.ErrPermission
		}
		return nil
	}
	p.later()
	p.hook = nil
	p.later()
	p.later()
	p.want("d/letter.txt", "two")
	if got := p.b.files(false); len(got) != 2 {
		t.Errorf("B:\n%s", show(got))
	}
}

// A deleted folder that holds files of another sync is skipped, not failed.
func TestDeletedFolderWithLeftover(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "d")
	p.save(p.a, "d/x", "one")
	p.save(p.a, "y", "y")
	p.later()
	p.save(p.b, "d/.filesync-0123456789ab-habc-1", "theirs")
	p.a.removeAll("d")
	r, err := p.later()
	if err != nil || !has(r.Skipped, B, "d", ErrNotEmpty) || !has(r.Skipped, B, "d/.filesync-0123456789ab-habc-1", ErrLeftover) {
		t.Errorf("Sync: %+v, %v", r, err)
	}
}

// A link in one folder into the other does not make them overlap.
func TestNoOverlapByLink(t *testing.T) {
	p := newPair(t, nil)
	p.write(p.a, "d/y=1")
	if err := os.Symlink(p.a.p("d"), p.b.p("x")); err != nil {
		t.Skip(err)
	}
	s, err := New(p.folder(p.a), p.folder(p.b), filepath.Join(p.dir, "state2"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestShortNames(t *testing.T) {
	for name, want := range map[string]bool{
		"LONGFI~1.TXT": true, "PROGRA~2": true, "A~12.C": true,
		"~1": false, "a~b.txt": false, "notes~": false, "longername~1": false, "x.y~1": false,
	} {
		if got := isShortName(name); got != want {
			t.Errorf("isShortName(%q) = %v", name, got)
		}
	}
}
