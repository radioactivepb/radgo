//go:build linux

package fswatch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"syscall"
	"testing"
	"time"
)

// paths lists the watched paths, for watchedPaths. It also checks that
// the two tables agree.
func (in *inotify) paths() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	var out []string
	for p, wd := range in.path {
		if !slices.Contains(in.wd[wd], p) {
			out = append(out, "path without descriptor: "+p)
		}
		out = append(out, p)
	}
	n := 0
	for wd, ps := range in.wd {
		n += len(ps)
		if _, ok := in.id[wd]; !ok || len(ps) == 0 {
			out = append(out, "descriptor without identity or paths")
		}
	}
	if n != len(in.path) || len(in.id) != len(in.wd) || len(in.dir) != len(in.wd) {
		out = append(out, "tables disagree")
	}
	sort.Strings(out)
	return out
}

// A directory given to Add keeps reporting under the name it was added
// with after a rename, as the package doc says, also when its parent is
// watched: only directories below a recursive root are followed.
func TestIssue523DirectWatchKeepsName(t *testing.T) {
	top := t.TempDir()
	sub, sub2 := filepath.Join(top, "sub"), filepath.Join(top, "sub2")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	w := newW(t, nil)
	for _, p := range []string{top, sub} {
		if err := w.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	mustRename(t, sub, sub2)
	renames := 0
	for _, ev := range drain(t, w, settle(w)) {
		if ev.Name == sub && ev.Op.Has(Rename) {
			renames++
		}
	}
	if renames != 2 { // from the parent's watch and from its own
		t.Errorf("%d Rename events for %s, want 2", renames, sub)
	}
	if err := os.WriteFile(filepath.Join(sub2, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := drain(t, w, settle(w))
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.Name == filepath.Join(sub, "f") && ev.Op.Has(Create) }) {
		t.Errorf("no Create under the name given to Add: %v", evs)
	}
	if err := w.Remove(sub); err != nil {
		t.Errorf("Remove under the name given to Add: %v", err)
	}
}

// Two recursive roots that are two names of one tree (#239's shared
// descriptor): a rename is followed under both.
func TestIssue523TwoNamesOneTree(t *testing.T) {
	top := t.TempDir()
	root, link := filepath.Join(top, "root"), filepath.Join(top, "link")
	if err := os.MkdirAll(filepath.Join(root, "a", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	w := newW(t, nil)
	for _, p := range []string{root, link} {
		if err := w.AddRecursive(p); err != nil {
			t.Fatal(err)
		}
	}
	mustRename(t, filepath.Join(root, "a"), filepath.Join(root, "b"))
	drain(t, w, settle(w))
	want := []string{
		link, filepath.Join(link, "b"), filepath.Join(link, "b", "x"),
		root, filepath.Join(root, "b"), filepath.Join(root, "b", "x"),
	}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched:\n got %v\nwant %v", got, want)
	}
	if err := os.WriteFile(filepath.Join(root, "b", "x", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ev := range drain(t, w, settle(w)) {
		if ev.Op.Has(Create) {
			names = append(names, ev.Name)
		}
	}
	sort.Strings(names)
	if want := []string{filepath.Join(link, "b", "x", "f"), filepath.Join(root, "b", "x", "f")}; !slices.Equal(names, want) {
		t.Errorf("Create events:\n got %v\nwant %v", names, want)
	}
	if err := w.Remove(link); err != nil {
		t.Fatal(err)
	}
	want = []string{root, filepath.Join(root, "b"), filepath.Join(root, "b", "x")}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched after Remove(link):\n got %v\nwant %v", got, want)
	}
	if err := w.Remove(root); err != nil {
		t.Fatal(err)
	}
	if got := watchedPaths(t, w); len(got) != 0 {
		t.Errorf("watched after both were removed: %v", got)
	}
}

// handTest is an inotify backend whose events the test reads and hands
// to handle itself, so it can change the disk between an event and its
// handling.
type handTest struct {
	w  *Watcher
	in *inotify
}

func newHandTest(t *testing.T) *handTest {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	w := &Watcher{events: make(chan Event, 128), errors: make(chan error, 8), done: make(chan struct{}),
		recursive: map[string]bool{}, roots: map[string]bool{}}
	w.Events, w.Errors = w.events, w.errors
	in := &inotify{w: w, f: os.NewFile(uintptr(fd), "inotify"),
		wd: map[int][]string{}, path: map[string]int{}, dir: map[int]bool{}, id: map[int]fileID{}}
	w.be = in
	t.Cleanup(func() { in.f.Close() })
	return &handTest{w, in}
}

// pump handles the queued events. With paired, the events of one read
// share a table of moves, as in loop; otherwise each event gets an empty
// one, as if every event came in a read of its own.
func (h *handTest) pump(t *testing.T, paired bool) {
	t.Helper()
	buf := make([]byte, 64<<10)
	for {
		h.in.f.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, err := h.in.f.Read(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		moves := map[uint32]moveFrom{}
		for off := 0; off+syscall.SizeofInotifyEvent <= n; {
			wd := int(int32(binary.NativeEndian.Uint32(buf[off:])))
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			cookie := binary.NativeEndian.Uint32(buf[off+8:])
			nlen := int(binary.NativeEndian.Uint32(buf[off+12:]))
			off += syscall.SizeofInotifyEvent
			name := buf[off : off+nlen]
			off += nlen
			for i, c := range name {
				if c == 0 {
					name = name[:i]
					break
				}
			}
			if !paired {
				clear(moves)
			}
			h.in.handle(wd, mask, cookie, string(name), moves)
		}
	}
}

// events returns the events delivered so far.
func (h *handTest) events() []Event {
	var evs []Event
	for len(h.w.events) > 0 {
		evs = append(evs, <-h.w.events)
	}
	return evs
}

// When the two halves of a move arrive in separate reads they are not
// paired, and the new name is added next to the old one. The
// IN_MOVE_SELF that follows drops the old name. The test feeds the
// events to handle one at a time, each with an empty table of moves.
func TestIssue523UnpairedMove(t *testing.T) {
	h := newHandTest(t)
	w := h.w
	pump := func() { h.pump(t, false) }
	events := h.events

	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	if err := os.MkdirAll(filepath.Join(a, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	mustRename(t, a, b)
	pump()
	for _, ev := range events() {
		if ev.Name == b && ev.Op.Has(Rename) {
			t.Errorf("the new name is reported renamed away: %v", ev)
		}
	}
	want := []string{root, b, filepath.Join(b, "x")}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched:\n got %v\nwant %v", got, want)
	}
	if err := os.WriteFile(filepath.Join(b, "x", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pump()
	evs := events()
	if len(evs) == 0 {
		t.Error("no events for the new file")
	}
	for _, ev := range evs {
		if ev.Name != filepath.Join(b, "x", "f") {
			t.Errorf("unexpected event: %v", ev)
		}
	}
}

// moved renames the paths of a directory followed through a rename at
// once. Without it the new name is added next to the old one and only
// the IN_MOVE_SELF that follows drops the old name, and only if the old
// name no longer leads to the directory: here a symbolic link made at the
// old name before the events are handled still does, and every later
// event would be reported under both names.
func TestIssue523MovedRenamesPaths(t *testing.T) {
	h := newHandTest(t)
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	if err := os.MkdirAll(filepath.Join(a, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	mustRename(t, a, b)
	if err := os.Symlink("b", a); err != nil {
		t.Fatal(err)
	}
	h.pump(t, true)
	h.events()
	want := []string{root, b, filepath.Join(b, "x")}
	if got := watchedPaths(t, h.w); !slices.Equal(got, want) {
		t.Errorf("watched:\n got %v\nwant %v", got, want)
	}
	f := filepath.Join(b, "x", "f")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.pump(t, true)
	evs := h.events()
	if len(evs) == 0 {
		t.Error("no events for the new file")
	}
	for _, ev := range evs {
		if ev.Name != f {
			t.Errorf("unexpected event: %v", ev)
		}
	}
}

// A directory renamed onto the name of an empty watched directory takes
// that name over.
func TestIssue523RenameOverDir(t *testing.T) {
	// os.Rename refuses a directory as the new name; the system call
	// replaces an empty one.
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
		for _, d := range []string{filepath.Join(a, "x"), b} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w := newW(t, o)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Rename(a, b); err != nil {
			t.Fatal(err)
		}
		drain(t, w, settle(w))
		want := []string{root, b, filepath.Join(b, "x")}
		if got := watchedPaths(t, w); !slices.Equal(got, want) {
			t.Errorf("watched:\n got %v\nwant %v", got, want)
		}
		writeAndCount(t, w, filepath.Join(b, "x", "f"), a)
	})
}

// After any run of directories being made, moved inside the tree, moved
// out and back in, and removed, the watched paths are the directories on
// disk. The changes are made faster than the watcher reads them.
func TestIssue523RandomMoves(t *testing.T) {
	diskDirs := func(root string) []string {
		var out []string
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				out = append(out, p)
			}
			return nil
		})
		sort.Strings(out)
		return out
	}
	for seed := int64(1); seed <= 4; seed++ {
		rng := rand.New(rand.NewSource(seed))
		top := t.TempDir()
		root, outside := filepath.Join(top, "root"), filepath.Join(top, "outside")
		for _, d := range []string{root, outside} {
			if err := os.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w := newW(t, nil)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		go func() {
			for range w.Events {
			}
		}()
		go func() {
			for range w.Errors {
			}
		}()
		for n := 0; n < 300; n++ {
			dirs := diskDirs(root)
			d := dirs[rng.Intn(len(dirs))]
			switch op := rng.Intn(10); {
			case op < 3:
				os.MkdirAll(filepath.Join(d, fmt.Sprint("d", n), fmt.Sprint("e", n)), 0o755)
			case d == root:
			case op < 7: // may fail: into itself
				os.Rename(d, filepath.Join(dirs[rng.Intn(len(dirs))], fmt.Sprint("r", n)))
			case op == 7:
				os.Rename(d, filepath.Join(outside, fmt.Sprint("o", n)))
			case op == 8:
				if out, _ := os.ReadDir(outside); len(out) > 0 {
					os.Rename(filepath.Join(outside, out[rng.Intn(len(out))].Name()), filepath.Join(d, fmt.Sprint("i", n)))
				}
			default:
				os.RemoveAll(d)
			}
			if rng.Intn(4) == 0 {
				time.Sleep(time.Duration(rng.Intn(3)) * time.Millisecond)
			}
		}
		var got, want []string
		for range 100 {
			time.Sleep(50 * time.Millisecond)
			if got, want = watchedPaths(t, w), diskDirs(root); slices.Equal(got, want) {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("seed %d: watched paths differ from the tree:\n got %v\nwant %v", seed, got, want)
		}
		if err := w.Remove(root); err != nil {
			t.Fatal(err)
		}
		if got := watchedPaths(t, w); len(got) != 0 {
			t.Errorf("seed %d: still watched after Remove: %v", seed, got)
		}
		w.Close()
	}
}
