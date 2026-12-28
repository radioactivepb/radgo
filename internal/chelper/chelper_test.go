//go:build linux && (amd64 || arm64)

package chelper

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/restart"
)

func TestMain(m *testing.M) {
	if os.Getenv("CHELPER_TEST") == "hang" {
		hang()
	}
	os.Exit(m.Run())
}

func startTest(t testing.TB, o Options) *Process {
	t.Helper()
	p, err := Start(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func libc(t testing.TB, p *Process, names ...string) []Func {
	t.Helper()
	l, err := p.Open("libc.so.6")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := l.Funcs(names...)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func run(t testing.TB, b *Batch) {
	t.Helper()
	if err := b.Run(); err != nil {
		t.Fatal(err)
	}
}

// Every argument arrives in its place, those on the stack too, and results
// come back whole.
func TestArguments(t *testing.T) {
	p := startTest(t, Options{})
	c := libc(t, p, "snprintf", "strtoull", "getpid")
	b := p.NewBatch()
	buf, text := Slice[byte](b, 200)
	n := b.Call(c[0], uint64(buf), 200, uint64(b.String("%d %u %ld %lx %d %d %d %d %s")),
		^uint64(0), 0xffffffff, 1<<62, 1<<63+5, 5, 6, 7, 8, uint64(b.String("end")))
	big := b.Call(c[1], uint64(b.String("18446744073709551614")), 0, 10)
	pid := b.Call(c[2])
	run(t, b)
	want := "-1 4294967295 4611686018427387904 8000000000000005 5 6 7 8 end"
	if got := cString(text); got != want || int(n.Int32()) != len(want) {
		t.Errorf("snprintf: %q (%d), want %q", got, n.Int32(), want)
	}
	if big.Uint64() != 1<<64-2 {
		t.Errorf("strtoull = %d", big.Uint64())
	}
	if int(pid.Int32()) != p.proc.Pid {
		t.Errorf("getpid = %d, want %d", pid.Int32(), p.proc.Pid)
	}
}

// A call can use what an earlier one in the batch made, and a bad result
// ends the batch where Check says so.
func TestLoadAndCheck(t *testing.T) {
	p := startTest(t, Options{})
	c := libc(t, p, "malloc", "strcpy", "strlen", "close", "abs")
	b := p.NewBatch()
	defer b.Free()
	mem := b.Call(c[0], 100)
	b.Call(c[1], 0, uint64(b.String("hello"))).Load(0, mem.Ptr())
	n := b.Call(c[2], 0).Load(0, mem.Ptr())
	b.Call(c[3], 1000) // -1, not checked
	run(t, b)
	if n.Uint64() != 5 {
		t.Errorf("strlen = %d", n.Uint64())
	}
	b.Call(c[4], ^uint64(6)).Check()
	b.Call(c[3], 1000).Check()
	after := b.Call(c[2], uint64(b.String("four")))
	err := b.Run()
	var ce *CallError
	if !errors.As(err, &ce) || ce.Func != "close" || ce.Result != -1 {
		t.Errorf("Run = %v", err)
	}
	if after.Uint64() != 0 {
		t.Error("the call after the error was made")
	}
	b.Reset()
	n = b.Call(c[2], uint64(b.String("four")))
	run(t, b)
	if n.Uint64() != 4 {
		t.Errorf("after Reset: strlen = %d", n.Uint64())
	}
}

func TestMistakes(t *testing.T) {
	p := startTest(t, Options{Memory: 1 << 20})
	if _, err := p.Open("libnothere.so.9"); err == nil || !strings.Contains(err.Error(), "libnothere.so.9") {
		t.Errorf("Open: %v", err)
	}
	l, err := p.Open("libc.so.6")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Funcs("strlen", "not_there"); err == nil || !strings.Contains(err.Error(), "not_there") {
		t.Errorf("Funcs: %v", err)
	}
	strlen := libc(t, p, "strlen")[0]
	none, err := p.NewFunc("none")
	if err != nil {
		t.Fatal(err)
	}
	for name, fill := range map[string]func(b *Batch){
		"no address": func(b *Batch) { b.Call(none) },
		"zero Func":  func(b *Batch) { b.Call(Func{}) },
		"arguments":  func(b *Batch) { b.Call(strlen, make([]uint64, 13)...) },
		"zero byte":  func(b *Batch) { b.String("a\x00b") },
		"too much": func(b *Batch) {
			_, s := Slice[uint64](b, 125_000)
			s[124_999] = 1
		},
		"far too much": func(b *Batch) { Slice[uint64](b, 1<<60) },
		"negative":     func(b *Batch) { Slice[uint64](b, -1) },
		"descriptors": func(b *Batch) {
			for range maxFDs + 1 {
				p, _ := New[int64](b)
				b.SendFD(p)
			}
		},
	} {
		b := p.NewBatch()
		fill(b)
		b.Call(strlen, uint64(b.String("x")))
		if err := b.Run(); err == nil || errors.Is(err, ErrEnded) {
			t.Errorf("%s: %v", name, err)
		}
		b.Reset()
		n := b.Call(strlen, uint64(b.String("x")))
		run(t, b)
		if n.Uint64() != 1 {
			t.Errorf("%s: the batch doesn't work after Reset", name)
		}
		b.Free()
	}
	defer func() {
		if recover() == nil {
			t.Error("New took a type with a Go pointer")
		}
	}()
	New[struct{ s []byte }](p.NewBatch())
}

// What C code does wrong ends the helper, not the app, and the error says
// what happened.
func TestCrash(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	log := func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() }
	p := startTest(t, Options{Log: log})
	c := libc(t, p, "memset", "puts", "fflush", "abort", "strlen")
	b := p.NewBatch()
	b.Call(c[1], uint64(b.String("on stdout")))
	b.Call(c[2], 0)
	run(t, b)
	b.Call(c[0], 8, 1, 8)
	err := b.Run()
	if !errors.Is(err, ErrEnded) || !strings.Contains(err.Error(), "segmentation fault") {
		t.Errorf("Run = %v", err)
	}
	<-p.Done()
	if p.Err() == nil {
		t.Error("Err = nil")
	}
	b.Call(c[4], uint64(b.String("x")))
	if err := b.Run(); !errors.Is(err, ErrEnded) {
		t.Errorf("the next Run = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(lines, "on stdout") {
		t.Errorf("log: %q", lines)
	}
}

func TestTimeout(t *testing.T) {
	p := startTest(t, Options{})
	sleep := libc(t, p, "sleep")[0]
	b := p.NewBatch()
	b.Timeout = 50 * time.Millisecond
	b.Call(sleep, 60)
	begin := time.Now()
	err := b.Run()
	if !errors.Is(err, ErrEnded) || !strings.Contains(err.Error(), "no answer in 50ms") {
		t.Errorf("Run = %v", err)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Errorf("it took %v", d)
	}
	<-p.Done()
}

func TestCloseCutsOff(t *testing.T) {
	p := startTest(t, Options{})
	sleep := libc(t, p, "sleep")[0]
	b := p.NewBatch()
	b.Call(sleep, 60)
	got := make(chan error)
	go func() { got <- b.Run() }()
	time.Sleep(20 * time.Millisecond)
	p.Close()
	if err := <-got; !errors.Is(err, ErrEnded) {
		t.Errorf("Run = %v", err)
	}
	p.Close()
	if err := p.NewBatch().Run(); !errors.Is(err, ErrEnded) {
		t.Errorf("Run after Close = %v", err)
	}
	b.Call(sleep, 1)
	if err := b.Run(); !errors.Is(err, ErrEnded) {
		t.Errorf("Run of an old batch after Close = %v", err)
	}
	b.Free()
	if _, err := p.Open("libm.so.6"); !errors.Is(err, ErrEnded) {
		t.Errorf("Open after Close = %v", err)
	}
	if _, err := p.NewFunc("f"); !errors.Is(err, ErrEnded) {
		t.Errorf("NewFunc after Close = %v", err)
	}
	if _, err := p.Alloc(1); err == nil {
		t.Error("Alloc after Close worked")
	}
}

// An app that starts itself anew in the same process leaves no helper to the
// new program, which wouldn't know of it.
// After Stop the helper is gone and what it wrote is still there.
func TestStop(t *testing.T) {
	p := startTest(t, Options{})
	k, err := p.Alloc(10)
	if err != nil {
		t.Fatal(err)
	}
	b := p.NewBatch()
	b.Call(p.Memcpy(), uint64(k.Ptr), uint64(b.String("text")), 4)
	run(t, b)
	p.Stop()
	p.Stop()
	select {
	case <-p.Done():
	default:
		t.Error("the helper runs")
	}
	b.Call(p.Memcpy(), uint64(k.Ptr), uint64(k.Ptr), 1)
	if err := b.Run(); !errors.Is(err, ErrEnded) {
		t.Errorf("a batch after Stop: %v", err)
	}
	if s := string(k.Data[:4]); s != "text" {
		t.Errorf("the block has %q", s)
	}
	p.Close()
	if k.Data[0] != 0 {
		t.Error("the block is still there after Close")
	}
	k.Free()
}

func TestRestartEndsHelper(t *testing.T) {
	p := startTest(t, Options{})
	no := errors.New("no")
	err := restart.Run(func() error {
		select {
		case <-p.Done():
		default:
			t.Error("the helper is still there")
		}
		return no
	})
	if err != no {
		t.Error(err)
	}
	if err := p.Err(); !errors.Is(err, ErrEnded) {
		t.Errorf("Err = %v", err)
	}
	libc(t, startTest(t, Options{}), "sleep")
}

// Closing while others use the process gives them errors, no more.
func TestCloseRace(t *testing.T) {
	for range 40 {
		p, err := Start(Options{Memory: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					l, err := p.Open("libc.so.6")
					if err == nil {
						_, err = l.Funcs("abs")
					}
					if err != nil {
						if !errors.Is(err, ErrEnded) {
							t.Error(err)
						}
						return
					}
				}
			}()
		}
		time.Sleep(time.Duration(rand.IntN(2000)) * time.Microsecond)
		p.Close()
		wg.Wait()
	}
}

// Answers that nobody asked for are not taken for real ones, and a helper
// that reads nothing can't block the app.
func TestNonsense(t *testing.T) {
	for _, sock := range []uint64{3, 4} {
		p := startTest(t, Options{})
		write := libc(t, p, "write")[0]
		b := p.NewBatch()
		_, w := New[uint64](b)
		*w = 1
		wp, _ := New[uint64](b)
		b.Call(write, sock, uint64(wp), 8)
		b.Run() // the stray message may come before or after the answer
		b.Call(write, 1000, 0, 0)
		if sock == 4 {
			np, none := New[int64](b)
			*none = -1
			b.SendFD(np)
		}
		if err := b.Run(); !errors.Is(err, ErrEnded) || !strings.Contains(err.Error(), "nonsense") {
			t.Errorf("socket %d: Run = %v", sock, err)
		}
	}
}

// A program that the driver starts holds nothing of the app's after the
// helper has ended, and exit code 101 is an end like any other.
func TestGrandchild(t *testing.T) {
	before := openFDs(t, "self")
	p := startTest(t, Options{})
	c := libc(t, p, "system", "exit")
	b := p.NewBatch()
	b.Call(c[0], uint64(b.String("sleep 3 &")))
	b.Call(c[1], exitClash)
	begin := time.Now()
	if err := b.Run(); !errors.Is(err, ErrEnded) {
		t.Errorf("Run = %v", err)
	}
	p.Close()
	if d := time.Since(begin); d > 2*time.Second {
		t.Errorf("it took %v", d)
	}
	if after := openFDs(t, "self"); !slices.Equal(before, after) {
		t.Errorf("descriptors before %v, after %v", before, after)
	}
}

func TestCount(t *testing.T) {
	n := uint32(7)
	if c, err := Count(&n, 7); c != 7 || err != nil {
		t.Errorf("Count = %d, %v", c, err)
	}
	n = 1<<32 - 1
	if _, err := Count(&n, 7); err == nil {
		t.Error("Count took a wild number")
	}
}

func openFDs(t *testing.T, pid string) []string {
	t.Helper()
	es, err := os.ReadDir("/proc/" + pid + "/fd")
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, e := range es {
		if n, err := os.Readlink("/proc/" + pid + "/fd/" + e.Name()); err == nil && !strings.HasSuffix(n, "/fd") {
			s = append(s, e.Name())
		}
	}
	slices.Sort(s)
	return s
}

// The helper inherits only what it needs.
func TestInherits(t *testing.T) {
	leak, err := syscall.Open("/etc/passwd", syscall.O_RDONLY, 0) // without O_CLOEXEC
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(leak)
	const hi = 900
	if err := syscall.Dup3(leak, hi, 0); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(hi)
	t.Setenv("SECRET_TOKEN", "x")
	t.Setenv("LD_PRELOAD", "")
	t.Setenv("VK_LOADER_DEBUG", "none")
	p := startTest(t, Options{})
	pid := strconv.Itoa(p.proc.Pid)
	if got := openFDs(t, pid); !slices.Equal(got, []string{"0", "1", "2", "3", "4"}) {
		t.Errorf("the helper's descriptors: %v", got)
	}
	env, err := os.ReadFile("/proc/" + pid + "/environ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(env, []byte("VK_LOADER_DEBUG=none\x00")) || bytes.Contains(env, []byte("SECRET")) ||
		bytes.Contains(env, []byte("LD_PRELOAD")) || bytes.Contains(env, []byte("PATH=")) && !bytes.Contains(env, []byte("_PATH=")) {
		t.Errorf("the helper's environment: %q", env)
	}
	if g, _ := syscall.Getpgid(p.proc.Pid); g != p.proc.Pid {
		t.Errorf("process group %d", g)
	}
}

// Neither side can cut the memory off under the other.
func TestSealed(t *testing.T) {
	p := startTest(t, Options{Memory: 1 << 20})
	for _, size := range []int64{0, 1 << 19, 1 << 21} {
		if err := syscall.Ftruncate(p.mem.fd, size); err != syscall.EPERM {
			t.Errorf("ftruncate(%d) = %v", size, err)
		}
	}
}

func TestDescriptors(t *testing.T) {
	before := openFDs(t, "self")
	p := startTest(t, Options{})
	c := libc(t, p, "pipe", "write", "close", "open")
	b := p.NewBatch()
	fp, _ := Slice[int32](b, 4) // 8 readable bytes behind each
	b.Call(c[0], uint64(fp)).Check()
	b.Call(c[1], 0, uint64(b.String("through")), 7).Load(0, fp+4)
	r, w := b.SendFD(fp), b.SendFD(fp+4)
	np, none := New[int64](b)
	*none = 0xffffffff
	minus := b.SendFD(np)
	if _, err := r.Take(); err == nil {
		t.Error("Take before Run worked")
	}
	r.err = errors.New("not yet") // Take has changed it
	run(t, b)
	rfd, err := r.Take()
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(rfd), "pipe")
	defer f.Close()
	if fl, _, _ := syscall.Syscall(sysFcntl, uintptr(rfd), syscall.F_GETFD, 0); fl&syscall.FD_CLOEXEC == 0 {
		t.Error("the descriptor would leak into other programs")
	}
	buf := make([]byte, 20)
	if n, err := f.Read(buf); err != nil || string(buf[:n]) != "through" {
		t.Errorf("read %q, %v", buf[:n], err)
	}
	if fd, err := minus.Take(); fd != -1 || err != nil {
		t.Errorf("no descriptor: %d, %v", fd, err)
	}
	if got := openFDs(t, strconv.Itoa(p.proc.Pid)); len(got) != 5 {
		t.Errorf("the helper kept descriptors: %v", got)
	}
	// Nobody takes w: Reset closes it, so the pipe ends.
	b.Reset()
	_ = w
	if n, err := f.Read(buf); n != 0 || err == nil {
		t.Errorf("the pipe is still open: %d, %v", n, err)
	}

	// A batch that ends early sends nothing, and later ones aren't mixed up.
	fp, _ = Slice[int32](b, 4)
	b.Call(c[2], 1000).Check()
	early := b.SendFD(fp)
	if err := b.Run(); err == nil {
		t.Error("no error")
	}
	if _, err := early.Take(); err == nil {
		t.Error("Take worked though nothing was sent")
	}
	fp, _ = Slice[int32](b, 4)
	b.Call(c[0], uint64(fp)).Check()
	r, w = b.SendFD(fp), b.SendFD(fp+4)
	run(t, b)
	for _, f := range []*FD{r, w} {
		if fd, err := f.Take(); err != nil {
			t.Error(err)
		} else {
			syscall.Close(fd)
		}
	}
	f.Close()
	p.Close()
	if after := openFDs(t, "self"); !slices.Equal(before, after) {
		t.Errorf("descriptors before %v, after %v", before, after)
	}
}

func TestBlocks(t *testing.T) {
	p := startTest(t, Options{Memory: 4 << 20})
	memset := libc(t, p, "memset")[0]
	whole := slices.Clone(p.mem.free)
	rnd := rand.New(rand.NewPCG(1, 2))
	var blocks []*Block
	owner := map[Ptr]bool{}
	for range 2000 {
		if len(blocks) > 0 && rnd.IntN(2) == 0 {
			i := rnd.IntN(len(blocks))
			for a := blocks[i].Ptr; a < blocks[i].Ptr+Ptr(blocks[i].size); a += unit {
				delete(owner, a)
			}
			blocks[i].Free()
			blocks[i].Free()
			blocks = slices.Delete(blocks, i, i+1)
			continue
		}
		b, err := p.Alloc(rnd.IntN(5 * unit))
		if err != nil {
			continue // full
		}
		for a := b.Ptr; a < b.Ptr+Ptr(b.size); a += unit {
			if owner[a] {
				t.Fatalf("%#x was given out twice", a)
			}
			owner[a] = true
		}
		for _, c := range b.Data {
			if c != 0 {
				t.Fatal("the block isn't zero")
			}
		}
		for i := range b.Data {
			b.Data[i] = 7
		}
		blocks = append(blocks, b)
	}
	for _, b := range blocks {
		b.Free()
	}
	if !slices.Equal(p.mem.free, whole) {
		t.Errorf("free: %v, want %v", p.mem.free, whole)
	}
	// Both sides see the same bytes.
	k, err := p.Alloc(100)
	if err != nil {
		t.Fatal(err)
	}
	b := p.NewBatch()
	b.Call(memset, uint64(k.Ptr), 9, 100)
	run(t, b)
	if !bytes.Equal(k.Data, bytes.Repeat([]byte{9}, 100)) {
		t.Errorf("%v", k.Data)
	}
}

func TestGoroutines(t *testing.T) {
	p := startTest(t, Options{})
	c := libc(t, p, "snprintf", "abs")
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := p.NewBatch()
			defer b.Free()
			for i := range 200 {
				b.Reset()
				buf, text := Slice[byte](b, 30)
				want := fmt.Sprint(g*1000 + i)
				for range i {
					b.Call(c[1], 1)
				}
				b.Call(c[0], uint64(buf), 30, uint64(b.String("%d")), uint64(g*1000+i)).Check()
				if err := b.Run(); err != nil {
					t.Error(err)
					return
				}
				if got := cString(text); got != want {
					t.Errorf("%q, want %q", got, want)
				}
			}
		}()
	}
	wg.Wait()
}

// The helper lives on when the thread that Start ran on ends.
func TestThreadEnds(t *testing.T) {
	var p *Process
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread() // the thread ends with the goroutine
		p = startTest(t, Options{})
		close(done)
	}()
	<-done
	time.Sleep(50 * time.Millisecond)
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	libc(t, p, "getpid")
}

// hang is the app in TestAppKilled.
func hang() {
	p, err := Start(Options{})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	l, err := p.Open("libc.so.6")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fs, _ := l.Funcs("sleep")
	b := p.NewBatch()
	b.Timeout = time.Hour
	b.Call(fs[0], 3600)
	fmt.Println(p.proc.Pid)
	b.Run()
	os.Exit(1)
}

// The helper ends with the app, even in the middle of a call.
func TestAppKilled(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "CHELPER_TEST=hang")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Fscan(out, &pid); err != nil {
		t.Fatal(err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	for range 200 {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil || bytes.Contains(b, []byte(") Z ")) { // nobody may collect it here
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %d still runs", pid)
	syscall.Kill(pid, syscall.SIGKILL)
}

// The places for the program work where the system allows them, a refusal leads to the next one, and
// the reasons are reported when none is left.
func TestPlaces(t *testing.T) {
	old := programFiles
	defer func() { programFiles = old }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	places := old()
	no := func() (*os.File, error) { return nil, os.ErrPermission }
	worked := 0
	for i, f := range places {
		programFiles = func() []func() (*os.File, error) { return []func() (*os.File, error){no, f} }
		p, err := Start(Options{})
		if err != nil {
			t.Logf("place %d: %v", i, err)
			continue
		}
		worked++
		libc(t, p, "getpid")
		p.Close()
	}
	if worked == 0 {
		t.Error("no place works")
	}
	programFiles = func() []func() (*os.File, error) { return []func() (*os.File, error){no, no} }
	if _, err := Start(Options{}); !errors.Is(err, os.ErrPermission) {
		t.Errorf("Start = %v", err)
	}
	if es, _ := os.ReadDir(os.Getenv("XDG_RUNTIME_DIR")); len(es) > 0 {
		t.Errorf("left behind: %v", es)
	}
}

func TestClash(t *testing.T) {
	interp, err := interpreter()
	if err != nil {
		t.Fatal(err)
	}
	mem, err := newMemory(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.close()
	if err := mem.mapSomewhere(); err != nil {
		t.Fatal(err)
	}
	// Nobody may map memory at address 0.
	_, err = launch(Options{}, mem, program(interp, 0, uint64(mem.size)))
	if !errors.Is(err, errClash) {
		t.Errorf("launch = %v", err)
	}
	// What ld.so says about a library that isn't there is in the error.
	prog := bytes.Replace(program(interp, uint64(mem.base), uint64(mem.size)), []byte("libc.so.6"), []byte("libq.so.6"), 1)
	_, err = launch(Options{}, mem, prog)
	if err == nil || !strings.Contains(err.Error(), "libq.so.6") {
		t.Errorf("launch without a C library = %v", err)
	}
}

// A program that uses the helper needs no C compiler and no libraries, and
// radgo depends on nobody else's code.
func TestStatic(t *testing.T) {
	root := filepath.Join("..", "..")
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mod), "require") {
		t.Error("go.mod requires another module")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			exe := filepath.Join(t.TempDir(), "static")
			cmd := exec.Command("go", "build", "-o", exe, "./testdata/static")
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			f, err := elf.Open(exe)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			for _, s := range f.Progs {
				if s.Type == elf.PT_INTERP || s.Type == elf.PT_DYNAMIC {
					t.Errorf("the program has a %v segment", s.Type)
				}
			}
			if arch != runtime.GOARCH {
				return
			}
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

func BenchmarkStart(b *testing.B) {
	for b.Loop() {
		p, err := Start(Options{})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

func BenchmarkRun(b *testing.B) {
	p := startTest(b, Options{})
	abs := libc(b, p, "abs")[0]
	for _, n := range []int{1, 100, 1000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			q := p.NewBatch()
			defer q.Free()
			b.ReportAllocs()
			for b.Loop() {
				q.Reset()
				for range n {
					q.Call(abs, 1)
				}
				if err := q.Run(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// grown returns how much address space f leaves taken, in MiB.
func grown(t *testing.T, f func()) int {
	t.Helper()
	size := func() int {
		b, err := os.ReadFile("/proc/self/status")
		if err != nil {
			t.Fatal(err)
		}
		_, v, _ := strings.Cut(string(b), "VmSize:")
		var kb int
		if _, err := fmt.Sscan(v, &kb); err != nil {
			t.Fatal(err)
		}
		return kb >> 10
	}
	before := size()
	f()
	return size() - before
}

// Closing and starting again takes no more address space, and nor does a
// start that fails.
func TestAddressSpace(t *testing.T) {
	startTest(t, Options{}).Close()
	if n := grown(t, func() {
		for range 8 {
			p := startTest(t, Options{})
			k, err := p.Alloc(1)
			if err != nil {
				t.Fatal(err)
			}
			p.Close()
			k.Free()
		}
	}); n > 512 {
		t.Errorf("8 processes left %d MiB behind", n)
	}
	old := programFiles
	defer func() { programFiles = old }()
	programFiles = func() []func() (*os.File, error) {
		return []func() (*os.File, error){func() (*os.File, error) { return nil, os.ErrPermission }}
	}
	// A size that no spare range has: each try maps a new one.
	if n := grown(t, func() {
		for range 4 {
			if _, err := Start(Options{Memory: 1<<30 + unit}); err == nil {
				t.Fatal("it started")
			}
		}
	}); n > 512 {
		t.Errorf("4 failed starts left %d MiB behind", n)
	}
}

// The address range of a closed process goes to another one, but not while
// a Block points into it.
func TestSpareRange(t *testing.T) {
	o := Options{Memory: 3 << 20} // a size of its own
	p := startTest(t, o)
	held, err := p.Alloc(10)
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if _, err := p.Alloc(1); !errors.Is(err, ErrEnded) {
		t.Errorf("Alloc after Close = %v", err)
	}
	q := startTest(t, o)
	if q.mem.base == p.mem.base {
		t.Fatal("a range with a block in it was used again")
	}
	k, err := q.Alloc(10)
	if err != nil {
		t.Fatal(err)
	}
	copy(held.Data, "stray")
	if string(k.Data[:5]) == "stray" {
		t.Error("a stray write reached another process's memory")
	}
	held.Free()
	r := startTest(t, o)
	if r.mem.base != p.mem.base {
		t.Errorf("the free range %#x wasn't used again, but %#x", p.mem.base, r.mem.base)
	}
	if k, err = r.Alloc(10); err != nil || string(k.Data[:5]) == "stray" {
		t.Errorf("the memory on a used range: %q, %v", k.Data, err)
	}
	libc(t, r, "getpid")
}

// A core dump of the helper leaves the shared memory out.
func TestNotDumped(t *testing.T) {
	p := startTest(t, Options{Memory: 1 << 20})
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps", p.proc.Pid))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/qemu-") {
		t.Skip("an emulator doesn't pass madvise on")
	}
	_, arena, ok := strings.Cut("\n"+string(b), fmt.Sprintf("\n%x-", uint64(p.mem.base)))
	if !ok {
		t.Fatalf("no mapping at %#x", p.mem.base)
	}
	_, flags, _ := strings.Cut(arena, "\nVmFlags:")
	flags, _, _ = strings.Cut(flags, "\n")
	if !slices.Contains(strings.Fields(flags), "dd") {
		t.Errorf("the shared memory would be dumped: VmFlags%s", flags)
	}
}

// The program can't be changed once it is written.
func TestProgramSealed(t *testing.T) {
	p := startTest(t, Options{})
	exe := fmt.Sprintf("/proc/%d/exe", p.proc.Pid)
	if link, err := os.Readlink(exe); err != nil || !strings.Contains(link, "memfd:") {
		t.Skipf("the program isn't a file in memory: %q, %v", link, err)
	}
	f, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const getSeals = 1034
	seals, _, e := syscall.Syscall(sysFcntl, f.Fd(), getSeals, 0)
	if e != 0 || seals != 1|2|4|8 {
		t.Errorf("seals %#x, %v; want SEAL, SHRINK, GROW and WRITE", seals, e)
	}
}

// Each caller of GiveFD gets its own descriptor, and the helper can use it.
func TestGiveFD(t *testing.T) {
	p := startTest(t, Options{})
	c := libc(t, p, "pread")
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := os.Create(filepath.Join(t.TempDir(), "x"))
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			f.Write([]byte{byte(i)})
			fd, err := p.GiveFD(int(f.Fd()))
			if err != nil {
				t.Error(err)
				return
			}
			b := p.NewBatch()
			defer b.Free()
			at, v := New[uint64](b)
			n := b.Call(c[0], fd, uint64(at), 8, 0)
			b.CloseFD(fd)
			if err := b.Run(); err != nil || n.Uint64() != 1 || *v != uint64(i) {
				t.Errorf("the helper read %d bytes, %d instead of %d: %v", n.Uint64(), *v, i, err)
			}
		}()
	}
	wg.Wait()
	if _, err := p.GiveFD(9999); err == nil {
		t.Error("it took a closed descriptor")
	}
	p.Close()
	if _, err := p.GiveFD(0); !errors.Is(err, ErrEnded) {
		t.Errorf("after Close: %v", err)
	}
}
