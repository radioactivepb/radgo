package fswatch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// #564: on kqueue a directory renamed or moved below a recursive root
// kept the roots of its old name and of everything below it, which
// reported REMOVEs under names the directory no longer had and leaked
// descriptors. The kqueue backend cannot run here, so these tests cover
// its bookkeeping, which is portable: leftDirs, the scanner's left hook,
// dropTree and unrootFiles. The #523 tests run the backend on macOS.

func TestIssue564LeftDirs(t *testing.T) {
	// Real identities, so that the test builds and runs everywhere.
	tmp := t.TempDir()
	id := func(n int) fileID {
		p := filepath.Join(tmp, string(rune('0'+n)))
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		id := idOf(p, fi)
		if !id.valid() {
			t.Skip("no file identities on this system")
		}
		return id
	}
	id1, id2, id3, id4, id5, id6 := id(1), id(2), id(3), id(4), id(5), id(6)
	old := map[string]entry{
		"kept":     {dir: true, id: id1},
		"renamed":  {dir: true, id: id2},
		"replaced": {dir: true, id: id3},
		"nowfile":  {dir: true, id: id4},
		"file":     {id: id5},
		"noid":     {dir: true},
	}
	cur := map[string]entry{
		"kept":     {dir: true, id: id1},
		"new":      {dir: true, id: id2},
		"replaced": {dir: true, id: id6},
		"nowfile":  {id: id4},
		"noid":     {dir: true},
	}
	dir := filepath.Join("r", "d")
	want := []string{filepath.Join(dir, "nowfile"), filepath.Join(dir, "renamed"), filepath.Join(dir, "replaced")}
	if got := leftDirs(dir, old, cur); !slices.Equal(got, want) {
		t.Errorf("leftDirs = %v, want %v", got, want)
	}
	want = []string{filepath.Join(dir, "kept"), filepath.Join(dir, "noid"), filepath.Join(dir, "nowfile"),
		filepath.Join(dir, "renamed"), filepath.Join(dir, "replaced")}
	if got := leftDirs(dir, old, nil); !slices.Equal(got, want) {
		t.Errorf("leftDirs of a root that is gone = %v, want %v", got, want)
	}
}

// unrootFiles hands back exactly the descriptors no root needs any more.
func TestIssue564UnrootFiles(t *testing.T) {
	dir := t.TempDir()
	files, byFD := map[string]*watched{}, map[uintptr]*watched{}
	open := func(name string, roots ...string) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		wf := &watched{f: f, roots: map[string]bool{}}
		for _, r := range roots {
			wf.roots[r] = true
		}
		files[name], byFD[f.Fd()] = wf, wf
	}
	open("a", "root", "a")   // the entry of root and root a itself
	open("a-x", "a", "a-x")  // only roots that go
	open("a-x-f", "a-x")     // a file inside a-x
	open("b", "root", "b")   // untouched
	open("shared", "a", "b") // also needed by b
	stale := unrootFiles(files, byFD, []string{"a", "a-x"})
	var got []string
	for _, wf := range stale {
		got = append(got, filepath.Base(wf.f.Name()))
	}
	slices.Sort(got)
	if want := []string{"a-x", "a-x-f"}; !slices.Equal(got, want) {
		t.Errorf("stale = %v, want %v", got, want)
	}
	var left []string
	for p := range files {
		left = append(left, p)
	}
	slices.Sort(left)
	if want := []string{"a", "b", "shared"}; !slices.Equal(left, want) {
		t.Errorf("left in the table: %v, want %v", left, want)
	}
	if len(byFD) != len(files) {
		t.Errorf("byFD has %d entries, files %d", len(byFD), len(files))
	}
	if !files["a"].roots["root"] || files["a"].roots["a"] || !files["shared"].roots["b"] {
		t.Errorf("roots not updated: a %v, shared %v", files["a"].roots, files["shared"].roots)
	}
}

// The scanner's left hook, wired as the kqueue backend wires it, on a
// poller that never ticks: a rename and a move out of the tree end the
// roots of the old name before the parent's events are emitted, so the
// Create for the new name adds it afresh and no root is left under the
// old one.
func TestIssue564LeftHook(t *testing.T) {
	top := t.TempDir()
	root, outside := filepath.Join(top, "root"), filepath.Join(top, "outside")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, d := range []string{filepath.Join(a, "x", "y"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w := newW(t, &Options{PollInterval: time.Hour})
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	s := w.be.(*poller).scanner
	var calls [][]string
	s.left = func(dirs []string) {
		if n := len(w.events); n != 0 {
			t.Errorf("left called after %d events were emitted", n)
		}
		calls = append(calls, dirs)
		for _, d := range dirs {
			if w.belowRecursive(d) {
				s.dropTree(d)
			}
		}
	}

	mustRename(t, a, b)
	s.rescan(root)
	if want := [][]string{{a}}; !slices.EqualFunc(calls, want, slices.Equal) {
		t.Errorf("left called with %v, want %v", calls, want)
	}
	want := []string{root, b, filepath.Join(b, "x"), filepath.Join(b, "x", "y")}
	if got := s.paths(); !slices.Equal(got, want) {
		t.Errorf("roots after the rename:\n got %v\nwant %v", got, want)
	}
	var fromA bool
	for _, ev := range drain(t, w, 50*time.Millisecond) {
		if below(ev.Name, a) || (ev.Name == a && !ev.Op.Has(Rename)) {
			t.Errorf("event under the old name: %v", ev)
		}
		fromA = fromA || (ev.Name == b && ev.Op.Has(Create) && ev.From == a)
	}
	if !fromA {
		t.Errorf("no Create for %s from %s", b, a)
	}

	calls = nil
	mustRename(t, b, filepath.Join(outside, "b"))
	s.rescan(root)
	if got := s.paths(); !slices.Equal(got, []string{root}) {
		t.Errorf("roots after the move out: %v, want only %s", got, root)
	}
	for _, ev := range drain(t, w, 50*time.Millisecond) {
		if below(ev.Name, b) {
			t.Errorf("event from below the moved directory: %v", ev)
		}
	}

	// A root that is gone itself hands over what was below it.
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRecursive(sub); err != nil {
		t.Fatal(err)
	}
	calls = nil
	mustRename(t, sub, filepath.Join(outside, "sub"))
	s.rescan(sub)
	if want := [][]string{{filepath.Join(sub, "deep")}}; !slices.EqualFunc(calls, want, slices.Equal) {
		t.Errorf("left called with %v, want %v", calls, want)
	}
}

func TestIssue564DropTree(t *testing.T) {
	s := newScanner(nil)
	for _, p := range []string{"r", "r/a", "r/a/x", "r/ab", "r/b"} {
		p = filepath.FromSlash(p)
		s.roots[p] = &root{path: p, dir: true}
	}
	got := s.dropTree(filepath.FromSlash("r/a"))
	slices.Sort(got)
	if want := []string{filepath.FromSlash("r/a"), filepath.FromSlash("r/a/x")}; !slices.Equal(got, want) {
		t.Errorf("dropTree = %v, want %v", got, want)
	}
	if want := []string{"r", filepath.FromSlash("r/ab"), filepath.FromSlash("r/b")}; !slices.Equal(s.paths(), want) {
		t.Errorf("left: %v, want %v", s.paths(), want)
	}
}

// A directory deleted below a recursive root is still reported with what
// was in it: only a directory that was moved has its watches dropped
// without a word (on kqueue, by its descriptor's link count).
func TestIssue564DeleteStillReported(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		a := filepath.Join(root, "a")
		x := filepath.Join(a, "x")
		if err := os.MkdirAll(x, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(x, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		w := newW(t, o)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(a); err != nil {
			t.Fatal(err)
		}
		var gotA, gotX bool
		for _, ev := range drain(t, w, settle(w)) {
			gotA = gotA || (ev.Name == a && ev.Op.Has(Remove))
			gotX = gotX || (ev.Name == x && ev.Op.Has(Remove))
		}
		if !gotA || !gotX {
			t.Errorf("Remove of %s reported: %v, of %s: %v; want both", a, gotA, x, gotX)
		}
		if got := watchedPaths(t, w); !slices.Equal(got, []string{root}) {
			t.Errorf("watched after the delete: %v, want only %s", got, root)
		}
	})
}
