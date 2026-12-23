package filesync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
	p.s.wrap = func(side Side, tr tree) tree { return countOpen{wrap(side, tr), &open} }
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

type countOpen struct {
	tree
	n *int
}

func (t countOpen) open(p string, want node) (source, error) {
	s, err := t.tree.open(p, want)
	if err != nil {
		return nil, err
	}
	*t.n++
	return countSource{s, t.n}, nil
}

func (t countOpen) flush(files []io.Closer) []error {
	in := slices.Clone(files)
	for i, f := range in {
		if s, ok := f.(countSource); ok {
			in[i] = s.source
		}
	}
	return t.tree.flush(in)
}

type countSource struct {
	source
	n *int
}

func (s countSource) Close() error { *s.n--; return s.source.Close() }

// Files that have long been there are not flushed.
func TestOldFilesNotFlushed(t *testing.T) {
	p := newMemPair(t, 1)
	p.save(p.a, "x", "one")
	p.save(p.a, "y", "one")
	p.save(p.b, "y", "one")
	p.now = p.now.Add(time.Hour)
	p.hook = func(side Side, op string, paths ...string) error {
		if op == "flush" && !strings.Contains(paths[0], reserved) {
			t.Errorf("%v: %s was flushed", side, paths[0])
		}
		return nil
	}
	p.sync()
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
		if (err != nil) != (i == 70) && foldersNeedSync {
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
func BenchmarkFirstSync(b *testing.B) {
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
