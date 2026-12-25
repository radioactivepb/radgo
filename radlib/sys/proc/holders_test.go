//go:build linux || darwin

package proc

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const holdEnv = "RADLIB_PROC_TEST_HOLD"

// holdVerbs are the things the helper can do beyond holding files.
var holdVerbs = map[string]func(){}

// TestHoldersHelper is not a test: started by holdStart, it holds what
// its arguments say (open PATH, map PATH), says "ready" and waits for its
// input to close.
func TestHoldersHelper(t *testing.T) {
	if os.Getenv(holdEnv) == "" {
		t.Skip("helper process of the Holders tests")
	}
	fail := func(err error) {
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(2)
		}
	}
	var held []*os.File // a File that is collected gets closed
	args := flag.Args()
	for len(args) > 0 {
		if verb := holdVerbs[args[0]]; verb != nil {
			verb()
			args = args[1:]
			continue
		}
		f, err := os.Open(args[1])
		fail(err)
		if args[0] == "map" {
			_, err = syscall.Mmap(int(f.Fd()), 0, 1, syscall.PROT_READ, syscall.MAP_SHARED)
			fail(err)
			fail(f.Close()) // only the mapping holds it now
		} else {
			held = append(held, f)
		}
		args = args[2:]
	}
	time.AfterFunc(procHelperLife, func() { os.Exit(3) })
	fmt.Println("ready")
	io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(held)
	os.Exit(0)
}

// holdStart starts a helper in the folder cwd and waits until it holds
// what args say. prepare, if not nil, may change the command first.
func holdStart(t *testing.T, cwd string, prepare func(*exec.Cmd), args ...string) int {
	t.Helper()
	c := exec.Command(os.Args[0], append([]string{"-test.run=^TestHoldersHelper$", "--"}, args...)...)
	c.Dir = cwd
	c.Env = append(os.Environ(), holdEnv+"=1")
	if prepare != nil {
		prepare(c)
	}
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Skip("cannot start the helper:", err)
	}
	t.Cleanup(func() {
		in.Close()
		c.Process.Kill()
		c.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		t.Fatalf("helper said %q, %v", line, err)
	}
	return c.Process.Pid
}

// holdDir returns a new folder by its resolved path.
func holdDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func holdFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("held"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// holdPaths returns the paths Holders gave for pid, or nil.
func holdPaths(holders []Holder, pid int) []string {
	for _, h := range holders {
		if h.PID == pid {
			return h.Paths
		}
	}
	return nil
}

func holdersOf(t *testing.T, dir string) ([]Holder, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	holders, complete, err := Holders(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	return holders, complete
}

func TestHolders(t *testing.T) {
	root := holdDir(t)
	dir := filepath.Join(root, "busy")
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	open := holdFile(t, filepath.Join(dir, "open.txt"))
	mapped := holdFile(t, filepath.Join(dir, "lib", "mapped"))
	odd := holdFile(t, filepath.Join(dir, "lib", "two  words\nand a line"))
	// A file that really is named as the kernel marks a removed one.
	named := holdFile(t, filepath.Join(dir, "kept (deleted)"))
	namedMap := holdFile(t, filepath.Join(dir, "mapped (deleted)"))
	gone := holdFile(t, filepath.Join(dir, "gone"))
	goneMap := holdFile(t, filepath.Join(dir, "gone-mapped"))
	// Its name starts like dir's, and it is not below dir.
	beside := holdFile(t, filepath.Join(root, "busy-not", "file"))

	pid := holdStart(t, sub, nil,
		"open", open, "open", open, "map", mapped, "map", odd, "map", open,
		"open", named, "map", namedMap, "open", gone, "map", goneMap, "open", beside)
	other := holdStart(t, root, nil, "open", beside)
	for _, p := range []string{gone, goneMap} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	own, err := os.Open(open) // the caller is left out
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()

	want := []string{sub, open, mapped, odd, named, namedMap}
	if runtime.GOOS == "linux" {
		want = append(want, gone, goneMap)
	}
	slices.Sort(want)

	// Through a link into dir and back out of it: "into/.." is dir, not
	// the folder the link is in.
	into := filepath.Join(root, "into")
	if err := os.Symlink(sub, into); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	spellings := []string{dir, dir + "/", link, into + "/..", "busy"}
	if upper := filepath.Join(root, "BUSY"); runtime.GOOS == "darwin" {
		if _, err := os.Stat(upper); err == nil { // the volume ignores case
			spellings = append(spellings, upper)
		}
	}
	t.Chdir(root)
	for _, spelling := range spellings {
		holders, complete := holdersOf(t, spelling)
		got := holdPaths(holders, pid)
		if runtime.GOOS == "darwin" {
			// What the system says of removed files is not promised.
			got = slices.DeleteFunc(slices.Clone(got), func(p string) bool {
				return strings.HasPrefix(filepath.Base(p), "gone")
			})
		}
		if !slices.Equal(got, want) {
			t.Errorf("Holders(%q): paths\n%q\nwant\n%q", spelling, got, want)
		}
		if holdPaths(holders, other) != nil || holdPaths(holders, os.Getpid()) != nil {
			t.Errorf("Holders(%q) lists a process that holds nothing there, or the caller", spelling)
		}
		for i, h := range holders {
			if h.Name == "" || i > 0 && holders[i-1].PID >= h.PID {
				t.Errorf("Holders(%q): holder %d is %+v", spelling, i, h)
			}
		}
		t.Logf("complete = %v", complete)
	}

	// A working folder that is dir itself, and a file in the place of dir.
	holders, _ := holdersOf(t, sub)
	if got := holdPaths(holders, pid); !slices.Equal(got, []string{sub}) {
		t.Errorf("a working folder: %q", got)
	}
	holders, _ = holdersOf(t, open)
	if got := holdPaths(holders, pid); !slices.Equal(got, []string{open}) {
		t.Errorf("a file: %q", got)
	}
}

func TestHoldersErrors(t *testing.T) {
	ctx := context.Background()
	for _, dir := range []string{"", filepath.Join(t.TempDir(), "no-such-folder")} {
		h, complete, err := Holders(ctx, dir)
		if !errors.Is(err, fs.ErrNotExist) || h != nil || complete {
			t.Errorf("Holders(%q) = %v, %v, %v", dir, h, complete, err)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "proc: ") {
			t.Errorf("error %q", err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := Holders(cancelled, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
