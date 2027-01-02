package mach

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

const doorVar = "RADGO_TEST_DOOR"

func TestMain(m *testing.M) {
	if os.Getenv(doorVar) != "" {
		if err := serve(); err != nil {
			fmt.Fprintln(os.Stderr, "the other process:", err)
			os.Exit(1)
		}
		return
	}
	testutil.IsolatedMain(m)
}

// serve is the other process. For each number and size that it reads it
// takes the memory, adds one to each byte, and answers with the first.
func serve() error {
	b, err := Knock()
	if err != nil {
		return err
	}
	defer b.Close()
	if _, err := Knock(); err == nil {
		return errors.New("the door is still kept for others")
	}
	for {
		var in [2]uint64
		if err := binary.Read(os.Stdin, binary.LittleEndian, &in); err != nil {
			return nil
		}
		r, err := b.Take(in[0], 5*time.Second)
		if err != nil {
			return err
		}
		m, err := OpenMemory(r, int(in[1]))
		if err != nil {
			return err
		}
		mem := m.Bytes()
		for i := range mem {
			mem[i]++
		}
		answer := mem[0]
		m.Close()
		if _, err := os.Stdout.Write([]byte{answer}); err != nil {
			return nil
		}
	}
}

type process struct {
	*exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func start(t *testing.T, d *Door) *process {
	t.Helper()
	p := &process{Cmd: exec.Command(os.Args[0])}
	p.Stderr = os.Stderr
	var err error
	if p.in, err = p.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := p.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.out = bufio.NewReader(out)
	p.Env = append(os.Environ(), doorVar+"=1")
	if err := d.Start(p.Start); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.Process.Kill()
		_ = p.Wait()
	})
	return p
}

func open(t *testing.T) *Door {
	t.Helper()
	d, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// knock knocks from this process.
func knock(t testing.TB, d *Door) *Inbox {
	t.Helper()
	var b *Inbox
	if err := d.Start(func() (err error) {
		b, err = Knock()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b
}

// connected returns a process and the way to it.
func connected(t *testing.T) (*process, *Port) {
	t.Helper()
	d := open(t)
	p := start(t, d)
	port, err := d.Accept(p.Process.Pid, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(port.Close)
	d.Close()
	return p, port
}

func memory(t *testing.T, n int, fill byte) *Memory {
	t.Helper()
	m, err := NewMemory(n)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if len(m.Bytes()) < n || len(m.Bytes())%os.Getpagesize() != 0 {
		t.Fatalf("%d bytes for %d", len(m.Bytes()), n)
	}
	for i := range m.Bytes() {
		if m.Bytes()[i] != 0 {
			t.Fatal("new memory isn't empty")
		}
		m.Bytes()[i] = fill
	}
	return m
}

func (p *process) ask(t *testing.T, number uint64, m *Memory) {
	t.Helper()
	if err := binary.Write(p.in, binary.LittleEndian, [2]uint64{number, uint64(len(m.Bytes()))}); err != nil {
		t.Fatal(err)
	}
}

func (p *process) answer(t *testing.T, want byte) {
	t.Helper()
	if got, err := p.out.ReadByte(); err != nil || got != want {
		t.Fatalf("the other process saw %d, %v, want %d", got, err, want)
	}
}

// Both processes see what the other one writes, all of it, more than once.
func TestMemory(t *testing.T) {
	p, port := connected(t)
	m := memory(t, 5<<20+1, 7)
	for i := range byte(3) {
		n, err := port.Send(m.Right())
		if err != nil {
			t.Fatal(err)
		}
		p.ask(t, n, m)
		p.answer(t, 8+i)
		for k, b := range m.Bytes() {
			if b != 8+i {
				t.Fatalf("byte %d is %d, want %d", k, b, 8+i)
			}
		}
	}
}

// Sending doesn't wait for the other process, and what it doesn't take is
// left out.
func TestManyRights(t *testing.T) {
	p, port := connected(t)
	const n = 300
	var list []*Memory
	var numbers []uint64
	begin := time.Now()
	for i := range n {
		m := memory(t, 1, byte(i%200))
		k, err := port.Send(m.Right())
		if err != nil {
			t.Fatalf("after %d: %v", i, err)
		}
		list, numbers = append(list, m), append(numbers, k)
	}
	if d := time.Since(begin); d > time.Second {
		t.Errorf("sending took %v", d)
	}
	for i := 5; i < n; i += 7 {
		p.ask(t, numbers[i], list[i])
		p.answer(t, byte(i%200)+1)
	}
}

// refs returns how often this process has a right.
func refs(t *testing.T, r Right) (n uint32) {
	t.Helper()
	if err := call("mach_port_get_refs", self(), uintptr(r), 0, uintptr(unsafe.Pointer(&n))); err != nil {
		t.Fatal(err)
	}
	return n
}

// When the other process takes nothing, Send says so at once, and the rights
// that weren't sent don't add up.
func TestFull(t *testing.T) {
	_, port := connected(t)
	m := memory(t, 1, 0)
	before, to := refs(t, m.Right()), refs(t, port.to)
	full := 0
	begin := time.Now()
	for range 2 * longQueue {
		if _, err := port.Send(m.Right()); errors.Is(err, ErrTime) {
			full++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if full < longQueue-10 || full > longQueue+10 || time.Since(begin) > time.Second {
		t.Errorf("%d of %d weren't sent, after %v", full, 2*longQueue, time.Since(begin))
	}
	if a, b := refs(t, m.Right()), refs(t, port.to); a != before || b != to {
		t.Errorf("%d and %d rights, before %d and %d", a, b, before, to)
	}
}

// The app finds out that the process has ended, and keeps its memory.
func TestEnded(t *testing.T) {
	p, port := connected(t)
	m := memory(t, 100, 1)
	if _, err := port.Send(m.Right()); err != nil {
		t.Fatal(err)
	}
	_ = p.Process.Kill()
	_ = p.Wait()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := port.Send(m.Right()); errors.Is(err, ErrEnded) {
			break
		} else if err != nil || time.Now().After(end) {
			t.Fatalf("Send after the end: %v", err)
		}
	}
	m.Bytes()[99]++
	port.Close()
	if _, err := port.Send(m.Right()); !errors.Is(err, ErrEnded) {
		t.Errorf("Send to a closed port: %v", err)
	}
}

// Only the process that the app has started gets in.
func TestDoor(t *testing.T) {
	d := open(t)
	if _, err := d.Accept(1, 20*time.Millisecond); !errors.Is(err, ErrTime) {
		t.Errorf("nobody knocked: %v", err)
	}
	start(t, d)
	if _, err := d.Accept(os.Getpid(), 2*time.Second); !errors.Is(err, ErrTime) {
		t.Errorf("another process knocked: %v", err)
	}
	b := knock(t, d)
	port, err := d.Accept(os.Getpid(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer port.Close()
	if _, err := b.Take(1, 20*time.Millisecond); !errors.Is(err, ErrTime) {
		t.Errorf("nothing was sent: %v", err)
	}
	b.Close()
	m := memory(t, 1, 0)
	if _, err := port.Send(m.Right()); !errors.Is(err, ErrEnded) {
		t.Errorf("Send to a closed inbox: %v", err)
	}
	d.Close()
	if _, err := Knock(); err == nil {
		t.Error("a door that nobody keeps")
	}
}

// What the app itself asked for is as it was afterwards.
func TestKeptByOthers(t *testing.T) {
	before, err := kept()
	if err != nil {
		t.Fatal(err)
	}
	defer before.right.Drop()
	defer func() {
		if err := keep(before); err != nil {
			t.Error(err)
		}
	}()
	other := open(t)
	n := refs(t, Right(other.port))
	mine := place{Right(other.port), exceptionState, 1} // ARM_THREAD_STATE
	if err := keep(mine); err != nil {
		t.Fatal(err)
	}
	p, _ := connected(t)
	_ = p.Process.Kill()
	got, err := kept()
	if err != nil || got != mine {
		t.Errorf("%v, %v is kept, want %v", got, err, mine)
	}
	got.right.Drop()
	if _, err := Knock(); err == nil {
		t.Error("another port was taken for a door")
	}
	if err := keep(place{}); err != nil {
		t.Fatal(err)
	}
	if k := refs(t, mine.right); k != n {
		t.Errorf("%d rights, before %d", k, n)
	}
}

// If the process doesn't start, the error is that, and nothing is kept.
func TestStartFails(t *testing.T) {
	before, err := kept()
	if err != nil {
		t.Fatal(err)
	}
	defer before.right.Drop()
	no := errors.New("no")
	if err := open(t).Start(func() error { return no }); err != no {
		t.Error(err)
	}
	got, err := kept()
	if err != nil || got != before {
		t.Errorf("%v, %v, before %v", got, err, before)
	}
	got.right.Drop()
}

func TestNoMemory(t *testing.T) {
	for _, n := range []int{-1, 0, int(^uint(0) >> 1), 1 << 60} {
		if m, err := NewMemory(n); err == nil {
			t.Errorf("NewMemory(%d) = %d bytes", n, len(m.Bytes()))
		}
	}
}

func TestUrgent(t *testing.T) {
	runtime.LockOSThread() // and the thread ends with the test
	if err := objc.Load(); err != nil {
		t.Fatal(err)
	}
	if err := Urgent(); err != nil {
		t.Fatal(err)
	}
	if got := uint32(ffi.Call(objc.Func("qos_class_self"))); got != userInteractive {
		t.Errorf("the thread's class is %#x", got)
	}
}

func BenchmarkSend(b *testing.B) {
	d, err := Open()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	in := knock(b, d)
	defer in.Close()
	port, err := d.Accept(os.Getpid(), time.Second)
	if err != nil {
		b.Fatal(err)
	}
	defer port.Close()
	m, err := NewMemory(1)
	if err != nil {
		b.Fatal(err)
	}
	defer m.Close()
	for b.Loop() {
		n, err := port.Send(m.Right())
		if err != nil {
			b.Fatal(err)
		}
		r, err := in.Take(n, time.Second)
		if err != nil {
			b.Fatal(err)
		}
		r.Drop()
	}
}
