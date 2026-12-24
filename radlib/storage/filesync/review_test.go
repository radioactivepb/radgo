package filesync

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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

// noFlushOnA makes A's files impossible to flush, as when a program on
// Windows holds them.
func (p *memPair) noFlushOnA() {
	wrap := p.s.wrap
	p.s.wrap = func(side Side, tr tree) tree {
		if side == A {
			return noFlush{wrap(side, tr), errors.New("cannot flush")}
		}
		return wrap(side, tr)
	}
}

// A source that cannot be made durable may be lost in a power cut. For a
// while its absence is no deletion.
func TestSourceNotDurable(t *testing.T) {
	for _, c := range []struct {
		wait time.Duration
		back bool
	}{{10 * time.Second, true}, {2 * time.Minute, false}} {
		p := newMemPair(t, 1)
		p.noFlushOnA()
		p.save(p.a, "x", "one")
		p.save(p.a, "y", "y")
		p.sync()
		p.now = p.now.Add(c.wait)
		p.sync()
		p.a.removeAll("x")
		p.sync()
		if _, ok := p.a.files(false)["x"]; ok != c.back {
			t.Errorf("after %v: x is back: %v", c.wait, ok)
		}
	}
}

// The same file saved again and again is no conflict.
func TestSourceHeldAndSaved(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "doc", "v0")
	p.sync()
	p.noFlushOnA()
	for _, v := range []string{"v1", "v2", "v3"} {
		p.save(p.a, "doc", v)
		p.now = p.now.Add(5 * time.Second)
		p.sync()
		p.want("doc", v)
	}
	if got := p.b.files(false); len(got) != 1 {
		t.Errorf("B:\n%s", show(got))
	}
}

// On a side that can neither flush nor tell its time, files get settled too.
func TestReadOnlySource(t *testing.T) {
	p := newMemPair(t, 1)
	p.noFlushOnA()
	p.hook = func(side Side, op string, paths ...string) error {
		if side == A && op == "clock" {
			return fs.ErrPermission
		}
		return nil
	}
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "y")
	for range 3 {
		p.later()
	}
	p.a.removeAll("x")
	p.later()
	if got := p.b.files(false); len(got) != 1 {
		t.Errorf("B:\n%s", show(got))
	}
}

type noFlush struct {
	tree
	err error
}

func (t noFlush) flush(files []io.Closer) []error {
	errs := t.tree.flush(files)
	for i, f := range files {
		if _, ok := f.(source); ok {
			errs[i] = t.err
		}
	}
	return errs
}

// Old versions whose time is up make room on a full disk.
func TestFullOfOldVersions(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.later()
	for range 2 {
		p.now = p.now.Add(200 * 24 * time.Hour)
		p.later()
	}
	p.now = p.now.Add(200 * 24 * time.Hour)
	p.b.free = 0
	p.save(p.a, "y", "three")
	if _, err := p.later(); !errors.Is(err, ErrDiskFull) {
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

// The folder that is there instead of the mounted one has files of the same
// names.
func TestEmptiedButForNamesakes(t *testing.T) {
	for _, limit := range []int{0, -1} {
		p := newMemPair(t, 1)
		p.s.opt.MaxDeletes = limit
		p.save(p.a, ".DS_Store", "one")
		for i := range 9 {
			p.save(p.a, fmt.Sprint(i), fmt.Sprint(i))
		}
		p.later()
		for i := range 9 {
			p.a.removeAll(fmt.Sprint(i))
		}
		p.save(p.a, ".DS_Store", "two")
		p.save(p.b, "0", "edited")
		_, err := p.later()
		var stop *DeleteError
		if !errors.As(err, &stop) || !stop.Emptied || stop.Side != B || stop.Deletes != 8 {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

// A late write comes between the last look at the old version and its move.
func TestWrittenVeryLate(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	held := ""
	p.hook = func(side Side, op string, paths ...string) error {
		switch {
		case side != B:
		case held != "": // the first thing after it was read
			p.hook = nil
			p.now = p.now.Add(time.Second)
			p.save(p.b, held, "late")
		case op == "unchanged" && strings.Contains(paths[0], "-h"):
			held = paths[0]
		}
		return nil
	}
	p.later()
	if p.hook != nil {
		t.Fatal("not read again")
	}
	p.later()
	p.want("x", "two")
	p.want("x (conflict 2026-12-22)", "late")
}

// cutReplace lets B's side of a replace of name stop after the old version
// was moved aside.
func (p *memPair) cutReplace(name string) {
	p.t.Helper()
	p.b.noSwap = true
	done := false
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "move" && paths[0] == name && strings.Contains(paths[1], "-h") {
			done = true
		} else if done {
			return errCrash
		}
		return nil
	}
	p.later()
	p.hook = nil
	if _, ok := p.b.files(false)[name]; ok || !done {
		p.t.Fatalf("%s was not moved aside", name)
	}
}

// failHeld makes an operation fail on what was moved aside on B.
func (p *memPair) failHeld(what string) {
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == what && strings.Contains(paths[0], "-h") {
			return errCrash
		}
		return nil
	}
}

// A file moved aside that cannot be looked at does not count as deleted.
func TestHeldUnreadable(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "y")
	p.later()
	p.save(p.a, "x", "two")
	p.cutReplace("x")
	p.save(p.a, "x", "one")
	p.failHeld("lstat")
	if r, err := p.later(); !errors.Is(err, ErrIncomplete) || len(r.Done) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	p.hook = nil
	p.later()
	p.want("x", "one")
}

// The same, but its folder was renamed, and it cannot be put back at first.
func TestHeldInRenamedFolder(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "d")
	p.save(p.a, "d/letter.txt", "one")
	p.later()
	p.save(p.a, "d/letter.txt", "two")
	p.cutReplace("d/letter.txt")
	p.b.rename("d", "e")
	p.failHeld("move")
	p.later()
	p.hook = nil
	p.later()
	p.want("e/letter.txt", "one")
}

// A stop for deletions does not keep a file from being put back.
func TestStuckAndStopped(t *testing.T) {
	p := newMemPair(t, 1)
	p.s.opt.MaxDeletes = 2
	for i := range 9 {
		p.save(p.a, fmt.Sprint(i), fmt.Sprint(i))
	}
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.cutReplace("x")
	for i := range 5 {
		p.a.removeAll(fmt.Sprint(i))
	}
	p.failHeld("move")
	r, err := p.later()
	if !errors.Is(err, ErrTooManyDeletes) || len(r.Failed) != 1 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	p.hook = nil
	if _, err := p.later(); !errors.Is(err, ErrTooManyDeletes) {
		t.Errorf("Sync: %v", err)
	}
	if got := p.b.files(false)["x"]; got != "one" {
		t.Errorf("B: x = %q", got)
	}
}

// While one spelling of a file is stuck aside, the other is synced, so that
// both have a record. That is no clash of names.
func TestStuckRename(t *testing.T) {
	p := newMemPair(t, 1)
	p.a.fold, p.b.fold = true, true
	p.save(p.a, "b", "one")
	p.later()
	if err := p.a.rename("b", "B"); err != nil {
		t.Fatal(err)
	}
	p.cutReplace("b")
	p.save(p.a, "B", "two")
	p.failHeld("move")
	p.later()
	p.b.removeAll("B")
	p.later()
	p.hook = nil
	if r, err := p.later(); err != nil || len(r.Skipped) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	a, b := p.a.files(false), p.b.files(false)
	if len(a) != 2 || !maps.Equal(a, b) {
		t.Errorf("A:\n%s\nB:\n%s", show(a), show(b))
	}
}

// The new version is in place, but the old one is stuck beside it. Then the
// user deletes the file. The old version does not come back for it.
func TestStuckOldVersion(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "the second")
	p.failHeld("move")
	if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("Sync: %v", err)
	}
	p.b.removeAll("x")
	p.hook = nil
	for range 2 {
		if _, err := p.later(); err != nil {
			t.Errorf("Sync: %v", err)
		}
	}
	for i, d := range []*memDisk{p.a, p.b} {
		if got := d.files(false); len(got) != 1 {
			t.Errorf("%v:\n%s", Side(i), show(got))
		}
	}
}

// As before, but a program that had the old version open wrote to it, and
// size and time are those of the new version. That is an edit, and must not
// pass for the new version.
func TestStuckOldVersionEdited(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.plain = true
	p.save(p.a, "other", "o")
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.failHeld("move")
	p.later()
	p.now = p.now.Add(time.Hour)
	p.later()
	_, _, n, err := p.b.at("x")
	if err != nil {
		t.Fatal(err)
	}
	for name := range p.b.files(true) {
		if strings.Contains(name, "-h") {
			p.save(p.b, name, "six")
			_, _, old, err := p.b.at(name)
			if err != nil {
				t.Fatal(err)
			}
			old.mtime = n.mtime
		}
	}
	p.b.removeAll("x")
	p.hook = nil
	p.later()
	p.want("x", "six")
}

// Where case matters, B may be another file than the b of the last sync, even
// if it has the size and time of that one.
func TestOtherSpellingOtherFile(t *testing.T) {
	p := newMemPair(t, 1)
	p.a.plain, p.b.fold = true, true
	p.save(p.a, "b", "one")
	p.later()
	p.later()
	_, _, was, err := p.a.at("b")
	if err != nil {
		t.Fatal(err)
	}
	p.a.removeAll("b")
	p.save(p.a, "B", "two")
	_, _, n, err := p.a.at("B")
	if err != nil {
		t.Fatal(err)
	}
	n.mtime = was.mtime
	p.later()
	p.want("B", "two")
}

// On a file system without change times, a file is saved with the size and
// the time it had. When it is to be deleted, that comes out, and it is taken
// for the edit that it is.
func TestSameTimeOtherContent(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.plain = true
	p.save(p.a, "other", "o")
	p.save(p.a, "x", "one")
	p.later()
	p.later()
	_, _, n, err := p.b.at("x")
	if err != nil {
		t.Fatal(err)
	}
	when := n.mtime
	p.save(p.b, "x", "two")
	n.mtime = when
	p.a.removeAll("x")
	if _, err := p.later(); !errors.Is(err, ErrIncomplete) {
		t.Errorf("Sync: %v", err)
	}
	if _, err := p.later(); err != nil {
		t.Errorf("Sync: %v", err)
	}
	p.want("x", "two")
}

// The name of a new folder is made durable on the side it came from.
func TestSourceFolderDurable(t *testing.T) {
	for _, on := range []string{"A", "both"} {
		p := newMemPair(t, 1)
		p.mkdir(p.a, "d")
		p.save(p.a, "d/x", "one")
		if on == "both" {
			p.mkdir(p.b, "d")
		}
		synced := false
		p.hook = func(side Side, op string, paths ...string) error {
			synced = synced || side == A && op == "syncdir" && paths[0] == ""
			return nil
		}
		p.sync()
		if !synced {
			t.Errorf("%s: the folder of d was not synced", on)
		}
	}
}

// An ignore rule counts from the first sync with it, also when that sync
// ends early.
func TestIgnoredOnFullDisk(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "Videos")
	p.save(p.a, "Videos/v", "one")
	p.save(p.a, "other", "o")
	p.later()
	ig := glob.NewIgnore(nil)
	ig.AddLines("", "Videos/")
	p.s.opt.Ignore = ig
	p.b.free = 0
	p.save(p.a, "new", "new")
	if _, err := p.later(); !errors.Is(err, ErrDiskFull) {
		t.Fatal(err)
	}
	p.b.removeAll("Videos")
	p.b.free = -1
	p.s.opt.Ignore = nil
	p.later()
	p.want("Videos/v", "one")
}

// A folder and a file in it get a new spelling at once.
func TestNestedSpelling(t *testing.T) {
	p := newMemPair(t, 1)
	p.b.fold = true
	p.mkdir(p.a, "photos")
	p.save(p.a, "photos/x", "one")
	p.later()
	p.a.rename("photos", "Photos")
	p.a.rename("Photos/x", "Photos/X")
	p.later()
	p.want("Photos/X", "one")
}
