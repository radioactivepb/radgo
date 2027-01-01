//go:build linux || windows || (darwin && arm64)

package remote

import (
	"errors"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// limited opens a fake device with limits of the test's.
func limited(t *testing.T, name string, l limits) *Device {
	t.Helper()
	d := openFake(t, name)
	d.mu.Lock()
	l.open, d.lim = d.lim.open, l
	d.mu.Unlock()
	return d
}

// A window's thread stands still for one limit at most while a driver hangs,
// however many windows and textures there are.
func TestStuck(t *testing.T) {
	d := limited(t, "hang texture 2", limits{quiet: 1500 * time.Millisecond, drawing: time.Minute, texture: 300 * time.Millisecond, slot: time.Minute})
	x := texture8(t, d, 10, 10)
	begin := time.Now()
	for i := range 20 {
		if y, err := d.NewTexture(device.BGRA8, 10, 10, true); y != nil || !errors.Is(err, device.ErrBusy) {
			t.Fatalf("texture %d: %v", i, err)
		}
		k, err := paint(d, x, 1)
		if err != nil {
			t.Fatal(err)
		}
		if i >= maxFlying+extra-1 {
			break
		}
		if err := d.Taken(k, time.Minute); !errors.Is(err, device.ErrBusy) {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	if _, err := d.NewFrame(); !errors.Is(err, device.ErrBusy) {
		t.Errorf("a frame more: %v", err)
	}
	if took := time.Since(begin); took < 250*time.Millisecond || took > time.Second {
		t.Errorf("the thread stood still for %v", took)
	}
	select {
	case <-d.Lost():
	case <-time.After(10 * time.Second):
		t.Fatal("nobody noticed")
	}
	if _, err := d.NewTexture(device.BGRA8, 10, 10, true); !errors.Is(err, ErrEnded) {
		t.Errorf("a texture afterwards: %v", err)
	}
}

// A driver that was only slow is used again, and the texture that nobody
// waited for is freed.
func TestStuckNoMore(t *testing.T) {
	d := limited(t, "slow texture 2", limits{quiet: time.Minute, drawing: time.Minute, texture: time.Minute, slot: time.Minute})
	x := texture8(t, d, 10, 10) // not the slow one: a busy machine can take its time
	d.mu.Lock()
	d.lim.texture = 50 * time.Millisecond
	d.mu.Unlock()
	if _, err := d.NewTexture(device.BGRA8, 10, 10, true); !errors.Is(err, device.ErrBusy) {
		t.Fatalf("a slow texture: %v", err)
	}
	k, err := paint(d, x, 1)
	if err != nil || !k.Wait(10*time.Second) {
		t.Fatalf("the frame isn't drawn: %v", err)
	}
	d.mu.Lock()
	d.lim.texture = time.Minute // this machine can be slow, too
	d.mu.Unlock()
	texture8(t, d, 10, 10)
	var b Body
	b.Text("textures")
	r, err := d.call(FirstSystem, b)
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Text(); s != "2" {
		t.Errorf("the helper has %s textures, want 2", s)
	}
}

// A card may be busy with a game for longer than a driver may be silent.
func TestBusyCard(t *testing.T) {
	d := limited(t, "slow draw 1", limits{quiet: 100 * time.Millisecond, drawing: time.Minute, texture: time.Minute, slot: time.Minute})
	x := texture8(t, d, 10, 10)
	k, err := paint(d, x, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Taken(k, time.Minute); err != nil {
		t.Fatal(err)
	}
	// How long it has been silent doesn't count against a new question.
	var b Body
	b.Text("hello")
	d.mu.Lock()
	d.quiet = d.lim.quiet
	d.ask(FirstSystem, b, func(*Reader, error) {})
	if d.quiet >= d.lim.quiet {
		t.Errorf("a question counts as unanswered for %v at once", d.quiet)
	}
	d.mu.Unlock()
	if !k.Wait(10*time.Second) || d.Err() != nil {
		t.Errorf("the frame isn't drawn: %v", d.Err())
	}
}

// Answers to other things don't hide that the card draws nothing.
func TestDrawingLimit(t *testing.T) {
	d := limited(t, "hang draw 1", limits{quiet: time.Minute, drawing: time.Second, texture: time.Minute, slot: time.Minute})
	x := texture8(t, d, 10, 10)
	if _, err := paint(d, x, 1); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	for {
		if _, err := d.NewTexture(device.BGRA8, 10, 10, true); errors.Is(err, ErrEnded) {
			return
		} else if err != nil {
			t.Fatal(err)
		}
		if time.Since(begin) > 10*time.Second {
			t.Fatal("nobody noticed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A helper that has lost its mind isn't believed.
func TestLostWithoutReason(t *testing.T) {
	t.Setenv(fakeVariable, "loses")
	d, err := Open(Options{})
	if err == nil {
		t.Cleanup(d.Close)
		select {
		case <-d.Lost():
			err = d.Err()
		case <-time.After(10 * time.Second):
			t.Fatal("not lost")
		}
	}
	if !errors.Is(err, ErrEnded) || !strings.Contains(err.Error(), "not why") {
		t.Errorf("lost because of %v", err)
	}
}

// The memory of a frame that is dropped can still be on its way.
func TestDropEarly(t *testing.T) {
	d := openFake(t, "slow texture 1")
	made := make(chan error, 1)
	go func() {
		_, err := d.NewTexture(device.BGRA8, 10, 10, true)
		made <- err
	}()
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	f.Texels.Append(70 << 10)
	f.Texels.Append(200 << 10)
	d.Drop(f)
	if err := <-made; err != nil {
		t.Fatal(err)
	}
	texture8(t, d, 10, 10)
}

func TestErrorText(t *testing.T) {
	e := &errorText{}
	for range 5000 {
		_, _ = e.Write([]byte("driver: warning: something is slow here\n"))
	}
	_, _ = e.Write([]byte("panic: the reason\nmore\n"))
	if got := e.reason(); got != "panic: the reason" {
		t.Errorf("the reason is %q", got)
	}
}

// Once everything is drawn the helper isn't late with anything.
func TestNotLateAtRest(t *testing.T) {
	d := limited(t, "slow draw 1", limits{quiet: 400 * time.Millisecond, drawing: time.Minute, texture: time.Minute, slot: time.Minute})
	x := texture8(t, d, 10, 10)
	if _, err := paint(d, x, 1); err != nil {
		t.Fatal(err)
	}
	for begin := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		d.mu.Lock()
		drawn, quiet, err := d.drawn, d.quiet, d.err
		d.mu.Unlock()
		if drawn == 1 {
			if quiet > 0 {
				t.Errorf("it counts as silent for %v", quiet)
			}
			return
		}
		if err != nil || time.Since(begin) > 10*time.Second {
			t.Fatalf("the frame isn't drawn: %v", err)
		}
	}
}

// failsLate is a frame that the card gives up at the moment in which somebody
// asks whether it is done.
type failsLate struct{ d *fake }

func (t failsLate) Done() bool {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	t.d.err = errors.New("the card fell out")
	return true
}

func (t failsLate) Wait(time.Duration) bool { return t.Done() }

// A frame that failed never counts as drawn: after the last one nobody would
// find out that the card is lost.
func TestLateFailure(t *testing.T) {
	r, w, err := newPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	d := &fake{}
	s := &Server{dev: d, out: w}
	if n, err := s.look(failsLate{d}); n != 0 || err == nil {
		t.Errorf("%d frames are drawn, error %v", n, err)
	}
	if op, _, err := readMessage(r, maxSaid); op != sayLost || err != nil {
		t.Errorf("the helper says %d, %v", op, err)
	}
}
