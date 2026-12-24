package filesync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Tests for copying in batches, and for a disk that has no room for
// everything.

// A file that does not fit does not keep others from being synced, and other
// large files are not even tried.
func TestTooBigForDisk(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "edited", "1")
	p.save(p.a, "gone", "1")
	p.save(p.a, "moved", strings.Repeat("m", 50))
	p.later()
	p.b.free = 40
	big := strings.Repeat("x", 100)
	for i := range 5 {
		p.save(p.a, fmt.Sprint("a-big", i), big)
	}
	p.save(p.a, "small", "2")
	p.save(p.a, "edited", "22")
	p.a.removeAll("gone")
	p.a.rename("moved", "there")
	tried := 0
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "create" && side == B && !strings.Contains(paths[0], oldName) {
			tried++
		}
		return nil
	}
	r, err := p.later()
	if !errors.Is(err, ErrIncomplete) || !errors.Is(err, ErrDiskFull) {
		t.Errorf("Sync: %v", err)
	}
	for i := range 5 {
		if !has(r.Failed, B, fmt.Sprint("a-big", i), ErrDiskFull) {
			t.Errorf("a-big%d is not reported: %v", i, r.Failed)
		}
	}
	if !has(r.Failed, B, "there", ErrDiskFull) || len(r.Failed) != 6 {
		t.Errorf("Failed: %v", r.Failed)
	}
	// One large file, the two small ones, and the file that asks for the
	// time.
	if tried > 4 {
		t.Errorf("%d files were tried", tried)
	}
	p.want("small", "2")
	p.want("edited", "22")
	got := p.b.files(false)
	if _, ok := got["gone"]; ok || got["moved"] == "" || len(got) != 3 {
		t.Errorf("B:\n%s", show(got))
	}
	for name := range p.b.files(true) {
		if strings.Contains(name, reserved) && !strings.HasPrefix(name, oldName) {
			t.Errorf("left over: %s", name)
		}
	}
	p.hook = nil
	p.b.free = -1
	if _, err := p.later(); err != nil {
		t.Errorf("Sync: %v", err)
	}
	p.want("a-big3", big)
	p.want("there", strings.Repeat("m", 50))
	if got := p.b.files(false); len(got) != 8 {
		t.Errorf("B:\n%s", show(got))
	}
}

// Without room for the folders of old versions, nothing is moved aside.
func TestNoRoomForOldVersions(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	p.mkdir(p.a, "d")
	p.save(p.a, "d/x", "one")
	p.save(p.a, "d/y", "y")
	p.later()
	p.save(p.a, "d/x", "two")
	p.a.removeAll("d/y")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "mkdir" && strings.HasSuffix(paths[0], "/d") {
			return ErrDiskFull
		}
		return nil
	}
	if r, err := p.later(); !errors.Is(err, ErrDiskFull) || len(r.Failed) != 2 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(true); got["d/x"] != "one" || got["d/y"] != "y" {
		t.Errorf("B:\n%s", show(got))
	}
	p.hook = nil
	if _, err := p.later(); err != nil {
		t.Errorf("Sync: %v", err)
	}
	p.want("d/x", "two")
	if _, ok := p.b.files(false)["d/y"]; ok {
		t.Error("d/y is still there")
	}
}

// A file gets its name only after its content was flushed, and that in
// batches.
func TestFlushBeforeName(t *testing.T) {
	p := newMemPair(t, 1)
	p.s.maxBatch = 4
	for i := range 10 {
		p.save(p.a, fmt.Sprint("f", i), fmt.Sprint(i))
	}
	flushed := map[string]bool{}
	var order []string
	p.hook = func(side Side, op string, paths ...string) error {
		if side != B {
			return nil
		}
		switch op {
		case "flush":
			flushed[paths[0]] = true
			order = append(order, "flush")
		case "move":
			if !flushed[paths[0]] {
				t.Errorf("%s was not flushed before it became %s", paths[0], paths[1])
			}
			order = append(order, "move")
		}
		return nil
	}
	p.sync()
	// Two open files for each, as the ones on A are new.
	if n := len(slices.Compact(order)); n != 10 {
		t.Errorf("%d changes between flushing and moving: %v", n, order)
	}
}

// A flush that fails is about its own file only.
func TestFlushFails(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "bad", "old")
	p.save(p.a, "other", "o")
	p.later()
	p.save(p.a, "bad", "1")
	p.save(p.a, "good", "2")
	errIO := errors.New("I/O error")
	n := 0
	p.hook = func(side Side, op string, paths ...string) error {
		if n++; op == "flush" && side == B && n > 0 {
			n = -1000
			return errIO
		}
		return nil
	}
	r, err := p.later()
	if !errors.Is(err, errIO) || len(r.Failed) != 1 || r.Failed[0].Path != "bad" {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(true); got["bad"] != "old" || got["good"] != "2" || len(got) != 3 {
		t.Errorf("B:\n%s", show(got))
	}
	p.hook = nil
	p.later()
	p.want("bad", "1")
}

// Ending the context gives up what waits, and leaves nothing behind.
func TestCancelBatch(t *testing.T) {
	for _, at := range []string{"read", "flush", "move"} {
		p := newMemPair(t, 1)
		for i := range 5 {
			p.save(p.a, fmt.Sprint(i), fmt.Sprint(i))
		}
		c, cancel := context.WithCancel(ctx)
		n := 0
		p.hook = func(side Side, op string, paths ...string) error {
			if op == at {
				if n++; n == 3 {
					cancel()
				}
			}
			return nil
		}
		r, err := p.s.Sync(c)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: Sync: %v", at, err)
		}
		got := p.b.files(true)
		for name := range got {
			if isReserved(name) {
				t.Errorf("%s: left over: %s", at, name)
			}
		}
		if len(got) != len(r.Done) || len(got) == 5 {
			t.Errorf("%s: done %v, B:\n%s", at, r.Done, show(got))
		}
		p.hook = nil
		p.sync()
		if len(p.b.files(true)) != 5 {
			t.Errorf("%s: B:\n%s", at, show(p.b.files(true)))
		}
	}
}

// Programs that unpack an archive give a new file an old time. It may not
// be on disk yet all the same.
func TestNewFileWithOldTime(t *testing.T) {
	for _, both := range []bool{false, true} {
		p := newMemPair(t, 1)
		disks := []*memDisk{p.a}
		if both {
			disks = append(disks, p.b)
		}
		p.save(p.a, "other", "o")
		for _, d := range disks {
			p.save(d, "x", "one")
			_, _, n, err := d.at("x")
			if err != nil {
				t.Fatal(err)
			}
			n.mtime -= int64(24 * time.Hour)
		}
		flushed := 0
		p.hook = func(side Side, op string, paths ...string) error {
			if op == "flush" && paths[0] == "x" {
				flushed++
			}
			return nil
		}
		p.sync()
		if flushed != len(disks) {
			t.Errorf("x was flushed %d times, on %d sides", flushed, len(disks))
		}
	}
	// If that does not work, its absence is no deletion, until later.
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	for _, name := range []string{"x", "z"} {
		p.save(p.a, name, name)
		_, _, n, err := p.a.at(name)
		if err != nil {
			t.Fatal(err)
		}
		n.mtime -= int64(24 * time.Hour)
	}
	p.noFlushOnA()
	p.sync()
	p.a.removeAll("x")
	p.sync()
	p.want("x", "x")
	p.later()
	p.a.removeAll("z")
	p.later()
	if got := p.b.files(false); len(got) != 2 {
		t.Errorf("B:\n%s", show(got))
	}
}

// A file that was saved again between the copy and the flush.
func TestChangedBeforeFlush(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "y")
	p.save(p.b, "y", "y")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "flush" && p.hook != nil {
			p.hook = nil
			p.save(p.a, "x", "two")
		}
		return nil
	}
	p.sync()
	p.want("y", "y")
	if got := p.b.files(false)["x"]; got != "one" {
		t.Errorf("B: x = %q", got)
	}
	p.sync()
	p.want("x", "two")
}

// The same, and then it is deleted. It does not come back.
func TestChangedBeforeFlushAndDeleted(t *testing.T) {
	for _, inPlace := range []bool{true, false} {
		p := newMemPair(t, 1)
		p.save(p.a, "x", "one")
		p.save(p.a, "y", "y")
		p.hook = func(side Side, op string, paths ...string) error {
			if op == "create" && side == B && len(p.b.files(true)) == 1 {
				p.hook = nil // x is copied, and y is next
				if err := p.a.write("x", "two", inPlace); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		}
		p.sync()
		if p.hook != nil {
			t.Fatal("x was not changed")
		}
		p.a.removeAll("x")
		p.sync()
		if got := p.b.files(false); len(got) != 1 || len(p.a.files(false)) != 1 {
			t.Errorf("B:\n%s", show(got))
		}
	}
}

// A file that was to be replaced is saved before the new version is in
// place. It is left alone.
func TestReplacedFileChangedBeforeFlush(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.later()
	p.save(p.a, "x", "two")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "flush" {
			p.hook = nil
			p.save(p.b, "x", "mine")
		}
		return nil
	}
	if r, err := p.later(); !errors.Is(err, ErrChanged) || !has(r.Failed, B, "x", ErrChanged) || len(r.Done) != 0 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(false); got["x"] != "mine" || len(got) != 1 {
		t.Errorf("B:\n%s", show(got))
	}
}

// The same with a file that was deleted. It does not come back.
func TestDeletedBeforeFlush(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "y")
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "create" && side == B && p.b.files(true)["y"] == "" && len(p.b.files(true)) > 0 {
			p.a.removeAll("x")
		}
		return nil
	}
	p.sync()
	p.hook = nil
	if _, ok := p.a.files(false)["x"]; ok {
		t.Fatal("x was not deleted")
	}
	p.sync()
	if got := p.b.files(false); len(got) != 1 || len(p.a.files(false)) != 1 {
		t.Errorf("B:\n%s", show(got))
	}
}

// No file of the user's stays open while others are copied: on Windows that
// would keep programs from saving it.
func TestOriginalsNotKeptOpen(t *testing.T) {
	p := newMemPair(t, 1)
	for i := range 5 {
		p.save(p.a, fmt.Sprint(i), "a")
		p.save(p.a, fmt.Sprint("same", i), "s")
		p.save(p.b, fmt.Sprint("same", i), "s")
	}
	wrap := p.s.wrap
	open, most := 0, 0
	p.s.wrap = func(side Side, tr tree) tree {
		if tr = wrap(side, tr); side == A { // nothing is written there
			tr = fewOpen{tr, &open, 1000}
		}
		return tr
	}
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "create" || op == "read" {
			most = max(most, open)
		}
		return nil
	}
	p.sync()
	if most > 1 || open != 0 {
		t.Errorf("%d files were open while others were copied, %d are now", most, open)
	}
}

// fewOpen counts the open files, and refuses more than max of them.
type fewOpen struct {
	tree
	n   *int
	max int
}

func (t fewOpen) more() error {
	if *t.n >= t.max {
		return errTooManyOpen
	}
	*t.n++
	return nil
}

func (t fewOpen) open(p string, want node) (source, error) {
	if err := t.more(); err != nil {
		return nil, err
	}
	s, err := t.tree.open(p, want)
	if err != nil {
		*t.n--
		return nil, err
	}
	return &fewSource{s, t.n}, nil
}

func (t fewOpen) create(p string, perm fs.FileMode, exact bool) (sink, error) {
	if err := t.more(); err != nil {
		return nil, err
	}
	s, err := t.tree.create(p, perm, exact)
	if err != nil {
		*t.n--
		return nil, err
	}
	return &fewSink{s, t.n}, nil
}

func (t fewOpen) flush(files []io.Closer) []error {
	in := slices.Clone(files)
	for i, f := range in {
		switch f := f.(type) {
		case *fewSource:
			in[i] = f.source
		case *fewSink:
			in[i] = f.sink
		}
	}
	return t.tree.flush(in)
}

type fewSource struct {
	source
	n *int
}

func (s *fewSource) Close() error { closed(&s.n); return s.source.Close() }

type fewSink struct {
	sink
	n *int
}

func (s *fewSink) Close() error { closed(&s.n); return s.sink.Close() }

func (s *fewSink) done() (node, error) { closed(&s.n); return s.sink.done() }

// closed counts a file that is closed, once.
func closed(n **int) {
	if *n != nil {
		**n--
		*n = nil
	}
}

// What a sync copies is made durable where it came from too, however old it
// looks: on FAT the change time is only the modification time, and a slow
// drive may be minutes behind.
func TestUnflushedSourceLost(t *testing.T) {
	for _, late := range []time.Duration{0, 90 * time.Second, 26 * time.Hour} {
		for _, both := range []bool{false, true} {
			p := newMemPair(t, 1)
			p.s.opt.KeepOld = -1
			p.save(p.a, "other", "o")
			p.later()
			p.save(p.a, "photo", "one")
			if both {
				p.save(p.b, "photo", "one")
			}
			_, _, n, err := p.a.at("photo")
			if err != nil {
				t.Fatal(err)
			}
			if late == 0 {
				n.mtime -= int64(24 * time.Hour)
				n.ctime = n.mtime
			}
			p.now = p.now.Add(late)
			n.data.durable = false
			p.sync()
			if !n.data.durable {
				p.a.removeAll("photo") // the drive is pulled out
			}
			p.sync()
			p.want("photo", "one")
		}
	}
}

// Without swap, the new version could not go in, nor be put back under its
// temporary name. The file that is still in place is that of the last sync.
func TestHeldIsNewVersion(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		p := newMemPair(t, 1)
		p.save(p.a, "other", "o")
		p.save(p.a, "x", "one")
		p.later()
		p.b.noSwap = true
		p.save(p.a, "x", "two")
		failed := false
		p.hook = func(side Side, op string, paths ...string) error {
			if op == "move" && strings.Contains(paths[0], "-h") && strings.Contains(paths[1], "-t") {
				failed = true
				return errors.New("sharing violation")
			}
			return nil
		}
		p.later()
		if !failed {
			t.Fatal("nothing failed")
		}
		p.hook = nil
		if deleted {
			p.a.removeAll("x")
		}
		p.later()
		a, b := p.a.files(false), p.b.files(false)
		// Deleted, it leaves a conflict copy: what is aside is not known.
		if _, ok := b["x"]; ok == deleted || !maps.Equal(a, b) || !deleted && len(b) != 2 {
			t.Errorf("deleted %v: A:\n%sB:\n%s", deleted, show(a), show(b))
		}
	}
}

// lateFull is a file system that says only on a flush that it is full, and
// then for every file.
type lateFull struct {
	tree
	free *int64
}

func (l lateFull) flush(files []io.Closer) []error {
	var sum int64
	for _, f := range files {
		if s, ok := f.(hookSink); ok {
			sum += int64(len(s.sink.(*memSink).n.data.b))
		}
	}
	errs := l.tree.flush(files)
	if sum <= *l.free {
		*l.free -= sum
		return errs
	}
	for i := range errs {
		errs[i] = ErrDiskFull
	}
	return errs
}

func TestFullAtFlush(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "s1", "old")
	p.later()
	free := int64(50)
	wrap := p.s.wrap
	p.s.wrap = func(side Side, tr tree) tree {
		if tr = wrap(side, tr); side == B {
			tr = lateFull{tr, &free}
		}
		return tr
	}
	for i := range 3 {
		p.save(p.a, fmt.Sprint("a-big", i), strings.Repeat("x", 100+i))
	}
	for i := range 5 {
		p.save(p.a, fmt.Sprint("s", i), strings.Repeat("1", max(1, i)))
	}
	r, err := p.later()
	if !errors.Is(err, ErrDiskFull) || len(r.Failed) != 3 || len(r.Done) != 5 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(false); len(got) != 5 || got["s1"] != "1" {
		t.Errorf("B:\n%s", show(got))
	}
	for name := range p.b.files(true) {
		if strings.Contains(name, reserved) && !strings.HasPrefix(name, oldName) {
			t.Errorf("left over: %s", name)
		}
	}
	free = 1000
	if _, err := p.later(); err != nil || len(p.b.files(false)) != 8 {
		t.Errorf("Sync: %v, B:\n%s", err, show(p.b.files(false)))
	}
}

// Some file systems have a limit for the files in one folder, and say then
// that the disk is full. Other folders are not affected.
func TestFullFolder(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "big")
	p.save(p.a, "big/x", "1")
	p.save(p.a, "z", "2")
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "create" && strings.HasPrefix(paths[0], "big/") {
			return ErrDiskFull
		}
		return nil
	}
	if r, err := p.later(); !errors.Is(err, ErrDiskFull) || len(r.Failed) != 1 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if got := p.b.files(false); got["z"] != "2" {
		t.Errorf("B:\n%s", show(got))
	}
}

// Folders for old versions that nothing was put in are removed, also when
// others were used.
func TestNoEmptyOldFolders(t *testing.T) {
	p := newMemPair(t, 1)
	p.mkdir(p.a, "d")
	p.save(p.a, "f", "1")
	p.save(p.a, "d/x", "1")
	p.later()
	p.save(p.a, "f", "2")
	p.save(p.a, "d/x", strings.Repeat("x", 100))
	p.b.free = 30
	if _, err := p.later(); !errors.Is(err, ErrDiskFull) {
		t.Errorf("Sync: %v", err)
	}
	used := false
	for name := range p.b.files(true) {
		used = used || strings.HasPrefix(name, oldName) && strings.HasSuffix(name, "/f")
		if strings.HasPrefix(name, oldName) && strings.HasSuffix(name, "/d/") {
			t.Errorf("left over: %s", name)
		}
	}
	if !used {
		t.Error("the old version of f was not kept")
	}
}

// Without any room for old versions on B, what goes to A still does.
func TestNoRoomForOldFolder(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "y")
	p.save(p.a, "z", "z")
	p.later()
	p.save(p.a, "x", "two")
	p.a.removeAll("y")
	p.save(p.b, "new", "n")
	p.hook = func(side Side, op string, paths ...string) error {
		if side == B && op == "mkdir" {
			return ErrDiskFull
		}
		return nil
	}
	r, err := p.later()
	if !errors.Is(err, ErrDiskFull) || !has(r.Failed, B, "x", ErrKeepOld) || !has(r.Failed, B, "y", ErrKeepOld) || len(r.Failed) != 2 {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if a, b := p.a.files(false), p.b.files(true); a["new"] != "n" || b["x"] != "one" || b["y"] != "y" || len(b) != 4 {
		t.Errorf("A:\n%sB:\n%s", show(a), show(b))
	}
}

// With few files allowed to be open, the batches get smaller.
func TestTooManyOpen(t *testing.T) {
	p := newMemPair(t, 1)
	const files, limit = 20, 6
	for i := range files {
		p.save(p.a, fmt.Sprint("f", i), fmt.Sprint(i))
	}
	for i := range files {
		p.save(p.a, fmt.Sprint("same", i), "s")
		p.save(p.b, fmt.Sprint("same", i), "s")
	}
	open := 0
	wrap := p.s.wrap
	p.s.wrap = func(side Side, tr tree) tree { return fewOpen{wrap(side, tr), &open, limit} }
	if r, err := p.later(); err != nil || len(r.Done) != files {
		t.Errorf("Sync: %+v, %v", r, err)
	}
	if open != 0 {
		t.Errorf("%d files are still open", open)
	}
	p.want("f7", "7")
	recs, _, _, err := p.s.st.load()
	if err != nil || len(recs) != 2*files {
		t.Errorf("%d records, %v", len(recs), err)
	}
	for name, r := range recs {
		if r.side[A].unsure || r.side[B].unsure {
			t.Errorf("%s was not flushed", name)
		}
	}
}

// Without old versions, each replaced file makes room for the next one.
func TestReplaceOnFullDisk(t *testing.T) {
	for _, late := range []bool{false, true} {
		p := newMemPair(t, 1)
		p.s.opt.KeepOld = -1
		const files = 10
		for i := range files {
			p.save(p.a, fmt.Sprint("f", i), strings.Repeat("a", 50))
		}
		p.later()
		for i := range files {
			p.save(p.a, fmt.Sprint("f", i), strings.Repeat("b", 50))
		}
		p.save(p.a, "e-big", strings.Repeat("b", 500))
		if late {
			free := int64(60)
			wrap := p.s.wrap
			p.s.wrap = func(side Side, tr tree) tree {
				if tr = wrap(side, tr); side == B {
					tr = lateFull{tr, &free}
				}
				return tr
			}
			p.hook = func(side Side, op string, paths ...string) error {
				if side == B && op == "remove" && strings.Contains(paths[0], "-h") {
					free += 50
				}
				return nil
			}
		} else {
			p.b.free = 60
		}
		r, err := p.later()
		if !errors.Is(err, ErrDiskFull) || len(r.Done) != files || len(r.Failed) != 1 || r.Bytes != 50*files {
			t.Errorf("late %v: Sync: %d bytes, %v, %v", late, r.Bytes, r.Failed, err)
		}
		p.want("f9", strings.Repeat("b", 50))
	}
}

// An error that leaves open whether a folder is still there is not taken
// for a folder that is gone.
func TestFolderFlushUnclear(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	p.mkdir(p.a, "d")
	p.save(p.a, "d/x", "one")
	p.later()
	p.a.removeAll("d/x")
	errIO := errors.New("I/O error")
	failing := false
	p.hook = func(side Side, op string, paths ...string) error {
		failing = failing || side == B && op == "syncdir" && paths[0] == "d" && p.b.files(false)["d/x"] == ""
		if failing && paths[0] == "d" {
			return errIO
		}
		return nil
	}
	if _, err := p.later(); !errors.Is(err, errIO) || !failing {
		t.Errorf("Sync: %v", err)
	}
	if ok, err := p.s.st.has("d/x"); !ok || err != nil {
		t.Errorf("d/x has a record: %v, %v", ok, err)
	}
	p.hook = nil
	if _, err := p.later(); err != nil || len(p.b.files(false)) != 2 {
		t.Errorf("Sync: %v, B:\n%s", err, show(p.b.files(false)))
	}
}

// Without old versions, a file that a power cut may have damaged does not
// replace the good copy.
func TestDamagedSource(t *testing.T) {
	for _, keep := range []time.Duration{-1, 0} {
		p := newMemPair(t, 1)
		p.s.opt.KeepOld = keep
		p.save(p.a, "other", "o")
		p.save(p.a, "x", "one")
		p.later()
		p.save(p.a, "x", "a new version")
		_, _, n, _ := p.a.at("x")
		p.noFlushOnA()
		p.later()
		n.data = &memData{b: []byte("a new"), durable: true}
		p.later()
		found := false
		for _, s := range p.b.files(true) {
			found = found || s == "a new version"
		}
		if !found {
			t.Errorf("KeepOld %v: the good copy is gone:\n%s", keep, show(p.b.files(true)))
		}
		p.want("x", "a new")
	}
}

// The flushes of the real system.
func TestLocalFlush(t *testing.T) {
	f, err := Dir(tempDir(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	l, err := f.open()
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	var files []io.Closer
	var dirs []string
	for i := range 100 {
		d := fmt.Sprint("d", i)
		if err := l.mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, d)
		s, err := l.create(d+"/f", 0o600, true)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, err := s.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
		if err := s.finish(1e18); err != nil {
			t.Fatal(err)
		}
		files = append(files, s)
	}
	files[50].Close()
	for i, err := range l.flush(files) {
		if (err != nil) != (i == 50) {
			t.Errorf("flush %d: %v", i, err)
		}
	}
	// Linux and macOS do not use this one.
	var list []flushFile
	for i := range 40 {
		f := files[i].(*localSink)
		list = append(list, flushFile{f.File, func() error {
			if i == 7 {
				return ErrChanged
			}
			return f.Sync()
		}})
	}
	for i, err := range flushEach(list) {
		if (err != nil) != (i == 7) {
			t.Errorf("flushEach %d: %v", i, err)
		}
	}
	dirs[70] = "none"
	for i, err := range l.syncDirs(dirs) {
		if (err != nil) != (i == 70) {
			t.Errorf("syncDirs %d: %v", i, err)
		}
	}
	n, err := files[0].(sink).done()
	if err != nil || n.size != 4 || n.mtime != 1e18 {
		t.Errorf("done: %+v, %v", n, err)
	}
}

// BenchmarkFirstSync copies 1000 small files, flushed one by one and in
// batches.
func BenchmarkFirstSync(b *testing.B) { benchmarkSync(b, 1) }

// BenchmarkSecondSync is the sync after that, which reads the files once more.
func BenchmarkSecondSync(b *testing.B) { benchmarkSync(b, 2) }

// BenchmarkThirdSync is any later one. Nothing has changed, and it reads no
// files.
func BenchmarkThirdSync(b *testing.B) { benchmarkSync(b, 3) }

// benchmarkSync measures the n-th sync of two folders.
func benchmarkSync(b *testing.B, n int) {
	const files = 1000
	for _, batch := range []int{1, 0} {
		b.Run(fmt.Sprintf("batch=%d", cmp.Or(batch, batchFiles)), func(b *testing.B) {
			from := tempDir(b)
			for i := range files {
				p := filepath.Join(from, fmt.Sprint("d", i/50), fmt.Sprint(i))
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(p), 0o600); err != nil {
					b.Fatal(err)
				}
			}
			var folders [2]Folder
			for b.Loop() {
				b.StopTimer()
				for i, d := range []string{from, tempDir(b)} {
					f, err := Dir(d, nil)
					if err != nil {
						b.Fatal(err)
					}
					folders[i] = f
				}
				s, err := New(folders[A], folders[B], filepath.Join(tempDir(b), "state"), nil)
				if err != nil {
					b.Fatal(err)
				}
				s.maxBatch = batch
				for i := range n - 1 {
					if _, err := s.Sync(ctx); err != nil {
						b.Fatal(err)
					}
					now := time.Now().Add(time.Duration(i+1) * time.Hour)
					s.now = func() time.Time { return now }
				}
				b.StartTimer()
				if _, err := s.Sync(ctx); err != nil {
					b.Fatal(err)
				}
				s.Close()
			}
			b.ReportMetric(float64(b.Elapsed().Milliseconds())/float64(b.N*files), "ms/file")
		})
	}
}

// Two equal files are recorded, but one could not be flushed. Its absence
// is no deletion then.
func TestRecordedNotDurable(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	p.save(p.a, "x", "one")
	p.save(p.b, "x", "one")
	p.noFlushOnA()
	p.sync()
	p.a.removeAll("x")
	p.sync()
	p.want("x", "one")
}

// When a folder cannot be made durable, the state must not say that its
// files are there.
func TestFolderFlushFails(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "other", "o")
	p.later()
	p.save(p.a, "x", "one")
	errIO := errors.New("I/O error")
	p.hook = func(side Side, op string, paths ...string) error {
		if _, ok := p.b.files(false)["x"]; ok && op == "syncdir" {
			return errIO
		}
		return nil
	}
	if _, err := p.later(); !errors.Is(err, errIO) {
		t.Errorf("Sync: %v", err)
	}
	if ok, err := p.s.st.has("x"); ok || err != nil {
		t.Errorf("x has a record: %v, %v", ok, err)
	}
}

// warmTree notes which files were announced before they are opened.
type warmTree struct {
	tree
	warmed map[string]int
	cold   *[]string
}

func (t warmTree) warm(_ context.Context, files []string) {
	for _, p := range files {
		t.warmed[p]++
	}
}

func (t warmTree) open(p string, want node) (source, error) {
	if t.warmed[p] == 0 && !strings.Contains(p, reserved) { // those are not new
		*t.cold = append(*t.cold, p)
	}
	return t.tree.open(p, want)
}

// Files are announced before they are read, whatever the reason.
func TestWarm(t *testing.T) {
	p := newMemPair(t, 1)
	var cold []string
	opened := 0
	wrap := p.s.wrap
	warmed := [2]map[string]int{{}, {}}
	p.s.wrap = func(side Side, tr tree) tree { return warmTree{wrap(side, tr), warmed[side], &cold} }
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "open" {
			opened++
		}
		return nil
	}
	for _, d := range []string{"d", "e"} {
		p.mkdir(p.a, d)
		for i := range 2*batchFiles + 9 {
			p.save(p.a, fmt.Sprint(d, "/", i), fmt.Sprint("file ", i))
		}
	}
	p.mkdir(p.b, "e")
	for i := range batchFiles + 9 {
		p.save(p.b, fmt.Sprint("e/", i), fmt.Sprint("file ", i))
	}
	for _, step := range []string{"first", "second", "edits", "third"} {
		opened, cold = 0, nil
		clear(warmed[A])
		clear(warmed[B])
		if step == "edits" {
			for i := range 2 * batchFiles {
				p.save(p.b, fmt.Sprint("d/", i), "edit")
			}
		}
		p.now = p.now.Add(10 * time.Second) // so that files are read again
		p.sync()
		if opened == 0 || len(cold) > 0 {
			t.Errorf("%s sync: %d files opened, %d of them not announced: %.3v", step, opened, len(cold), cold)
		}
		for i, m := range warmed {
			for p, n := range m {
				if n > 2 { // by the plan, and for the copy
					t.Fatalf("%s sync: %v %s was announced %d times", step, Side(i), p, n)
				}
			}
		}
	}
	// Then there is nothing to read.
	p.later()
	p.s.wrap = func(side Side, tr tree) tree { return noWarm{wrap(side, tr), t} }
	p.later()
}

type noWarm struct {
	tree
	t *testing.T
}

func (n noWarm) warm(_ context.Context, files []string) {
	n.t.Errorf("%d files announced for nothing", len(files))
}
