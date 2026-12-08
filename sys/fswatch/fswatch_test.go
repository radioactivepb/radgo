package fswatch

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

var backends = map[string]*Options{
	"native": nil,
	"poll":   {PollInterval: 15 * time.Millisecond},
}

// drain collects events until none arrives for the quiet period.
func drain(t *testing.T, w *Watcher, quiet time.Duration) []Event {
	t.Helper()
	var evs []Event
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return evs
			}
			evs = append(evs, ev)
		case err := <-w.Errors:
			t.Errorf("watcher error: %v", err)
		case <-time.After(quiet):
			return evs
		}
	}
}

// waitFor reads events until one matches or the time is up.
func waitFor(t *testing.T, w *Watcher, match func(Event) bool) []Event {
	t.Helper()
	var seen []Event
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-w.Events:
			seen = append(seen, ev)
			if match(ev) {
				return seen
			}
		case err := <-w.Errors:
			t.Fatalf("watcher error: %v", err)
		case <-deadline:
			t.Fatalf("timed out; saw %v", seen)
		}
	}
}

func newW(t *testing.T, o *Options) *Watcher {
	t.Helper()
	w, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w
}

func eachBackend(t *testing.T, fn func(t *testing.T, o *Options)) {
	for name, o := range backends {
		t.Run(name, func(t *testing.T) { fn(t, o) })
	}
}

func TestDirectoryEvents(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		w := newW(t, o)
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "a.txt")
		if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Create) && !e.IsDir })
		drain(t, w, 100*time.Millisecond)

		time.Sleep(20 * time.Millisecond) // a distinct modification time
		fh, _ := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
		fh.WriteString(" world")
		fh.Close()
		waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Write) })
		drain(t, w, 100*time.Millisecond)

		os.Chmod(f, 0o600)
		waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Chmod) })
		drain(t, w, 100*time.Millisecond)

		g := filepath.Join(dir, "b.txt")
		os.Rename(f, g)
		evs := waitFor(t, w, func(e Event) bool { return e.Name == g && e.Op.Has(Create) })
		var renamed bool
		for _, e := range evs {
			if e.Name == f && e.Op.Has(Rename) {
				renamed = true
			}
		}
		if last := evs[len(evs)-1]; !renamed || last.From != f {
			t.Errorf("rename: %v", evs)
		}
		drain(t, w, 100*time.Millisecond)

		os.Remove(g)
		waitFor(t, w, func(e Event) bool { return e.Name == g && e.Op.Has(Remove) })
		drain(t, w, 100*time.Millisecond)

		sub := filepath.Join(dir, "sub")
		os.Mkdir(sub, 0o755)
		waitFor(t, w, func(e Event) bool { return e.Name == sub && e.Op.Has(Create) && e.IsDir })
		drain(t, w, 100*time.Millisecond)
		// Not recursive: nothing from inside.
		os.WriteFile(filepath.Join(sub, "x"), nil, 0o644)
		if evs := drain(t, w, 200*time.Millisecond); len(evs) > 0 {
			for _, e := range evs {
				if strings.HasPrefix(e.Name, sub+"/") {
					t.Errorf("event from a subdirectory: %v", e)
				}
			}
		}
		os.Remove(filepath.Join(sub, "x"))
		os.Remove(sub)
		waitFor(t, w, func(e Event) bool { return e.Name == sub && e.Op.Has(Remove) && e.IsDir })
	})
}

func TestWatchFile(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		f := filepath.Join(dir, "conf")
		os.WriteFile(f, []byte("1"), 0o644)
		w := newW(t, o)
		if err := w.Add(f); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		os.WriteFile(f, []byte("22"), 0o644)
		waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Write) })
		drain(t, w, 100*time.Millisecond)
		os.Remove(f)
		waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Remove) })
		if err := w.Add(filepath.Join(dir, "missing")); err == nil {
			t.Error("Add of a missing path succeeded")
		}
	})
}

func TestRecursive(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "x", "y"), 0o755)
		w := newW(t, o)
		if err := w.AddRecursive(dir); err != nil {
			t.Fatal(err)
		}
		deep := filepath.Join(dir, "x", "y", "f")
		os.WriteFile(deep, []byte("a"), 0o644)
		waitFor(t, w, func(e Event) bool { return e.Name == deep && e.Op.Has(Create) })
		drain(t, w, 100*time.Millisecond)

		// A directory made later, with a file made inside straight away.
		os.MkdirAll(filepath.Join(dir, "n1", "n2"), 0o755)
		late := filepath.Join(dir, "n1", "n2", "late")
		os.WriteFile(late, []byte("a"), 0o644)
		waitFor(t, w, func(e Event) bool { return e.Name == late && e.Op.Has(Create) })
		drain(t, w, 100*time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		os.WriteFile(late, []byte("bb"), 0o644)
		waitFor(t, w, func(e Event) bool { return e.Name == late && e.Op.Has(Write) })
	})
}

func TestRemoveAndClose(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		w, err := New(o)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		if err := w.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := w.Remove(dir); err == nil {
			t.Error("second Remove succeeded")
		}
		os.WriteFile(filepath.Join(dir, "quiet"), nil, 0o644)
		if evs := drain(t, w, 200*time.Millisecond); len(evs) != 0 {
			t.Errorf("events after Remove: %v", evs)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
		if _, ok := <-w.Events; ok {
			t.Error("Events not closed")
		}
		if err := w.Add(dir); err != ErrClosed {
			t.Errorf("Add after Close: %v", err)
		}
	})
}

// TestReplay applies random changes to a directory and replays the events on
// a copy of the listing: the copy must end up equal to the directory.
func TestReplay(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		for seed := int64(1); seed <= 6; seed++ {
			dir := t.TempDir()
			r := rand.New(rand.NewSource(seed))
			names := func() []string { return []string{"a", "b", "c", "d", "e", "f", "g"} }
			w := newW(t, o)
			if err := w.Add(dir); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 80; i++ {
				n := filepath.Join(dir, names()[r.Intn(7)])
				switch r.Intn(6) {
				case 0, 1:
					os.WriteFile(n, []byte(fmt.Sprint(i)), 0o644)
				case 2:
					os.Remove(n)
				case 3:
					os.Rename(n, filepath.Join(dir, names()[r.Intn(7)]))
				case 4:
					os.Mkdir(n, 0o755)
				case 5:
					os.Chmod(n, os.FileMode(0o600+r.Intn(2)*0o44))
				}
				if o != nil && r.Intn(3) == 0 {
					time.Sleep(time.Duration(r.Intn(30)) * time.Millisecond)
				}
			}
			evs := drain(t, w, 300*time.Millisecond)
			have := map[string]bool{}
			for _, e := range evs {
				switch {
				case e.Op.Has(Create):
					have[e.Name] = true
				case e.Op.Has(Remove), e.Op.Has(Rename):
					delete(have, e.Name)
				}
			}
			var got, want []string
			for n := range have {
				got = append(got, filepath.Base(n))
			}
			des, _ := os.ReadDir(dir)
			for _, d := range des {
				want = append(want, d.Name())
			}
			sort.Strings(got)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("seed %d: events leave %v, directory has %v\n%v", seed, got, want, evs)
			}
		}
	})
}

func TestDiff(t *testing.T) {
	id := func(n uint64) fileID { return fileID{1, n} }
	old := map[string]entry{
		"same":    {size: 1, mtime: 1, id: id(1)},
		"written": {size: 1, mtime: 1, id: id(2)},
		"grown":   {size: 1, mtime: 1, id: id(3)},
		"chmod":   {size: 1, mtime: 1, id: id(4), mode: 0o644},
		"gone":    {size: 1, mtime: 1, id: id(5)},
		"moved":   {size: 1, mtime: 1, id: id(6)},
		"swapped": {size: 1, mtime: 1, id: id(7)},
	}
	cur := map[string]entry{
		"same":      {size: 1, mtime: 1, id: id(1)},
		"written":   {size: 1, mtime: 2, id: id(2)},
		"grown":     {size: 9, mtime: 1, id: id(3)},
		"chmod":     {size: 1, mtime: 1, id: id(4), mode: 0o600},
		"new":       {size: 1, mtime: 1, id: id(9)},
		"moved.new": {size: 1, mtime: 1, id: id(6)},
		"swapped":   {size: 1, mtime: 1, id: id(8)},
	}
	var got []string
	for _, e := range diff(old, cur) {
		got = append(got, e.String())
	}
	want := []string{
		"RENAME moved", "REMOVE gone", "REMOVE swapped",
		"CHMOD chmod", "WRITE grown", "WRITE written",
		"CREATE new", "CREATE moved.new (from moved)", "CREATE swapped",
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestOpString(t *testing.T) {
	if s := (Write | Chmod).String(); s != "WRITE|CHMOD" {
		t.Error(s)
	}
	if s := Op(0).String(); s != "none" {
		t.Error(s)
	}
}

func TestManyWatches(t *testing.T) {
	w := newW(t, nil)
	root := t.TempDir()
	for i := 0; i < 200; i++ {
		d := filepath.Join(root, fmt.Sprint("d", i))
		os.Mkdir(d, 0o755)
		if err := w.Add(d); err != nil {
			t.Fatal(err)
		}
	}
	last := filepath.Join(root, "d199", "f")
	os.WriteFile(last, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == last && e.Op.Has(Create) })
}

func TestCloseStopsGoroutines(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		before := runtime.NumGoroutine()
		for i := 0; i < 20; i++ {
			w, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			w.Add(t.TempDir())
			w.Close()
		}
		time.Sleep(50 * time.Millisecond)
		if after := runtime.NumGoroutine(); after > before+2 {
			t.Errorf("goroutines: %d before, %d after", before, after)
		}
	})
}

// TestOverflow floods a watcher nobody reads from: the loss must be
// reported, not silent.
func TestOverflow(t *testing.T) {
	b, err := os.ReadFile("/proc/sys/fs/inotify/max_queued_events")
	if err != nil {
		t.Skip("not Linux")
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if limit > 40000 {
		t.Skipf("queue limit %d is too large to fill quickly", limit)
	}
	dir := t.TempDir()
	w := newW(t, nil)
	w.Add(dir)
	for i := 0; i < limit+2000; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprint("f", i)), nil, 0o644)
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-w.Events:
		case err := <-w.Errors:
			if err == ErrOverflow {
				return
			}
		case <-deadline:
			t.Fatal("no overflow reported")
		}
	}
}
