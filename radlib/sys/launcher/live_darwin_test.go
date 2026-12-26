//go:build darwin

package launcher

// The live test on macOS: the badge, the progress bar and the attention
// request are set on this process's Dock tile and read back through
// AppKit, and the badge through LaunchServices too (lsappinfo). Run it
// in a graphical session with RADLIB_LAUNCHER_LIVE=1: the test shows a
// Dock icon for a few seconds, without becoming the active application,
// with a badge "7" and a bar that goes from a tenth to nine tenths.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// liveCalls carries work to the main thread while the live tests run.
var liveCalls chan func()

func init() {
	if os.Getenv("RADLIB_LAUNCHER_LIVE") != "1" {
		return
	}
	runtime.LockOSThread() // the main goroutine stays on the main thread
	liveCalls = make(chan func())
	mainThread = func(m *testing.M) {
		go testutil.IsolatedMain(m) // ends the program itself
		for f := range liveCalls {
			f()
		}
	}
}

// onMain runs f on the main thread, in an autorelease pool, and then
// turns the run loop for wait. f must not call t.Fatal or t.Skip.
func onMain(wait time.Duration, f func()) {
	done := make(chan struct{})
	liveCalls <- func() {
		defer close(done)
		pool := objc.PoolPush()
		defer objc.PoolPop(pool)
		f()
		for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			date := objc.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 0.02)
			objc.Class("NSRunLoop").Send("currentRunLoop").Send("runUntilDate:", date)
		}
	}
	<-done
}

// liveStatusLabel asks LaunchServices for this process's badge.
func liveStatusLabel() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsappinfo", "info", "-only", "StatusLabel",
		"-app", fmt.Sprintf("#%d", os.Getpid())).CombinedOutput()
	if err != nil {
		return "lsappinfo: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// livePicture renders view as AppKit would draw it and returns a colour
// sample (NSColor descriptions) across the bar's middle line.
func livePicture(view objc.ID) []string {
	bounds := view.SendRect("bounds")
	rep := view.Send("bitmapImageRepForCachingDisplayInRect:", bounds)
	if rep == 0 {
		return nil
	}
	view.Send("cacheDisplayInRect:toBitmapImageRep:", bounds, rep)
	w, h := int(rep.SendUint("pixelsWide")), int(rep.SendUint("pixelsHigh"))
	if w == 0 || h == 0 {
		return nil
	}
	// Bitmap rows count from the top; the bar is barInset points from
	// the bottom of a view bounds.Size.H points high.
	y := h - int(float64(h)*(barInset+barHeight/2)/bounds.Size.H)
	var out []string
	for x := 0; x < w; x += max(1, w/64) {
		c := rep.Send("colorAtX:y:", x, y)
		out = append(out, c.Send("description").GoString())
	}
	return out
}

func TestLiveLauncherDarwin(t *testing.T) {
	if os.Getenv("RADLIB_LAUNCHER_LIVE") != "1" {
		t.Skip("set RADLIB_LAUNCHER_LIVE=1 to use this process's Dock tile")
	}
	var (
		e      *Entry
		err    error
		skip   string
		app    objc.ID
		bounce int64
	)
	// Before the first onMain, whose autorelease pool needs the runtime.
	if ferr := errors.Join(objc.Framework("AppKit"), objc.Framework("CoreGraphics")); ferr != nil {
		t.Skip(ferr)
	}
	onMain(time.Second, func() {
		session, cerr := objc.CallFunc("CGSessionCopyCurrentDictionary")
		if cerr != nil || session == 0 {
			skip = "no window server session"
			return
		}
		objc.CallFunc("CFRelease", session)
		app = objc.Class("NSApplication").Send("sharedApplication")
		// NSApplicationActivationPolicyRegular: a Dock icon, not active.
		app.Send("setActivationPolicy:", 0)
		e, err = New(context.Background(), nil)
	})
	if skip != "" {
		t.Skip(skip)
	}
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer onMain(200*time.Millisecond, func() {
		e.Close()
		app.Send("setActivationPolicy:", 2) // Prohibited, as before
	})

	// Read the tile back: the badge, and the bar if there is one.
	type tile struct {
		badge    string
		view     objc.ID // the tile's content view
		content  bool
		value    float64
		min, max float64
		unsure   bool
		picture  []string
	}
	read := func(picture bool) (r tile) {
		onMain(0, func() {
			dt := app.Send("dockTile")
			r.badge = dt.Send("badgeLabel").GoString()
			view := dt.Send("contentView")
			if view == 0 {
				return
			}
			r.view, r.content = view, true
			// The image view may have subviews of its own.
			var bar objc.ID
			for _, v := range view.Send("subviews").Items() {
				if v.SendBool("isKindOfClass:", objc.Class("NSProgressIndicator")) {
					bar = v
				}
			}
			if bar == 0 {
				return
			}
			r.value, r.min, r.max = bar.SendFloat("doubleValue"), bar.SendFloat("minValue"), bar.SendFloat("maxValue")
			r.unsure = bar.SendBool("isIndeterminate")
			if picture {
				r.picture = livePicture(view)
			}
		})
		return r
	}
	set := func(what string, wait time.Duration, f func() error) {
		var err error
		onMain(wait, func() { err = f() })
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if r := read(false); r.badge != "" || r.content {
		t.Errorf("before any setter: badge %q, content view %v", r.badge, r.content)
	}

	set("SetCount(7)", time.Second, func() error { return e.SetCount(7) })
	if r := read(false); r.badge != "7" {
		t.Errorf("badgeLabel = %q after SetCount(7)", r.badge)
	}
	label := liveStatusLabel()
	t.Logf("LaunchServices: %s", label)
	if strings.Contains(label, `"label"=`) && !strings.Contains(label, `"label"="7"`) {
		t.Errorf("LaunchServices has another badge than 7: %s", label)
	}

	var pictures [][]string
	var first objc.ID
	for _, p := range []float64{0.1, 0.9} {
		set(fmt.Sprintf("SetProgress(%v)", p), 1500*time.Millisecond, func() error { return e.SetProgress(p) })
		r := read(true)
		t.Logf("after SetProgress(%v): badge %q, content view %v, bar %v of %v..%v, indeterminate %v",
			p, r.badge, r.content, r.value, r.min, r.max, r.unsure)
		if !r.content || r.value != p || r.min != 0 || r.max != 1 || r.unsure || r.badge != "7" {
			t.Errorf("SetProgress(%v) read back as %+v", p, r)
		}
		pictures = append(pictures, r.picture)
		// The Dock does not redraw a bar it has shown: each value
		// needs a new view. Holding the first keeps its address its own.
		if first == 0 {
			first = r.view
			onMain(0, func() { first.Retain() })
			defer onMain(0, first.Release)
		} else if r.view == first {
			t.Error("SetProgress kept the view the Dock had already drawn")
		}
	}
	differ := 0
	for i := range min(len(pictures[0]), len(pictures[1])) {
		if pictures[0][i] != pictures[1][i] {
			differ++
		}
	}
	// A rendering of the tile's view, not of the Dock itself: it says
	// whether the bar draws at all.
	t.Logf("bar drawing: %d of %d samples along the bar differ between 10%% and 90%% (0 would mean the bar does not show)",
		differ, len(pictures[0]))
	if len(pictures[0]) > 0 {
		t.Logf("samples at 90%%: %q ... %q", pictures[1][len(pictures[1])/4], pictures[1][len(pictures[1])*3/4])
	}

	set("SetUrgent(true)", 300*time.Millisecond, func() error {
		err := e.SetUrgent(true)
		if d, ok := e.be.(*dock); ok {
			bounce = d.request
		}
		return err
	})
	t.Logf("requestUserAttention: request %d", bounce)
	var active bool
	onMain(0, func() { active = app.SendBool("isActive") })
	if active {
		t.Log("the test process is the active application")
	}
	set("SetUrgent(false)", 0, func() error { return e.SetUrgent(false) })
	if d, ok := e.be.(*dock); ok && d.request != 0 {
		t.Errorf("request %d still pending after SetUrgent(false)", d.request)
	}

	set("SetProgress(-1)", 300*time.Millisecond, func() error { return e.SetProgress(-1) })
	if r := read(false); r.content || r.badge != "7" {
		t.Errorf("after SetProgress(-1): badge %q, content view %v", r.badge, r.content)
	}
	set("SetCount(0)", 300*time.Millisecond, func() error { return e.SetCount(0) })
	if r := read(false); r.badge != "" {
		t.Errorf("badgeLabel = %q after SetCount(0)", r.badge)
	}

	// Close takes away what is still set.
	set("set again", 300*time.Millisecond, func() error { return errors.Join(e.SetCount(12), e.SetProgress(0.5)) })
	set("Close", 500*time.Millisecond, e.Close)
	if r := read(false); r.badge != "" || r.content {
		t.Errorf("after Close: badge %q, content view %v", r.badge, r.content)
	}
	t.Logf("LaunchServices after Close: %s", liveStatusLabel())
}
