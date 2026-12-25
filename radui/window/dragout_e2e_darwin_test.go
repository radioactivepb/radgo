//go:build darwin

package window

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/droparea"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

const dropTargetEnv = "RADUI_TEST_DROP_TARGET"

// TestDropTargetProcess is the other application of TestCocoaDragOutE2E: a
// window at 620,120 that takes text and prints each drop. With "half" in
// the variable only its right half takes it, and the app is slow to say so;
// with "areas" it also says beforehand where (#273).
func TestDropTargetProcess(t *testing.T) {
	mode := os.Getenv(dropTargetEnv)
	if mode == "" {
		t.Skip("run by TestCocoaDragOutE2E")
	}
	gone := make(chan struct{})
	go func() {
		bufio.NewReader(os.Stdin).ReadByte() // until the test closes it
		close(gone)
	}()
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "drop here", Width: 300, Height: 300, Positioned: true, ScreenX: 620, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 220, 200, 255))
		w.Present()
		fmt.Println("TARGET READY")
		for {
			select {
			case <-gone:
				return
			default:
			}
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				if e, ok := ev.(DropEvent); ok {
					switch e.Kind {
					case DropEnter, DropMove:
						mime := "text/plain;charset=utf-8"
						if mode != "1" {
							if e.X < 150 {
								mime = ""
							} else {
								time.Sleep(50 * time.Millisecond)
							}
						}
						w.AcceptDrop(mime)
						if mode == "areas" {
							droparea.Set(w, []droparea.Area{{Rect: gfx.Rect{X: 150, W: 150, H: 300}, Takes: true}})
						}
					case DropDrop:
						fmt.Printf("TARGET DROP %s\n", e.Data)
					}
				}
			}
		}
	})
}

// startDropTarget runs TestDropTargetProcess until the test ends and
// returns what is dropped there.
func startDropTarget(t *testing.T, mode string) (drops <-chan string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestDropTargetProcess$", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), dropTargetEnv+"="+mode)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready, dropped, read := make(chan struct{}), make(chan string, 100), make(chan struct{})
	go func() {
		defer close(read)
		for sc := bufio.NewScanner(out); sc.Scan(); {
			if l := sc.Text(); l == "TARGET READY" {
				close(ready)
			} else if d, ok := strings.CutPrefix(l, "TARGET DROP "); ok {
				dropped <- d
			}
		}
	}()
	t.Cleanup(func() {
		in.Close()
		<-read
		cmd.Wait()
	})
	select {
	case <-ready:
	case <-read:
		t.Fatal("the target ended")
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the target did not start")
	}
	return dropped
}

// TestCocoaDragOutE2E flicks a drag out of the window, to the menu bar,
// which takes nothing, and to a window of another application, with the
// real pointer. AppKit must not wait for a release it missed (#226), and a
// drop lands where the button went up.
func TestCocoaDragOutE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t)
	drops := startDropTarget(t, "1")

	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "drag out of me", Width: 400, Height: 300, Positioned: true, ScreenX: 60, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(200, 220, 255, 255))
		w.Present()
		cw := w.be.(*cocoaWindow)
		var evs []Event
		started, pressed := false, false
		var longest time.Duration
		var polled atomic.Int64 // when the loop last ran, in ms
		run := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				from := time.Now()
				events := a.PollTimeout(10 * time.Millisecond)
				polled.Store(time.Now().UnixMilli())
				longest = max(longest, time.Since(from))
				for ev := range events {
					evs = append(evs, ev)
					switch e := ev.(type) {
					case ButtonEvent:
						pressed = e.Pressed
					case PointerEvent:
						if e.Kind == PointerMove && !started && pressed {
							started = w.StartDrag(map[string][]byte{"text/plain": []byte("row")})
						}
					}
				}
			}
		}
		run(500 * time.Millisecond)
		pool := darwin.PoolPush()
		cr := cw.win.SendRect("contentRectForFrameRect:", cw.win.SendRect("frame"))
		ph, _ := primaryScreenHeight()
		darwin.PoolPop(pool)
		type point = [2]float64
		from := point{cr.Origin.X + 100, ph - (cr.Origin.Y + cr.Size.H) + 60}
		bar, target := point{from[0] + 100, 3}, point{770, 270}
		// smooth is a movement to end in n steps.
		smooth := func(end point, n float64) (p []point) {
			for k := 1.0; k <= n; k++ {
				p = append(p, point{from[0] + 10 + (end[0]-from[0]-10)*k/n, from[1] + (end[1]-from[1])*k/n})
			}
			return p
		}
		rests := []time.Duration{0, 8 * time.Millisecond, 25 * time.Millisecond, 40 * time.Millisecond}
		for _, tc := range []struct {
			name  string
			path  []point
			every time.Duration
			rests []time.Duration // before the release, in turn
			n     int
			drops int           // the fewest that land
			hand  time.Duration // dragRest
		}{
			{"to the bar", []point{{from[0] + 100, from[1] / 2}, bar}, 0, rests, 8, 0, dragRest},
			{"to the bar, smooth", smooth(bar, 12), 4 * time.Millisecond, rests, 8, 0, dragRest},
			// The hand-over while the pointer moves makes AppKit miss the
			// release in about every third one: watchRelease ends those.
			{"to the bar, handed over on the way", smooth(bar, 12), 4 * time.Millisecond, rests, 12, 0, 0},
			// Each lands, also one let go before the target's app has said
			// that it takes the drag (#231).
			{"to the target", []point{{from[0] + 380, from[1] + 20}, target}, 0, rests, 8, 8, dragRest},
			{"to the target, smooth", smooth(target, 12), 4 * time.Millisecond, rests, 8, 8, dragRest},
			{"to the target and rest", smooth(target, 16), 8 * time.Millisecond, []time.Duration{400 * time.Millisecond}, 6, 6, dragRest},
		} {
			rest := dragRest
			dragRest = tc.hand
			landed, watched := 0, cw.b.dnd.watched.Load()
			var still time.Duration
			for i := range tc.n {
				evs, started, pressed, longest = nil, false, false, 0
				pause := tc.rests[i%len(tc.rests)]
				done, rescued := make(chan struct{}), false
				go func() {
					defer close(done)
					testutil.PostMouse(testutil.MouseMove, from[0], from[1])
					time.Sleep(60 * time.Millisecond)
					testutil.PostMouse(testutil.MouseDown, from[0], from[1])
					time.Sleep(60 * time.Millisecond)
					testutil.PostMouse(testutil.MouseDrag, from[0]+10, from[1])
					time.Sleep(80 * time.Millisecond)
					for _, p := range tc.path {
						testutil.PostMouse(testutil.MouseDrag, p[0], p[1])
						time.Sleep(tc.every)
					}
					time.Sleep(pause)
					end := tc.path[len(tc.path)-1]
					testutil.PostMouse(testutil.MouseUp, end[0], end[1])
					time.Sleep(800 * time.Millisecond)
					for range 20 { // a hang must fail the test, not stop it
						if time.Now().UnixMilli()-polled.Load() < 500 {
							return
						}
						time.Sleep(200 * time.Millisecond)
					}
					rescued = true
					testutil.PostMouse(testutil.MouseUp, end[0], end[1])
				}()
				for over := false; !over; {
					run(20 * time.Millisecond)
					select {
					case <-done:
						over = true
					default:
					}
				}
				run(100 * time.Millisecond)
				if rescued {
					t.Errorf("%s, rest %v: the app hung until another release", tc.name, pause)
				}
				got := 0
				for more := true; more; {
					select {
					case d := <-drops:
						if got++; d != "row" {
							t.Errorf("%s: dropped %q", tc.name, d)
						}
					default:
						more = false
					}
				}
				landed += min(got, 1)
				still = max(still, longest-pause)
				ends := findAll[DragEndEvent](evs)
				if !started || got > 1 || len(ends) != 1 || got == 1 && ends[0].Action != DragCopy {
					t.Errorf("%s, rest %v: started %v, %d drops, ends %+v; want one end", tc.name, pause, started, got, ends)
				}
				if cw.b.dnd.own != nil || cw.b.dnd.out != nil {
					t.Errorf("%s: a drag is left over", tc.name)
				}
			}
			dragRest = rest
			t.Logf("%s: %d of %d landed, %d releases missed, the app's loop stood still for at most %v besides the rest",
				tc.name, landed, tc.n, cw.b.dnd.watched.Load()-watched, still)
			if landed < tc.drops {
				t.Errorf("%s: %d of %d drops landed, want at least %d", tc.name, landed, tc.n, tc.drops)
			}
			most := 700 * time.Millisecond
			if tc.hand == 0 && runtime.GOARCH == "amd64" {
				// GitHub's Intel Macs are slow: watchRelease has ended a
				// missed release after 1.9 s there.
				most = 3 * time.Second
			}
			if still > most {
				t.Errorf("%s: the app's loop stood still for %v", tc.name, still)
			}
		}
	})
}

// TestCocoaDropFromRefusingE2E drags with the real pointer to another
// application's window, rests on the half of it that takes nothing, and
// lets go within a frame of reaching the half that does, before that app
// has said so. Every drop lands when the app has told its window
// beforehand where it takes drops (#273). How many do without that is
// logged: that is what AppKit makes of a drop after the answer "none".
func TestCocoaDropFromRefusingE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t)
	for _, mode := range []string{"half", "areas"} {
		t.Run(mode, func(t *testing.T) {
			drops := startDropTarget(t, mode)
			onMain(func() { dropFromRefusing(t, mode == "areas", drops) })
		})
	}
}

func dropFromRefusing(t *testing.T, all bool, drops <-chan string) {
	a := NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "drag out of me", Width: 400, Height: 300, Positioned: true, ScreenX: 60, ScreenY: 120})
	if err != nil {
		t.Error(err)
		return
	}
	w.Framebuffer().Clear(gfx.RGBA(200, 220, 255, 255))
	w.Present()
	started, pressed := false, false
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				switch e := ev.(type) {
				case ButtonEvent:
					pressed = e.Pressed
				case PointerEvent:
					if e.Kind == PointerMove && !started && pressed {
						started = w.StartDrag(map[string][]byte{"text/plain": []byte("row")})
					}
				}
			}
		}
	}
	run(500 * time.Millisecond)
	const n = 12
	landed := 0
	for i := range n {
		started, pressed = false, false
		rest := []time.Duration{0, 4 * time.Millisecond, 12 * time.Millisecond, 24 * time.Millisecond}[i%4]
		done := make(chan struct{})
		go func() {
			defer close(done)
			post := func(typ testutil.MouseType, x, y float64, then time.Duration) {
				testutil.PostMouse(typ, x, y)
				time.Sleep(then)
			}
			post(testutil.MouseMove, 160, 220, 60*time.Millisecond)
			post(testutil.MouseDown, 160, 220, 60*time.Millisecond)
			post(testutil.MouseDrag, 170, 220, 80*time.Millisecond)
			post(testutil.MouseDrag, 440, 240, 20*time.Millisecond)
			for x := 640.0; x <= 700; x += 10 { // the half that takes nothing
				post(testutil.MouseDrag, x, 270, 30*time.Millisecond)
			}
			time.Sleep(200 * time.Millisecond)
			post(testutil.MouseDrag, 850, 270, rest)
			post(testutil.MouseUp, 850, 270, 700*time.Millisecond)
		}()
		for over := false; !over; {
			run(20 * time.Millisecond)
			select {
			case <-done:
				over = true
			default:
			}
		}
		if !started {
			t.Errorf("drag %d did not start", i)
		}
		select {
		case <-drops:
			landed++
		default:
			// Right after the pointer arrives the button may be up
			// before macOS has asked about the new place, and then the
			// answer for the old one stands, whatever the areas say.
			// GitHub's Mac lost such drops after rests of 0 to 2 ms, so
			// short rests are only counted. Without the areas it loses
			// the drops after 12 ms too.
			if all && rest >= 12*time.Millisecond {
				t.Errorf("drop %d, let go %v after the pointer reached the half that takes it, is lost", i, rest)
			}
		}
	}
	t.Logf("%d of %d drops landed", landed, n)
}
