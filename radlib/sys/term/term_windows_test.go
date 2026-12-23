package term

import (
	"context"
	"errors"
	"os"
	"testing"
	"unsafe"
)

// CONSOLE_SCREEN_BUFFER_INFO is 22 bytes on every Windows architecture.
func TestScreenBufferInfoLayout(t *testing.T) {
	if n := unsafe.Sizeof(consoleScreenBufferInfo{}); n != 22 {
		t.Errorf("CONSOLE_SCREEN_BUFFER_INFO is %d bytes, want 22", n)
	}
	if o := unsafe.Offsetof(consoleScreenBufferInfo{}.Window); o != 10 {
		t.Errorf("srWindow at %d, want 10", o)
	}
}

func TestWindowSize(t *testing.T) {
	for _, c := range []struct {
		r    smallRect
		want Winsize
	}{
		{smallRect{0, 0, 79, 24}, Winsize{Col: 80, Row: 25}},
		{smallRect{0, 275, 119, 304}, Winsize{Col: 120, Row: 30}}, // scrolled down the buffer
		{smallRect{5, 5, 4, 4}, Winsize{}},
	} {
		if got := windowSize(c.r); got != c.want {
			t.Errorf("%+v: %+v, want %+v", c.r, got, c.want)
		}
	}
}

// A pipe is not a console. (Tests never touch the real console.)
func TestNotConsole(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if IsTerminal(r) || IsTerminal(w) {
		t.Error("a pipe is a terminal")
	}
	calls := map[string]error{}
	_, calls["GetState"] = GetState(r)
	_, calls["MakeRaw"] = MakeRaw(r)
	_, calls["Size"] = Size(w)
	_, calls["ReadPassword"] = ReadPassword(r)
	_, calls["WatchSize"] = WatchSize(context.Background(), w)
	calls["EnableVT"] = EnableVT(w)
	for name, err := range calls {
		if !errors.Is(err, ErrNotTerminal) {
			t.Errorf("%s on a pipe: %v, want ErrNotTerminal", name, err)
		}
	}
	if l, ok := consoleColor(w); ok || l != ColorNone {
		t.Errorf("consoleColor on a pipe: %v, %v", l, ok)
	}
}
