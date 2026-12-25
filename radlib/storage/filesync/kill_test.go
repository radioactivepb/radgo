package filesync

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// These variables make TestKillModel run longer or elsewhere:
//
//   - RADLIB_FILESYNC_KILL is how long it runs, such as 10m;
//   - RADLIB_FILESYNC_SEED is the first world, to repeat one;
//   - RADLIB_FILESYNC_DIRS are the folders in which it makes folder A and
//     folder B, with a filepath.ListSeparator between them. They may be on
//     other file systems, also on a small one that gets full.
const (
	killEnv  = "RADLIB_FILESYNC_KILL"
	childEnv = "RADLIB_FILESYNC_CHILD"
)

// killWorld is two real folders, users who work in them, and a sync in a
// process of its own. Every version that is saved is another one, and names
// its own length and checksum. So it can be told what is lost or damaged.
type killWorld struct {
	t    *testing.T
	r    *rand.Rand
	base [2]string // holds the folder "tree", and "out" for what users take out of it
	dir  string    // for the state and what links point to
	keep time.Duration
	n    int
	log  []string

	saved map[string]bool
	gone  map[string]bool // the user replaced or deleted it, knowing what it was
	dead  map[string]bool // gone from both folders after a sync that ended
	part  bool            // users wrote files bit by bit while a sync ran
	busy  bool            // a sync runs
	saves int64           // for file times, where they are coarse
	big   int             // the largest file
	fulls int             // syncs that found a disk full
}

func (w *killWorld) logf(f string, a ...any) { w.log = append(w.log, fmt.Sprintf(f, a...)) }

func (w *killWorld) fatalf(f string, a ...any) {
	w.t.Helper()
	log := w.log[max(0, len(w.log)-150):]
	w.t.Fatalf("%s\nlog:\n  %s\nA:\n%sB:\n%s", fmt.Sprintf(f, a...), strings.Join(log, "\n  "), w.show(A), w.show(B))
}

func (w *killWorld) show(side Side) string {
	var b strings.Builder
	files := w.files(side, true)
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(p, oldName) && strings.HasSuffix(p, "/") {
			continue
		}
		fmt.Fprintf(&b, "  %q = %.24q\n", p, files[p])
	}
	return b.String()
}

func (w *killWorld) tree(side Side) string { return filepath.Join(w.base[side], "tree") }

func (w *killWorld) at(side Side, p string) string {
	return filepath.Join(w.tree(side), filepath.FromSlash(p))
}

// version makes a content that was not there before.
func (w *killWorld) version() string {
	w.n++
	size := w.r.Intn(40)
	if w.r.Intn(6) == 0 {
		size = w.r.Intn(w.big)
	}
	body := strings.Repeat(string(rune('a'+w.r.Intn(26))), size)
	return fmt.Sprintf("v%d %d %08x\n%s", w.n, size, crc32.ChecksumIEEE([]byte(body)), body)
}

// whole reports whether a content is one that version made.
func whole(c string) bool {
	head, body, ok := strings.Cut(c, "\n")
	var n, size int
	var sum uint32
	if _, err := fmt.Sscanf(head, "v%d %d %x", &n, &size, &sum); !ok || err != nil {
		return false
	}
	return size == len(body) && sum == crc32.ChecksumIEEE([]byte(body))
}

// files returns the contents by path, "" for a folder. With all it has the
// files of the sync too.
func (w *killWorld) files(side Side, all bool) map[string]string {
	out := map[string]string{}
	root := w.tree(side)
	filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || path == root || isSidecar(path) {
			return nil
		}
		if isReserved(e.Name()) && !all {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		switch {
		case e.IsDir():
			out[rel+"/"] = ""
		case e.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				b = []byte("(" + err.Error() + ")")
			}
			out[rel] = string(b)
		default:
			out[rel] = "(" + e.Type().String() + ")"
		}
		return nil
	})
	return out
}

func (w *killWorld) pick(side Side, dir bool) string {
	var list []string
	root := w.tree(side)
	filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		if isReserved(e.Name()) {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if e.IsDir() == dir && (dir || e.Type().IsRegular()) {
			rel, _ := filepath.Rel(root, path)
			list = append(list, filepath.ToSlash(rel))
		}
		return nil
	})
	if len(list) == 0 {
		return ""
	}
	slices.Sort(list)
	return list[w.r.Intn(len(list))]
}

// killNames has names that some file systems take for the same.
var killNames = []string{"a", "A", "b.txt", "caf\u00e9", "cafe\u0301", "CAF\u00c9", "with space", "-x", "d", "D", "e%20", "\u65e5\u672c"}

func (w *killWorld) newPath(side Side) string {
	dir := ""
	if w.r.Intn(3) > 0 {
		dir = w.pick(side, true)
	}
	if strings.Count(dir, "/") > 3 {
		dir = ""
	}
	return join(dir, killNames[w.r.Intn(len(killNames))])
}

// takeOut moves p out of the folder in one step. So the user, who works while
// a sync does, knows for certain what it was that went.
func (w *killWorld) takeOut(side Side, p string) (string, error) {
	w.n++
	out := filepath.Join(w.base[side], "out", strconv.Itoa(w.n))
	return out, os.Rename(w.at(side, p), out)
}

// lose notes what was in something taken out, and removes it. The sync may
// still work in a folder that it had open.
func (w *killWorld) lose(out string) {
	try := func() error {
		return filepath.WalkDir(out, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil {
				w.gone[string(b)] = true
			}
			return err
		})
	}
	err := try()
	for i := 0; i < 50 && err != nil; i++ {
		time.Sleep(time.Millisecond)
		err = try()
	}
	for i := 0; i < 50 && (err != nil || i == 0); i++ {
		if err = os.RemoveAll(out); err != nil {
			time.Sleep(time.Millisecond)
		}
	}
	if err != nil {
		w.t.Fatal(err)
	}
}

// create saves a content as a new file.
func (w *killWorld) create(side Side, p, c string, perm fs.FileMode) error {
	f, err := os.OpenFile(w.at(side, p), os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	return w.fill(f, c)
}

// fill writes a version to f and closes it.
func (w *killWorld) fill(f *os.File, c string) error {
	defer f.Close()
	if w.busy {
		w.part = true
	}
	for rest := c; rest != ""; {
		n := len(rest)
		if w.busy && w.r.Intn(2) == 0 {
			n = 1 + w.r.Intn(n)
		}
		if _, err := f.WriteString(rest[:n]); err != nil {
			w.part = true // the disk is full, and a part stays
			return err
		}
		rest = rest[n:]
	}
	if w.saves > 0 {
		w.saves += 2
		setModTime(f, time.Unix(w.saves, 0))
	}
	w.saved[c] = true
	return nil
}

// act does one thing that a user might do.
func (w *killWorld) act(side Side) {
	file := w.pick(side, false)
	switch k := w.r.Intn(20); {
	case k < 6 || file == "":
		p, c := w.newPath(side), w.version()
		perm := []fs.FileMode{0o644, 0o600, 0o755, 0o444}[w.r.Intn(4)]
		w.logf("%v: new %q = %.10q: %v", side, p, c, w.create(side, p, c, perm))
	case k < 9:
		// As most programs save: in another file, which then takes the name.
		c := w.version()
		out, err := w.takeOut(side, file)
		if err != nil {
			return
		}
		w.lose(out)
		w.logf("%v: save %q = %.10q: %v", side, file, c, w.create(side, file, c, 0o644))
	case k < 11:
		// In place. While a sync runs, that may be in a file that it has just
		// replaced. Then it has to notice, unless it keeps no old versions.
		if w.busy && (w.keep < 0 || runtime.GOOS == "windows") {
			return
		}
		f, err := os.OpenFile(w.at(side, file), os.O_RDWR, 0)
		if err != nil {
			return
		}
		old, err := io.ReadAll(f)
		if err != nil {
			w.t.Fatal(err)
		}
		c := w.version()
		w.gone[string(old)] = true
		f.Truncate(0)
		f.Seek(0, io.SeekStart)
		w.logf("%v: write %q = %.10q: %v", side, file, c, w.fill(f, c))
	case k < 13:
		out, err := w.takeOut(side, file)
		w.logf("%v: delete %q: %v", side, file, err)
		if err == nil {
			w.lose(out)
		}
	case k < 15:
		w.rename(side, file)
	case k == 15:
		p := w.newPath(side)
		w.logf("%v: mkdir %q: %v", side, p, os.Mkdir(w.at(side, p), 0o755))
	case k == 16:
		if p := w.pick(side, true); p != "" {
			q := w.newPath(side)
			// It does not replace a folder with something in it, or a file.
			w.logf("%v: rename folder %q to %q: %v", side, p, q, renameFolder(w.at(side, p), w.at(side, q)))
		}
	case k == 17:
		if p := w.pick(side, true); p != "" && w.r.Intn(3) == 0 {
			out, err := w.takeOut(side, p)
			w.logf("%v: delete folder %q: %v", side, p, err)
			if err == nil {
				w.lose(out)
			}
		}
	case k == 18:
		mode := []fs.FileMode{0o600, 0o755, 0o444, 0o666}[w.r.Intn(4)]
		w.logf("%v: chmod %q %v: %v", side, file, mode, os.Chmod(w.at(side, file), mode))
	case k == 19:
		p := w.newPath(side)
		to := []string{"nowhere", filepath.Join(w.dir, "outside"), filepath.Join(w.dir, "outside", "file"), w.tree(side.other())}[w.r.Intn(4)]
		err := os.Symlink(to, w.at(side, p))
		w.logf("%v: link %q to %s: %v", side, p, to, err)
	}
}

func (w *killWorld) rename(side Side, p string) {
	out, err := w.takeOut(side, p)
	if err != nil {
		return
	}
	q := w.newPath(side)
	if w.r.Intn(3) == 0 {
		// Over another file.
		if old, err := w.takeOut(side, q); err == nil {
			w.logf("%v: over %q", side, q)
			w.lose(old)
		}
	}
	// A link does not replace anything that the sync puts there just now.
	if err = os.Link(out, w.at(side, q)); err != nil && !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(w.at(side, q)); lerr != nil && !w.busy {
			err = os.Rename(out, w.at(side, q)) // where there are no links
			out = ""
		}
	}
	w.logf("%v: rename %q to %q: %v", side, p, q, err)
	switch {
	case out == "" && err == nil:
	case err != nil:
		w.lose(out)
	default:
		os.Remove(out)
	}
}

// newKillWorld makes the folders.
func newKillWorld(t *testing.T, seed int64) *killWorld {
	w := &killWorld{t: t, r: rand.New(rand.NewSource(seed)), dir: tempDir(t), big: 300_000,
		saved: map[string]bool{}, gone: map[string]bool{}, dead: map[string]bool{}}
	if w.r.Intn(4) == 0 {
		w.keep = -1
	}
	in := filepath.SplitList(os.Getenv("RADLIB_FILESYNC_DIRS"))
	for i := range w.base {
		w.base[i] = filepath.Join(w.dir, Side(i).String())
		if i < len(in) {
			d, err := os.MkdirTemp(in[i], "kill")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(d) })
			w.base[i] = d
		}
		for _, d := range []string{"tree", "out"} {
			if err := os.MkdirAll(filepath.Join(w.base[i], d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if coarseTimes(t, w.base[i]) || !realChangeTimes(realDisk{dir: w.base[i]}) {
			w.saves = 1.6e9
		}
	}
	if err := os.Mkdir(filepath.Join(w.dir, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "outside", "file"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	return w
}

func killSyncer(a, b, state string, keep time.Duration) (*Syncer, error) {
	fa, err := Dir(a, nil)
	if err != nil {
		return nil, err
	}
	fb, err := Dir(b, nil)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		s, err := New(fa, fb, state, &Options{MaxDeletes: -1, MaxReplaces: -1, KeepOld: keep})
		if !errors.Is(err, kv.ErrLocked) || i == 100 {
			return s, err
		}
		// Linux can take a moment to drop the lock of a process that was killed.
		time.Sleep(10 * time.Millisecond)
	}
}

// syncAll is Sync for a user who agrees to every deletion.
func syncAll(s *Syncer) (done []Action, res *Result, err error) {
	for range 5 {
		p, err := s.Plan(context.Background())
		if err != nil {
			return done, nil, err
		}
		p.AllowDeletes = true
		res, err = s.Apply(context.Background(), p)
		done = append(done, res.Done...)
		if err != nil || !p.Recovery {
			return done, res, err
		}
	}
	return done, res, err
}

// TestKillModelChild is the process that TestKillModel kills.
func TestKillModelChild(t *testing.T) {
	args := strings.Split(os.Getenv(childEnv), "\n")
	if len(args) != 5 {
		t.Skip("run by TestKillModel")
	}
	go func() { // it must not outlive its parent
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	keep, _ := strconv.Atoi(args[3])
	ops, _ := strconv.Atoi(args[4])
	stateOptions = &kv.Options{NoSync: true} // the system lives on
	s, err := killSyncer(args[0], args[1], args[2], time.Duration(keep))
	if err != nil {
		fmt.Println("error", err)
		os.Exit(1)
	}
	if ops >= 0 {
		// Killed between two steps.
		step := func() error {
			if ops--; ops < 0 {
				p, err := os.FindProcess(os.Getpid())
				if err == nil {
					p.Kill()
				}
				select {}
			}
			return nil
		}
		s.wrap = func(_ Side, t tree) tree { return hookTree{t, func(string, ...string) error { return step() }} }
		s.beforeCommit = step
	}
	fmt.Println("ready")
	for {
		_, _, err := syncAll(s)
		if err != nil && !errors.Is(err, ErrIncomplete) && !errors.Is(err, ErrDiskFull) {
			fmt.Println("error", err)
		} else {
			fmt.Println("synced")
		}
	}
}

// killed runs a sync in another process, lets the users work with it if edits
// is set, and kills it.
func (w *killWorld) killed(edits bool) {
	ops := -1
	if w.r.Intn(2) == 0 {
		ops = w.r.Intn(1 + w.r.Intn(400))
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestKillModelChild$", "-test.v")
	cmd.Env = append(os.Environ(), childEnv+"="+strings.Join([]string{w.tree(A), w.tree(B),
		filepath.Join(w.dir, "state"), strconv.Itoa(int(w.keep)), strconv.Itoa(ops)}, "\n"))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := cmd.StdinPipe(); err != nil {
		w.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	var errs []string
	ready, ended := make(chan bool), make(chan bool)
	go func() {
		defer close(ended)
		for sc := bufio.NewScanner(out); sc.Scan(); {
			switch line := sc.Text(); {
			case line == "ready":
				close(ready)
			case strings.HasPrefix(line, "error"):
				errs = append(errs, line)
			}
		}
	}()
	select {
	case <-ready:
	case <-ended:
	case <-time.After(time.Minute):
	}
	w.busy = true
	end := time.Now().Add(time.Duration(w.r.Intn(1+w.r.Intn(60_000))) * time.Microsecond)
	for edits && time.Now().Before(end) {
		w.act(Side(w.r.Intn(2)))
		time.Sleep(time.Duration(w.r.Intn(2000)) * time.Microsecond)
	}
	if !edits {
		time.Sleep(time.Until(end))
		if ops >= 0 { // it ends by itself, unless there is little to do
			select {
			case <-ended:
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	cmd.Process.Kill()
	<-ended
	cmd.Wait()
	w.busy = false
	w.logf("killed (step %d) %v", ops, errs)
	if len(errs) > 0 {
		w.fatalf("the sync said %v", errs)
	}
	// Whatever has a name is whole.
	for side := range w.base {
		for p, c := range w.files(Side(side), false) {
			if !strings.HasSuffix(p, "/") && !strings.HasPrefix(c, "(") && !w.part && !w.saved[c] {
				w.fatalf("%v %q is damaged after the kill: %.40q", Side(side), p, c)
			}
		}
	}
}

// settle syncs until nothing is left to do.
func (w *killWorld) settle(s *Syncer) *Result {
	for i := 0; ; i++ {
		done, res, err := syncAll(s)
		w.logf("sync: %v %v", done, err)
		switch {
		case errors.Is(err, ErrDiskFull) && i < 200:
			// The user makes room.
			w.fulls++
			for i := range w.base {
				if p := w.pick(Side(i), false); p != "" {
					if out, err := w.takeOut(Side(i), p); err == nil {
						w.logf("%v: delete %q to make room", Side(i), p)
						w.lose(out)
					}
				}
			}
			if s.opt.KeepOld >= 0 {
				for i := range w.base {
					os.RemoveAll(w.at(Side(i), oldName))
				}
			}
			continue
		case err != nil && !errors.Is(err, ErrIncomplete):
			w.fatalf("Sync: %v", err)
		case err == nil && len(done) == 0:
			return res
		case i >= 5 && i < 12:
			time.Sleep(300 * time.Millisecond) // FUSE has some things from a cache for a second
		case i >= 12 && !errors.Is(err, ErrDiskFull) || i >= 220:
			w.fatalf("does not settle: %v", err)
		}
	}
}

func (w *killWorld) check() {
	s, err := killSyncer(w.tree(A), w.tree(B), filepath.Join(w.dir, "state"), w.keep)
	if err != nil {
		w.fatalf("New: %v", err)
	}
	defer s.Close()
	links := [2][]string{w.linked(A), w.linked(B)}
	w.settle(s)
	fold := func(list []string) []string { // a folder may get another spelling
		list = strings.Split(strings.ToLower(strings.Join(list, "\n")), "\n")
		slices.Sort(list)
		return list
	}
	for i, list := range links {
		if now := w.linked(Side(i)); !slices.Equal(fold(now), fold(list)) {
			w.fatalf("the links of %v were %q and are %q", Side(i), list, now)
		}
	}
	links = [2][]string{w.linked(A), w.linked(B)}
	// What a link hides on the other side can be compared only without it.
	if len(links[A])+len(links[B]) > 0 && w.r.Intn(2) == 0 {
		for i, list := range links {
			for _, p := range list {
				os.Remove(w.at(Side(i), p))
			}
		}
		w.logf("links removed")
		links = [2][]string{}
	}
	res := w.settle(s)
	for _, p := range res.Skipped {
		if !errors.Is(p, ErrLink) && !errors.Is(p, ErrNameClash) && (!errors.Is(p, ErrNotEmpty) || len(links[A])+len(links[B]) == 0) {
			w.fatalf("skipped: %v", p)
		}
	}
	a, b := w.files(A, false), w.files(B, false)
	if len(res.Skipped) == 0 && !maps.Equal(a, b) {
		w.fatalf("the folders differ")
	}
	live := map[string]bool{}
	for _, m := range []map[string]string{a, b} {
		for p, c := range m {
			if strings.HasSuffix(p, "/") || strings.HasPrefix(c, "(L") {
				continue
			}
			live[c] = true
			if !whole(c) && !w.part {
				w.fatalf("%q is damaged: %.40q", p, c)
			}
			if w.dead[c] && c != "" {
				w.fatalf("%q came back: %.40q", p, c)
			}
		}
	}
	for c := range w.saved {
		if !live[c] && !w.gone[c] {
			w.fatalf("LOST: %.24q", c)
		}
		if !live[c] {
			w.dead[c] = true
			delete(w.saved, c)
			delete(w.gone, c)
		}
	}
	for i := range w.base {
		for p := range w.files(Side(i), true) {
			if _, _, mark := cutMark(filepath.Base(p)); strings.Contains(p, reserved) && !mark && !strings.HasPrefix(p, oldName) {
				w.fatalf("left over in %v: %q", Side(i), p)
			}
		}
	}
	if c, err := os.ReadFile(filepath.Join(w.dir, "outside", "file")); err != nil || string(c) != "outside" {
		w.fatalf("a link was followed: %q %v", c, err)
	}
	if list, _ := os.ReadDir(filepath.Join(w.dir, "outside")); len(list) != 1 {
		w.fatalf("a link was followed: %v", list)
	}
}

// linked returns the links of a side.
func (w *killWorld) linked(side Side) (list []string) {
	for p, c := range w.files(side, false) {
		if strings.HasPrefix(c, "(L") {
			list = append(list, p)
		}
	}
	slices.Sort(list)
	return list
}

// TestKillModel kills syncs of real folders again and again, while users work in
// both. What they saved must stay, whole, and the folders must be the same in
// the end.
func TestKillModel(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "ios" {
		t.Skip("no other processes")
	}
	old := stateOptions
	stateOptions = &kv.Options{NoSync: true}
	defer func() { stateOptions = old }()
	long, err := time.ParseDuration(os.Getenv(killEnv))
	if err != nil {
		if long = 4 * time.Second; testing.Short() {
			long = time.Second
		}
	}
	seed, err := strconv.ParseInt(os.Getenv("RADLIB_FILESYNC_SEED"), 10, 64)
	if err != nil {
		seed = time.Now().UnixNano() % 1e9
	}
	for end := time.Now().Add(long); time.Now().Before(end); seed++ {
		ok := t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			w := newKillWorld(t, seed)
			for range 6 {
				for range w.r.Intn(12) {
					w.act(Side(w.r.Intn(2)))
				}
				edits := w.r.Intn(2) == 0
				for range 1 + w.r.Intn(3) {
					w.killed(edits)
				}
				w.check()
			}
			t.Logf("%d versions, disk full %d times", w.n, w.fulls)
		})
		if !ok {
			return
		}
	}
}
