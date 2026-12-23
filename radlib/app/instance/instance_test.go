package instance

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestLockAndCall(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	inst, err := Lock("org.example.Test", o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock("org.example.Test", o); err != ErrRunning {
		t.Fatalf("second lock: %v", err)
	}
	go func() {
		for m := range inst.Messages() {
			m.Reply([]byte(strings.Join(m.Args, ",") + "@" + m.Dir + "#" + string(m.Data)))
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	reply, err := Call(ctx, "org.example.Test", o, Message{Args: []string{"a", "b"}, Dir: "/d", Data: []byte("x")})
	if err != nil || string(reply) != "a,b@/d#x" {
		t.Fatalf("call: %q %v", reply, err)
	}
	inst.Close()
	if _, err := Call(ctx, "org.example.Test", o, Message{}); err != ErrNotRunning {
		t.Errorf("call after close: %v", err)
	}
	inst2, err := Lock("org.example.Test", o)
	if err != nil {
		t.Fatalf("relock: %v", err)
	}
	inst2.Close()
}

func TestLongID(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	id := strings.Repeat("x", 200) + "/../y"
	inst, err := Lock(id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	go func() {
		for m := range inst.Messages() {
			m.Reply([]byte("ok"))
		}
	}()
	if r, err := Call(context.Background(), id, o, Message{}); err != nil || string(r) != "ok" {
		t.Errorf("%q %v", r, err)
	}
}

func TestNoReply(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	inst, err := Lock("noreply", o)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan bool)
	go func() {
		<-inst.Messages()
		got <- true
	}()
	done := make(chan error)
	go func() { _, err := Call(context.Background(), "noreply", o, Message{}); done <- err }()
	<-got
	inst.Close() // an unanswered message gets an empty reply
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("caller still waiting")
	}
}

// TestStartProcesses runs the test binary twice: the second process
// hands its arguments to the first and exits.
func TestStartProcesses(t *testing.T) {
	if os.Getenv("INSTANCE_HELPER") == "1" {
		_, err := Start("org.example.Proc", []string{"file.txt"})
		if errors.Is(err, ErrRunning) {
			os.Exit(3)
		}
		os.Exit(1)
	}
	// The helper's working directory is reported by os.Getwd, which resolves
	// links: on macOS /var and /tmp are links into /private.
	dir, err := filepath.EvalSymlinks(testDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("INSTANCE_LOCALAPPDATA", dir) // Windows
	t.Setenv("XDG_ACTIVATION_TOKEN", "tok")
	inst, err := Start("org.example.Proc", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	cmd := exec.Command(os.Args[0], "-test.run=TestStartProcesses")
	cmd.Env = append(os.Environ(), "INSTANCE_HELPER=1")
	cmd.Dir = dir
	exited := make(chan error, 1)
	go func() { exited <- cmd.Run() }()
	select {
	case m := <-inst.Messages():
		if len(m.Args) != 1 || m.Args[0] != "file.txt" || !sameDir(m.Dir, dir) || m.ActivationToken != "tok" {
			t.Errorf("message %+v", m)
		}
		m.Reply(nil)
	case <-time.After(testutil.Scale(10 * time.Second)):
		t.Fatal("no message")
	}
	err = <-exited
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Errorf("helper: %v", err)
	}
}

// Without XDG_RUNTIME_DIR the lock and socket go to a predictable name in
// the shared temporary directory. A directory another user could have
// made there (here: one that is open to everyone) must be refused.
func TestUnsafeFallbackDirRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no fallback (TestWindowsNoLocalAppData)")
	}
	tmp := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	planted := filepath.Join(tmp, "runtime-"+strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(planted, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(planted, 0o777)
	victim := filepath.Join(tmp, "victim")
	os.WriteFile(victim, []byte("precious"), 0o600)
	os.Symlink(victim, filepath.Join(planted, "org.example.Unsafe.lock"))
	inst, err := Lock("org.example.Unsafe", nil)
	if err == nil {
		inst.Close()
		t.Error("Lock used a runtime directory that is open to other users")
	}
	if b, _ := os.ReadFile(victim); string(b) != "precious" {
		t.Fatalf("the lock followed a planted link and overwrote a file: %q", b)
	}
}

// A local peer that connects and sends nothing held Close (and with it
// the lock) for the 30 second connection deadline.
func TestCloseWithIdlePeer(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	inst, err := Lock("org.example.Idle", o)
	if err != nil {
		t.Fatal(err)
	}
	_, sock, _ := paths("org.example.Idle", o)
	var peers []net.Conn
	for i := 0; i < 3; i++ {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		peers = append(peers, c)
	}
	// One more that has sent half a frame header.
	peers[2].Write([]byte{0, 0})
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() { inst.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(testutil.ScaleMax(3*time.Second, 20*time.Second)): // below the 30 s serve deadline
		t.Fatal("Close waits for idle peers")
	}
	if inst2, err := Lock("org.example.Idle", o); err != nil {
		t.Errorf("relock: %v", err)
	} else {
		inst2.Close()
	}
}

// A frame header that announces 16 MiB must not allocate 16 MiB before
// any of it arrives.
func TestFrameAllocatesAsItArrives(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	inst, err := Lock("org.example.Alloc", o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	_, sock, _ := paths("org.example.Alloc", o)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 20; i++ {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte{0x01, 0x00, 0x00, 0x00}) // 16 MiB
	}
	time.Sleep(200 * time.Millisecond)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Errorf("20 idle connections allocated %d MiB", n>>20)
	}
	// A real frame still arrives whole, in pieces.
	go func() {
		for m := range inst.Messages() {
			m.Reply(m.Data)
		}
	}()
	data := make([]byte, 3<<20)
	for i := range data {
		data[i] = byte(i * 7)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	reply, err := Call(ctx, "org.example.Alloc", o, Message{Data: data})
	if err != nil || !bytes.Equal(reply, data) {
		t.Fatalf("3 MiB call: %d bytes back, %v", len(reply), err)
	}
}

// A reply made just before Close must reach the sender: serve's select
// saw both the reply and done ready and could pick the empty reply.
func TestReplyBeforeClose(t *testing.T) {
	for i := 0; i < 300; i++ {
		o := &Options{Dir: testDir(t)}
		inst, err := Lock("org.example.Late", o)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			m := <-inst.Messages()
			m.Reply([]byte("answer"))
			inst.Close()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
		reply, err := Call(ctx, "org.example.Late", o, Message{})
		cancel()
		if err != nil || string(reply) != "answer" {
			t.Fatalf("round %d: reply %q, %v", i, reply, err)
		}
	}
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// A directory so long that no socket path fits (macOS TMPDIR plus a test
// name does that at 104 bytes) moves the lock and socket to the short
// private directory, and a second launch still finds the first.
func TestLongDirFallsBackToShortDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no short directory on Windows")
	}
	short, err := os.MkdirTemp("/tmp", "ri")
	if err != nil {
		t.Skip("no /tmp:", err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	old := shortDir
	shortDir = func() string { return filepath.Join(short, "run") }
	t.Cleanup(func() { shortDir = old })

	long := filepath.Join(t.TempDir(), strings.Repeat("d", 60), strings.Repeat("e", 60))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	o := &Options{Dir: long}
	lock, sock, err := paths("org.example.LongDir", o)
	if err != nil {
		t.Fatal(err)
	}
	if len(sock) > maxSockPath || filepath.Dir(sock) != filepath.Join(short, "run") || filepath.Dir(lock) != filepath.Dir(sock) {
		t.Fatalf("lock %q sock %q", lock, sock)
	}
	if fi, err := os.Stat(filepath.Dir(sock)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("short dir: %v %v", fi, err)
	}
	if _, s2, _ := paths("org.example.LongDir", &Options{Dir: long + "x"}); s2 == sock {
		t.Error("two directories share a socket")
	}
	inst, err := Lock("org.example.LongDir", o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	if _, err := Lock("org.example.LongDir", o); !errors.Is(err, ErrRunning) {
		t.Fatalf("second Lock: %v", err)
	}
}

// testDir returns a directory for a test's lock and socket. On macOS
// t.TempDir is under the long TMPDIR, so the socket path would not fit and
// Lock would fall back to the user's real /tmp/runtime-<uid>, leaving lock
// files there (#183). A short directory in /tmp keeps each test to itself.
func testDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if len(dir) <= 60 {
		return dir
	}
	tmp := "/tmp"
	if runtime.GOOS == "windows" {
		tmp = "" // the test's name is what makes t.TempDir too long
	}
	short, err := os.MkdirTemp(tmp, "inst")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	return short
}

// TestIDNeedsEscaping: characters a file name cannot have on Windows
// (":" would name a stream of another file) do not reach it.
func TestIDNeedsEscaping(t *testing.T) {
	o := &Options{Dir: testDir(t)}
	inst, err := Lock(`a:b?"c`, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	if _, err := Lock(`a:b?"c`, o); !errors.Is(err, ErrRunning) {
		t.Errorf("second lock: %v", err)
	}
	other, err := Lock(`a:b?"d`, o)
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
}

// startHelper starts this test program as a copy of the program: it
// prints "first" and waits, or hands over and ends with code 3.
func startHelper(t *testing.T, dir string) (*exec.Cmd, *bufio.Reader) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCopy$")
	cmd.Env = append(os.Environ(), "INSTANCE_COPY="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd, bufio.NewReader(out)
}

func TestHelperCopy(t *testing.T) {
	dir := os.Getenv("INSTANCE_COPY")
	if dir == "" {
		t.Skip("helper process only")
	}
	o := &Options{Dir: dir}
	const id = "org.example.Copies"
	inst, err := Lock(id, o)
	if errors.Is(err, ErrRunning) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if r, err := Call(ctx, id, o, Message{}); err == nil && string(r) == "taken" {
			os.Exit(3)
		} else {
			fmt.Println("call:", string(r), err)
			os.Exit(4)
		}
	}
	if err != nil {
		fmt.Println("lock:", err)
		os.Exit(5)
	}
	fmt.Println("first")
	for m := range inst.Messages() {
		m.Reply([]byte("taken"))
	}
}

// TestCopiesTogether: of several copies started at the same moment one
// runs and all the others reach it; and after it was killed, with its
// socket file left behind, the next start is the first again.
func TestCopiesTogether(t *testing.T) {
	dir := testDir(t)
	for range 3 {
		const n = 4
		type result struct {
			cmd  *exec.Cmd
			line string
		}
		results := make(chan result, n)
		for range n {
			cmd, out := startHelper(t, dir)
			go func() {
				line, _ := out.ReadString('\n')
				results <- result{cmd, strings.TrimSpace(line)}
			}()
		}
		var first *exec.Cmd
		for range n {
			r := <-results
			switch {
			case r.line == "first" && first == nil:
				first = r.cmd
			case r.line == "first":
				t.Fatal("two copies run")
			default:
				if err := r.cmd.Wait(); r.cmd.ProcessState.ExitCode() != 3 {
					t.Fatalf("a later copy: %v %q", err, r.line)
				}
			}
		}
		if first == nil {
			t.Fatal("no copy runs")
		}
		first.Process.Kill()
		first.Wait()
		if _, sock, _ := paths("org.example.Copies", &Options{Dir: dir}); sock != "" {
			if _, err := os.Lstat(sock); err != nil {
				t.Errorf("a killed copy leaves its socket file, which is what this tests: %v", err)
			}
		}
	}
}

// TestWindowsLongFolder: a user name outside ASCII, and a folder too long
// for a socket: its 8.3 name serves, or the error says what is wrong. No
// second copy runs unnoticed.
func TestWindowsLongFolder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	for _, name := range []string{"Jörg Ünal", "Александра Константинова-Ярославская-Преображенская", strings.Repeat("long name ", 9) + "x"} {
		dir := filepath.Join(testDir(t), name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		o := &Options{Dir: dir}
		inst, err := Lock("org.example.Long", o)
		if err != nil {
			if !strings.Contains(err.Error(), "longer than") {
				t.Errorf("%s: %v", name, err)
			}
			t.Logf("%s: %v", name, err)
			continue
		}
		go func() {
			for m := range inst.Messages() {
				m.Reply([]byte("ok"))
			}
		}()
		if _, err := Lock("org.example.Long", o); !errors.Is(err, ErrRunning) {
			t.Errorf("%s: second copy: %v", name, err)
		}
		if r, err := Call(context.Background(), "org.example.Long", o, Message{}); err != nil || string(r) != "ok" {
			t.Errorf("%s: call: %q, %v", name, r, err)
		}
		t.Logf("%s: works with %s", name, inst.sock)
		inst.Close()
	}
}
