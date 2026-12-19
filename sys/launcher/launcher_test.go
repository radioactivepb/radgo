package launcher

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestLauncherDesktopID(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"org.example.App", "org.example.App", true},
		{"org.example.App.desktop", "org.example.App", true},
		{"firefox", "firefox", true},
		{"", "", false},
		{".desktop", "", false},
		{"a/b", "", false},
		{"a\nb", "", false},
		{"a\x7fb", "", false},
		{"\xff", "", false},
		{strings.Repeat("a", MaxDesktopIDLen), strings.Repeat("a", MaxDesktopIDLen), true},
		{strings.Repeat("a", MaxDesktopIDLen+1), "", false},
	} {
		got, err := desktopID(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("desktopID(%q) = %q, %v; want %q, ok %v", c.in, got, err, c.want, c.ok)
		}
	}
}

func TestLauncherClamp(t *testing.T) {
	for _, c := range []struct{ in, want float64 }{
		{0, 0}, {0.25, 0.25}, {1, 1}, {7, 1}, {math.Inf(1), 1},
		{-0.1, -1}, {-1, -1}, {math.Inf(-1), -1}, {math.NaN(), -1},
	} {
		if got := clampProgress(c.in); got != c.want {
			t.Errorf("clampProgress(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	for _, c := range [][2]int{{-5, 0}, {0, 0}, {1, 1}, {1000, 1000}} {
		if got := clampCount(c[0]); got != c[1] {
			t.Errorf("clampCount(%d) = %d, want %d", c[0], got, c[1])
		}
	}
}

func TestLauncherBadgeText(t *testing.T) {
	for n, want := range map[int]string{1: "1", 9: "9", 42: "42", 99: "99", 100: "99+", 12345: "99+"} {
		if got := badgeText(n); got != want {
			t.Errorf("badgeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestLauncherBadgeImage(t *testing.T) {
	for _, n := range []int{1, 8, 42, 100} {
		for _, size := range []int{1, 16, 20, 32, 64} {
			img := badgeImage(n, size)
			s := img.Bounds().Dx()
			if s != max(size, 8) || img.Bounds().Dy() != s {
				t.Fatalf("badgeImage(%d, %d) is %v", n, size, img.Bounds())
			}
			if c := img.NRGBAAt(0, 0); c.A != 0 {
				t.Errorf("badgeImage(%d, %d): corner %v, want transparent", n, size, c)
			}
			var ink, fill int
			for y := range s {
				for x := range s {
					switch img.NRGBAAt(x, y) {
					case badgeInk:
						ink++
					case badgeFill:
						fill++
					}
				}
			}
			if ink == 0 || fill == 0 {
				t.Errorf("badgeImage(%d, %d): %d ink and %d fill pixels", n, size, ink, fill)
			}
		}
	}
	// "8" at 16 pixels: scale 2, so the glyph's 3×5 cells are 6×10
	// pixels, centred.
	img := badgeImage(8, 16)
	want := []string{"######", "######", "##..##", "##..##", "######", "######", "##..##", "##..##", "######", "######"}
	for row, line := range want {
		for col, ch := range line {
			got := img.NRGBAAt(5+col, 3+row) == badgeInk
			if got != (ch == '#') {
				t.Fatalf("badgeImage(8, 16) at (%d, %d): ink %v, want %v", 5+col, 3+row, got, ch == '#')
			}
		}
	}
}

// launcherFake records what an Entry asks its backend for.
type launcherFake struct {
	applied []state
	whats   []field
	fail    error
	closed  int
	last    state // the state close was given
}

func (f *launcherFake) apply(st state, what field) error {
	if f.fail != nil {
		return f.fail
	}
	f.applied = append(f.applied, st)
	f.whats = append(f.whats, what)
	return nil
}

func (f *launcherFake) close(st state) error { f.closed++; f.last = st; return nil }

func TestLauncherEntry(t *testing.T) {
	f := &launcherFake{}
	e := &Entry{st: initialState(), be: f}
	if err := e.SetCount(3); err != nil {
		t.Fatal(err)
	}
	e.SetProgress(0.5)
	e.SetProgress(math.NaN())
	e.SetUrgent(true)
	e.SetCount(-2)
	want := []state{{3, -1, false}, {3, 0.5, false}, {3, -1, false}, {3, -1, true}, {0, -1, true}}
	wantWhat := []field{fieldCount, fieldProgress, fieldProgress, fieldUrgent, fieldCount}
	if len(f.applied) != len(want) {
		t.Fatalf("applied %v, want %v", f.applied, want)
	}
	for i := range want {
		if f.applied[i] != want[i] || f.whats[i] != wantWhat[i] {
			t.Errorf("apply %d: %v %v, want %v %v", i, f.applied[i], f.whats[i], want[i], wantWhat[i])
		}
	}
	// A failed apply leaves the state as it was.
	f.fail = errors.New("boom")
	if err := e.SetCount(7); err == nil {
		t.Error("SetCount: no error from a failing backend")
	}
	if e.st != (state{0, -1, true}) {
		t.Errorf("state after a failed SetCount: %v", e.st)
	}
	f.fail = nil
	if err := e.Close(); err != nil || f.closed != 1 {
		t.Fatalf("Close: %v, closed %d times", err, f.closed)
	}
	if f.last != (state{0, -1, true}) {
		t.Errorf("close given %v, want the state shown last", f.last)
	}
	if err := e.Close(); err != nil || f.closed != 1 {
		t.Errorf("second Close: %v, closed %d times", err, f.closed)
	}
	if err := e.SetUrgent(false); !errors.Is(err, ErrClosed) {
		t.Errorf("SetUrgent after Close: %v, want ErrClosed", err)
	}
}

// TestLauncherStateSet checks which fields Close clears: only those
// the Entry changed from the initial state.
func TestLauncherStateSet(t *testing.T) {
	for _, c := range []struct {
		st   state
		want field
	}{
		{initialState(), 0},
		{state{3, -1, false}, fieldCount},
		{state{0, 0, false}, fieldProgress},
		{state{0, -1, true}, fieldUrgent},
		{state{1, 0.5, true}, fieldAll},
	} {
		if got := c.st.set(); got != c.want {
			t.Errorf("%v.set() = %v, want %v", c.st, got, c.want)
		}
	}
}

func TestLauncherNewCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(ctx, &Options{DesktopID: "org.example.App", Window: 1}); !errors.Is(err, context.Canceled) {
		t.Errorf("New with a canceled context: %v", err)
	}
}
