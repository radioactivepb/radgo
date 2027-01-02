package fswatch

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Tests for #500: Watcher.Ignore, Options.Debounce and Watcher.Suppress.

func TestIgnoreRules(t *testing.T) {
	cases := []struct {
		pat   string
		rel   string
		isDir bool
		want  bool
	}{
		{"*~", "a~", false, true},
		{"*~", "sub/a~", false, true},
		{"*~", "a", false, false},
		{".#*", "d/.#note.md", false, true},
		{".git", ".git", true, true},
		{".git", ".git/objects/ab", false, true},
		{".git", "sub/.git/HEAD", false, true},
		{".git", "x.git", false, false},
		{".git/**", ".git/HEAD", false, true},
		{".git/**", ".git", true, false},
		{".git/**", "sub/.git/HEAD", false, false},
		{"node_modules", "node_modules/a/b.js", false, true},
		{"node_modules", "src/node_modules", true, true},
		{"build/**", "build/out/x.o", false, true},
		{"build/**", "src/build/x.o", false, false},
		{"/out", "out", false, true},
		{"/out", "a/out", false, false},
		{"docs/*.pdf", "docs/a.pdf", false, true},
		{"docs/*.pdf", "docs/x/a.pdf", false, false},
		{"**/gen", "gen", true, true},
		{"**/gen", "a/b/gen/f.go", false, true},
		{"a/**/b", "a/b", false, true},
		{"a/**/b", "a/x/y/b", false, true},
		{"a/**/b", "a/x/c", false, false},
		{"cache/", "cache", true, true},
		{"cache/", "cache", false, false},
		{"cache/", "cache/x", false, true},
		{"cache/", "a/cache/x", false, true},
		{"**", "anything/at/all", false, true},
		{"[^a]*.tmp", "b.tmp", false, true},
		{"[^a]*.tmp", "a.tmp", false, false},
		{`\*`, "*", false, true},
		{`\*`, "x", false, false},
		{"Makefile", "makefile", false, false}, // case sensitive
	}
	for _, c := range cases {
		r, ok := compileRule(c.pat)
		if !ok {
			t.Errorf("compileRule(%q) failed", c.pat)
			continue
		}
		if got := r.matches(strings.Split(c.rel, "/"), c.isDir); got != c.want {
			t.Errorf("%q matches %q (dir %v) = %v, want %v", c.pat, c.rel, c.isDir, got, c.want)
		}
	}
}

func TestIgnoreCoversInside(t *testing.T) {
	for _, c := range []struct {
		pat, dir string
		want     bool
	}{
		{".git/**", ".git", true},
		{"x/*", "x", true},
		{"x/*.go", "x", false},
		{"a/**/b/**", "a/q/b", true},
		{".git/**", "sub/.git", false},
		{"*.go", "x", false},
	} {
		r, _ := compileRule(c.pat)
		if got := r.coversInside(strings.Split(c.dir, "/")); got != c.want {
			t.Errorf("%q coversInside %q = %v, want %v", c.pat, c.dir, got, c.want)
		}
	}
}

func TestIgnoreBadPattern(t *testing.T) {
	w := newW(t, nil)
	for _, pat := range []string{"", "/", "a[", `x\`} {
		if err := w.Ignore("*.ok", pat); !errors.Is(err, path.ErrBadPattern) {
			t.Errorf("Ignore(%q): err = %v, want ErrBadPattern", pat, err)
		}
	}
	if len(w.ignore) != 0 {
		t.Errorf("patterns added despite the error: %v", w.ignore)
	}
	w.Close()
	if err := w.Ignore("*.ok"); err != ErrClosed {
		t.Errorf("Ignore after Close: %v", err)
	}
}

// fakeW is a watcher whose backend events are fed in by hand through emit.
func fakeW(t *testing.T, o *Options, root string, ignore ...string) *Watcher {
	t.Helper()
	w := newW(t, o)
	if err := w.Ignore(ignore...); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.roots[root] = true
	w.mu.Unlock()
	return w
}

func TestDebounceMerge(t *testing.T) {
	r := filepath.Join(string(filepath.Separator), "r")
	p := func(n string) string { return filepath.Join(r, n) }
	E := func(name string, op Op) Event { return Event{Name: p(name), Op: op} }
	From := func(name, from string) Event { return Event{Name: p(name), Op: Create, From: p(from)} }
	Dir := func(ev Event) Event { ev.IsDir = true; return ev }
	cases := []struct {
		name string
		in   []Event
		want []Event
		over string // the name a rename onto which replaced a file, as inotify says
	}{
		{"writes", []Event{E("a", Write), E("a", Write), E("a", Chmod), E("a", Write)},
			[]Event{E("a", Write|Chmod)}, ""},
		{"create then writes", []Event{E("a", Create), E("a", Write), E("a", Write)},
			[]Event{E("a", Create)}, ""},
		{"transient", []Event{E("a", Create), E("a", Write), E("a", Remove)}, nil, ""},
		{"write then remove", []Event{E("a", Write), E("a", Remove)}, []Event{E("a", Remove)}, ""},
		{"replaced", []Event{E("a", Remove), E("a", Create), E("a", Write)}, []Event{E("a", Write)}, ""},
		{"atomic save inotify", []Event{E(".a.tmp", Create), E(".a.tmp", Write), E(".a.tmp", Rename), From("a", ".a.tmp")},
			[]Event{E("a", Write)}, "a"},
		{"atomic save poll", []Event{E(".a.tmp", Create), E(".a.tmp", Rename), E("a", Remove), From("a", ".a.tmp")},
			[]Event{E("a", Write)}, ""},
		{"real rename keeps pair", []Event{E("a", Rename), From("b", "a")},
			[]Event{E("a", Rename), From("b", "a")}, ""},
		{"rename then write", []Event{E("a", Rename), From("b", "a"), E("b", Write)},
			[]Event{E("a", Rename), From("b", "a")}, ""},
		// #569: a rename through a name born in the burst keeps its pair.
		{"rename twice", []Event{E("a", Rename), From("b", "a"), E("b", Rename), From("c", "b")},
			[]Event{E("a", Rename), From("c", "a")}, ""},
		{"rename three times", []Event{E("a", Rename), From("b", "a"), E("b", Rename), From("c", "b"), E("c", Rename), From("d", "c")},
			[]Event{E("a", Rename), From("d", "a")}, ""},
		{"rename and back", []Event{E("a", Rename), From("b", "a"), E("b", Rename), From("a", "b")},
			[]Event{E("a", Write)}, ""},
		{"rename twice from ignored", []Event{From("b", "x~"), E("b", Rename), From("c", "b")},
			[]Event{E("c", Create)}, ""},
		{"rename over existing", []Event{E("a", Rename), E("b", Remove), From("b", "a")},
			[]Event{E("a", Rename), From("b", "a")}, ""},
		{"dir replaced", []Event{Dir(E("d", Remove)), Dir(E("d", Create))},
			[]Event{Dir(E("d", Remove)), Dir(E("d", Create))}, ""},
		{"file to dir", []Event{E("d", Remove), Dir(E("d", Create))},
			[]Event{E("d", Remove), Dir(E("d", Create))}, ""},
		{"dir via temp", []Event{Dir(E("t", Create)), Dir(E("t", Rename)), Dir(From("d", "t"))},
			[]Event{Dir(E("d", Create))}, ""},
		{"created twice", []Event{E("a", Create), E("a", Remove), E("a", Create)}, []Event{E("a", Create)}, ""},
		{"ignored temp", []Event{E("a~", Create), E("a~", Write), E("a~", Rename), From("a", "a~")},
			[]Event{E("a", Write)}, "a"},
		{"from ignored", []Event{From("a", "x~")}, []Event{E("a", Create)}, ""},
		{"ignored only", []Event{E("b~", Write)}, nil, ""},
		{"new file saved through a temporary name", []Event{E(".a.tmp", Create), E(".a.tmp", Write), E(".a.tmp", Rename), From("a", ".a.tmp")},
			[]Event{E("a", Create)}, ""},
		{"permissions changed, then saved over", []Event{E("a", Chmod), E(".t", Create), E(".t", Rename), From("a", ".t")},
			[]Event{E("a", Write)}, "a"},
		{"saved over, then removed", []Event{E(".t", Create), E(".t", Rename), From("a", ".t"), E("a", Remove)},
			[]Event{E("a", Remove)}, "a"},
		{"over another file and on", []Event{E("a", Rename), From("b", "a"), E("b", Rename), From("c", "b")},
			[]Event{E("a", Rename), E("b", Rename), From("c", "a")}, "b"},
		{"swap through a temporary name",
			[]Event{E("a", Rename), From("t", "a"), E("b", Rename), From("a", "b"), E("t", Rename), From("b", "t")},
			[]Event{E("a", Rename), E("b", Rename), From("a", "b"), From("b", "a")}, ""},
		{"swap as the comparing backends see it", []Event{E("b", Rename), E("a", Rename), From("a", "b"), From("b", "a")},
			[]Event{E("a", Rename), E("b", Rename), From("a", "b"), From("b", "a")}, ""},
		{"three trade places",
			[]Event{E("a", Rename), From("t", "a"), E("c", Rename), From("a", "c"), E("b", Rename), From("c", "b"), E("t", Rename), From("b", "t")},
			[]Event{E("a", Rename), E("c", Rename), E("b", Rename), From("a", "c"), From("c", "b"), From("b", "a")}, ""},
		{"directories swapped",
			[]Event{Dir(E("a", Rename)), Dir(From("t", "a")), Dir(E("b", Rename)), Dir(From("a", "b")), Dir(E("t", Rename)), Dir(From("b", "t"))},
			[]Event{Dir(E("a", Rename)), Dir(E("b", Rename)), Dir(From("a", "b")), Dir(From("b", "a"))}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// Long enough that a slow machine does not split the burst.
			w := fakeW(t, &Options{Debounce: 300 * time.Millisecond}, r, "*~")
			for _, ev := range c.in {
				if c.over != "" && ev.From != "" && ev.Name == p(c.over) {
					w.emitOver(ev, overFile)
					continue
				}
				w.emit(ev)
			}
			// Paths are delivered in the order they were last touched, so
			// everything from c.in has come once this one does, however
			// long the machine takes.
			end := E("end", Write)
			w.emit(end)
			got := waitFor(t, w, func(ev Event) bool { return ev == end })
			got = got[:len(got)-1]
			if len(got) == 0 {
				got = nil
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
			if more := drain(t, w, 100*time.Millisecond); len(more) != 0 {
				t.Errorf("more events: %v", more)
			}
		})
	}
}

func TestDebounceWaitsForQuiet(t *testing.T) {
	r := filepath.Join(string(filepath.Separator), "r")
	const quiet = 400 * time.Millisecond
	w := fakeW(t, &Options{Debounce: quiet}, r)
	a := filepath.Join(r, "a")
	// Events far closer together than quiet, for longer than quiet.
	var last time.Time
	for i := 0; i < 10; i++ {
		time.Sleep(50 * time.Millisecond)
		last = time.Now()
		w.emit(Event{Name: a, Op: Write})
	}
	got := waitFor(t, w, func(Event) bool { return true })
	if el := time.Since(last); el < quiet {
		t.Errorf("delivered %v after the last event, want at least %v", el, quiet)
	}
	if len(got) != 1 || got[0] != (Event{Name: a, Op: Write}) {
		t.Errorf("got %v", got)
	}
	if more := drain(t, w, quiet+100*time.Millisecond); len(more) != 0 {
		t.Errorf("more events: %v", more)
	}
}

func TestDebounceManyPaths(t *testing.T) {
	r := filepath.Join(string(filepath.Separator), "r")
	w := fakeW(t, &Options{Debounce: time.Hour}, r)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i <= maxPending; i++ {
			w.emit(Event{Name: filepath.Join(r, "f"+itoa(i)), Op: Write})
		}
	}()
	// Past maxPending the oldest path is delivered without waiting the hour.
	ev := waitFor(t, w, func(Event) bool { return true })
	if ev[0].Name != filepath.Join(r, "f0") {
		t.Errorf("first delivered %v, want f0", ev[0])
	}
	<-done
}

func itoa(i int) string { return strconv.Itoa(i) }

// watchedHooks tell whether a backend watches a path; each backend's test
// file adds its own.
var watchedHooks = []func(be backend, p string) (watched, known bool){
	func(be backend, p string) (bool, bool) {
		if pl, ok := be.(*poller); ok {
			pl.mu.Lock()
			defer pl.mu.Unlock()
			return pl.roots[p] != nil, true
		}
		return false, false
	},
}

func TestDebounceCloseWhileFull(t *testing.T) {
	r := filepath.Join(string(filepath.Separator), "r")
	w, err := New(&Options{Debounce: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.roots[r] = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Nobody reads Events: the debouncer blocks sending, and emit
		// blocks waiting for room.
		for i := 0; i < maxPending+200; i++ {
			w.emit(Event{Name: filepath.Join(r, "f"+itoa(i)), Op: Write})
		}
	}()
	time.Sleep(50 * time.Millisecond)
	closed := make(chan struct{})
	go func() { w.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("Close hung")
	}
	select {
	case <-done:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("emit hung after Close")
	}
}

func TestSuppressMatching(t *testing.T) {
	dir := t.TempDir()
	w := fakeW(t, nil, dir)
	f := filepath.Join(dir, "own.txt")
	w.Suppress(f, time.Hour)
	if !w.suppressed(f) {
		t.Error("not suppressed")
	}
	if w.suppressed(filepath.Join(dir, "other.txt")) {
		t.Error("other path suppressed")
	}
	// A relative spelling of the same path matches too.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(wd, f); err == nil && !filepath.IsAbs(rel) {
		if !w.suppressed(rel) {
			t.Errorf("relative %q not suppressed", rel)
		}
	}
	w.Suppress(f, 0)
	if w.suppressed(f) {
		t.Error("still suppressed after d = 0")
	}
	w.Suppress(f, time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if w.suppressed(f) {
		t.Error("suppressed after it expired")
	}
	if len(w.suppress) != 0 {
		t.Errorf("expired entries kept: %v", w.suppress)
	}
}

// Suppress also keys a relative path by its absolute form, so an event,
// whose Name a backend reports absolute, is dropped.
func TestSuppressRelativeMatchesAbsolute(t *testing.T) {
	dir := t.TempDir()
	w := fakeW(t, nil, dir)
	f := filepath.Join(dir, "own.txt")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, f)
	if err != nil || filepath.IsAbs(rel) {
		t.Skipf("no relative path from %s to %s", wd, f)
	}
	w.Suppress(rel, time.Hour)
	w.mu.Lock()
	_, absKey := w.suppress[f]
	w.mu.Unlock()
	if !absKey {
		t.Errorf("no absolute key %q in %v", f, w.suppress)
	}
	if !w.suppressed(f) {
		t.Errorf("absolute %q not suppressed after Suppress(%q)", f, rel)
	}
}

// With Debounce off, a Create whose old name is ignored comes without
// From, and the Rename of the ignored old name is dropped.
func TestIgnoredFromClearedNoDebounce(t *testing.T) {
	r := filepath.Join(string(filepath.Separator), "r")
	w := fakeW(t, nil, r, "*~")
	old, name := filepath.Join(r, "a.txt~"), filepath.Join(r, "a.txt")
	end := Event{Name: filepath.Join(r, "end"), Op: Write}
	go func() {
		w.emit(Event{Name: old, Op: Rename})
		w.emit(Event{Name: name, Op: Create, From: old})
		w.emit(end)
	}()
	got := waitFor(t, w, func(ev Event) bool { return ev == end })
	want := []Event{{Name: name, Op: Create}, end}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The tests below use the real backends.

func TestIgnoreLive(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		for _, d := range []string{".git/objects", "node_modules/pkg", "src"} {
			if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w := newW(t, o)
		if err := w.Ignore(".git", "node_modules", "*~"); err != nil {
			t.Fatal(err)
		}
		if err := w.AddRecursive(dir); err != nil {
			t.Fatal(err)
		}
		for _, hook := range watchedHooks {
			for _, d := range []string{".git", "node_modules", "node_modules/pkg", "src"} {
				watched, known := hook(w.be, filepath.Join(dir, d))
				if known && watched != (d == "src") {
					t.Errorf("%s watched: %v", d, watched)
				}
			}
		}
		for _, f := range []string{".git/HEAD", ".git/objects/x", "node_modules/pkg/i.js", "src/a.go~", "b.txt~"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		os.MkdirAll(filepath.Join(dir, "src", "node_modules", "deep"), 0o755)
		want := filepath.Join(dir, "src", "a.go")
		if err := os.WriteFile(want, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		seen := waitFor(t, w, func(e Event) bool { return e.Name == want && e.Op.Has(Create) })
		seen = append(seen, drain(t, w, settle(w))...)
		for _, e := range seen {
			rel, _ := filepath.Rel(dir, e.Name)
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, "~") || strings.Contains(rel, ".git") || strings.Contains(rel, "node_modules") {
				t.Errorf("ignored path reported: %v", e)
			}
		}
	})
}

func TestDebounceAtomicSaveLive(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		target := filepath.Join(dir, "note.md")
		if err := os.WriteFile(target, []byte("v1"), 0o644); err != nil {
			t.Fatal(err)
		}
		opts := &Options{Debounce: 100 * time.Millisecond}
		if runtime.GOOS == "windows" {
			// FlushFileBuffers is slow on the windows-386 and
			// windows-arm64 runners: with 100 ms the temporary file's
			// events are delivered before the rename.
			opts.Debounce = time.Second
		}
		if o != nil {
			opts.PollInterval = o.PollInterval
		}
		w := newW(t, opts)
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(dir, ".note.md.tmp")
		// The longest time between two events of one path, as the
		// debouncer got them.
		var mu sync.Mutex
		var longest time.Duration
		last := map[string]time.Time{}
		w.deb.mu.Lock()
		w.deb.added = func(name string, at time.Time) {
			mu.Lock()
			defer mu.Unlock()
			if prev, ok := last[name]; ok {
				longest = max(longest, at.Sub(prev))
			}
			last[name] = at
		}
		w.deb.mu.Unlock()
		save := func() {
			t.Helper()
			f, err := os.Create(tmp)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 5; i++ {
				f.WriteString("line\n")
				f.Sync()
			}
			f.Close()
			if err := os.Rename(tmp, target); err != nil {
				t.Fatal(err)
			}
		}
		// A runner can stall for seconds, in the save or before the
		// backend reports a step of it. A path then has no event for a
		// quiet period and the save is rightly reported apart: save
		// again. Without such a pause it must be one Write.
		for try := 1; ; try++ {
			mu.Lock()
			longest = 0
			clear(last)
			mu.Unlock()
			save()
			seen := waitFor(t, w, func(e Event) bool { return e.Name == target })
			seen = append(seen, drain(t, w, settle(w)+opts.Debounce)...)
			want := []Event{{Name: target, Op: Write}}
			if reflect.DeepEqual(seen, want) {
				return
			}
			mu.Lock()
			pause := longest
			mu.Unlock()
			if pause < opts.Debounce || try == 5 {
				t.Fatalf("got %v, want %v (longest pause %v)", seen, want, pause)
			}
			t.Logf("try %d: a pause of %v split the save: %v", try, pause, seen)
		}
	})
}

func TestDebounceRenameLive(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
		if err := os.WriteFile(a, []byte("v1"), 0o644); err != nil {
			t.Fatal(err)
		}
		opts := &Options{Debounce: 50 * time.Millisecond}
		if o != nil {
			opts.PollInterval = o.PollInterval
		}
		w := newW(t, opts)
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(a, b); err != nil {
			t.Fatal(err)
		}
		seen := waitFor(t, w, func(e Event) bool { return e.Name == b })
		seen = append(seen, drain(t, w, settle(w)+opts.Debounce)...)
		want := []Event{{Name: a, Op: Rename}, {Name: b, Op: Create, From: a}}
		if !reflect.DeepEqual(seen, want) {
			t.Errorf("got %v, want %v", seen, want)
		}
	})
}

func TestSuppressLive(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		dir := t.TempDir()
		own, other := filepath.Join(dir, "settings.json"), filepath.Join(dir, "other.txt")
		w := newW(t, o)
		if err := w.Add(dir); err != nil {
			t.Fatal(err)
		}
		w.Suppress(own, testutil.Scale(5*time.Second))
		if err := os.WriteFile(own, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(settle(w))
		if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		seen := waitFor(t, w, func(e Event) bool { return e.Name == other })
		seen = append(seen, drain(t, w, settle(w))...)
		for _, e := range seen {
			if e.Name == own {
				t.Errorf("own write reported: %v", e)
			}
		}
	})
}
