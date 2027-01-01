//go:build linux || windows || darwin

// Command wintest drives a window with widgets by itself, drawn by the
// graphics card or for comparison by the CPU renderer, and reports how fast
// that went and whether anything went wrong:
//
//	go run ./radui/gfx/gpu/internal/wintest -out /tmp/wintest
//
// Scenes that end in a still picture write what the CPU renderer makes of it
// to the directory -out, and wait there for a screenshot of the window. The
// program needs no input and takes none from the mouse.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	cpu := flag.Bool("cpu", false, "use the CPU renderer")
	out := flag.String("out", "", "directory for the CPU renderer's pictures of the still scenes")
	w := flag.Int("w", 1000, "width of the window")
	h := flag.Int("h", 760, "height of the window")
	full := flag.Bool("fullscreen", false, "fill the screen that the window is on after -wait")
	wait := flag.Duration("wait", 2*time.Second, "time before the first scene, to move the window to a screen")
	still := flag.Duration("still", 1500*time.Millisecond, "how long still scenes stay")
	rounds := flag.Int("rounds", 1, "how often to run the scenes; the memory in use is reported after each round")
	grey := flag.Bool("grey", false, "antialias text in grey, as in the pictures of -out, to compare the two")
	check := flag.Bool("check", false, "compare the screen with the CPU renderer's picture in the still scenes (not on Wayland); on Windows nothing may cover the window")
	only := flag.String("only", "", "run only the scenes with this in their name")
	flag.Parse()

	t := &test{out: *out, check: *check, still: *still, full: *full, only: *only, grey: *grey, rounds: *rounds, size: [2]int{*w, *h}}
	if !*cpu {
		t.renderer = gpu.New(nil)
	}
	if err := t.run(*wait); err != nil {
		log.Fatal(err)
	}
}

type test struct {
	win      *window.Window
	root     *widget.Root
	renderer *gpu.Renderer
	out      string
	check    bool
	still    time.Duration
	full     bool
	only     string
	size     [2]int
	rounds   int
	round    int
	grey     bool
	themes   map[string]*widget.Theme

	list   *widget.List
	tabs   *widget.Tabs
	stage  *stage
	stage2 *stage // of the second window

	started time.Time
	frames  []time.Duration // it took to draw them
	began   []time.Time
	wrong   []string
	table   []string
	info    window.RendererInfo
}

func (t *test) options(title string) window.Options {
	o := window.Options{Title: title, AppID: "win.radon.radgo.wintest", Width: t.size[0], Height: t.size[1]}
	if t.renderer != nil { // not a nil pointer in an interface
		o.Renderer = t.renderer
	}
	return o
}

func (t *test) run(wait time.Duration) error {
	t.started = time.Now()
	build := func(r *widget.Root) widget.Widget {
		t.root, t.win = r, r.Window()
		t.theme(widget.Light, 0)
		r.OnFrame = func(f widget.FrameInfo) {
			t.frames, t.began = append(t.frames, f.Duration), append(t.began, f.Start)
			if i := t.win.RendererInfo(); fmt.Sprint(i) != fmt.Sprint(t.info) {
				t.info = i
				log.Printf("after %v: graphics card %v %q, error %v", time.Since(t.started).Round(time.Millisecond), i.GPU, i.Card, i.Err)
				if i.NoHelper != nil {
					log.Printf("the driver runs in the app: %v", i.NoHelper)
				}
			}
		}
		r.After(wait, t.begin)
		return t.content()
	}
	err := widget.RunApp(context.Background(), &widget.AppOptions{Window: t.options("radgo window test"), NoFollowSystem: true}, build)
	if err != nil {
		return err
	}
	fmt.Println("\nscene                 frames   a second   to draw: median    95 %    longest   longest gap")
	for _, l := range t.table {
		fmt.Println(l)
	}
	if len(t.wrong) > 0 {
		return errors.New("went wrong:\n" + strings.Join(t.wrong, "\n"))
	}
	fmt.Println("nothing went wrong")
	return nil
}

func (t *test) begin() {
	w, h := t.win.FramebufferSize()
	log.Printf("the window has %d x %d pixels, scale %g", w, h, t.win.Scale())
	if t.check {
		if err := keepInFront(t.win); err != nil {
			t.fail("%v", err)
		}
	}
	if t.full {
		t.win.SetFullscreen(true)
	}
	t.root.After(time.Second, func() {
		if t.full {
			w, h := t.win.FramebufferSize()
			log.Printf("on the whole screen: %d x %d pixels, scale %g", w, h, t.win.Scale())
		}
		t.next(t.scenes())
	})
}

func (t *test) fail(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	t.wrong = append(t.wrong, s)
	log.Print("WRONG: ", s)
}

// scene is a part of the test. begin starts it; each, if there is one, runs
// before every frame for the time that the scene takes. A still scene is
// kept for a screenshot.
type scene struct {
	name  string
	took  time.Duration
	begin func()
	each  func(at time.Duration)
	end   func()
	still bool
	cpu   bool // the graphics card need not draw it at the end
}

const settle = 500 * time.Millisecond

func (t *test) next(scenes []scene) {
	for len(scenes) > 0 && !strings.Contains(scenes[0].name, t.only) {
		scenes = scenes[1:]
	}
	if len(scenes) == 0 {
		t.memory()
		if t.round++; t.round < t.rounds {
			t.next(t.scenes())
			return
		}
		t.win.Close()
		return
	}
	s := scenes[0]
	log.Print("scene ", s.name)
	if s.begin != nil {
		s.begin()
	}
	t.frames, t.began = nil, nil
	start := time.Now()
	stop := func() {}
	if s.each != nil {
		stop = t.root.Animate(func(time.Time) bool { s.each(time.Since(start)); return true })
	}
	t.root.After(s.took, func() {
		stop()
		if s.each != nil {
			t.report(s.name, time.Since(start))
		}
		if i := t.win.RendererInfo(); t.renderer != nil && !i.GPU && !s.cpu {
			t.fail("%s: the graphics card doesn't draw the window: %v", s.name, i.Err)
		}
		rest := time.Duration(0)
		if s.still {
			// What was scrolled comes to rest first.
			rest = settle + t.still
			t.root.After(settle, func() { t.picture(s.name) })
		}
		t.root.After(rest, func() {
			if s.end != nil {
				s.end()
			}
			t.root.After(200*time.Millisecond, func() { t.next(scenes[1:]) })
		})
	})
}

func (t *test) report(name string, took time.Duration) {
	if len(t.frames) < 2 {
		t.fail("%s: %d frames in %v", name, len(t.frames), took)
		return
	}
	gap := time.Duration(0)
	for i := range t.began[1:] {
		gap = max(gap, t.began[i+1].Sub(t.began[i]))
	}
	d := slices.Sorted(slices.Values(t.frames))
	ms := func(d time.Duration) string { return fmt.Sprintf("%7.2f ms", d.Seconds()*1000) }
	t.table = append(t.table, fmt.Sprintf("%-20s %7d %10.1f   %s %s %s %s", name, len(d), float64(len(d))/took.Seconds(),
		ms(d[len(d)/2]), ms(d[len(d)*95/100]), ms(d[len(d)-1]), ms(gap)))
}

// picture writes what the CPU renderer makes of the window. Menus have
// windows of their own and aren't in it.
func (t *test) picture(name string) {
	name = strings.ReplaceAll(name, " ", "-")
	log.Print("STILL ", name)
	if t.out == "" && !t.check {
		return
	}
	w, h := t.win.FramebufferSize()
	s := gfx.NewSurface(w, h)
	s.Scale(t.win.Scale(), t.win.Scale())
	t.root.Paint(s)
	t.save(name+"-cpu", s)
	if !t.check {
		return
	}
	got, err := onScreen(t.win)
	if err != nil {
		t.fail("%s: %v", name, err)
		return
	}
	t.save(name+"-screen", got)
	// Menus and the second windows cover the picture.
	if name != "menu" && name != "two-windows" && name != "see-through-window" {
		t.compare(name, got, s)
	}
}

// compare fails the test if the window doesn't look as the CPU draws it.
func (t *test) compare(name string, got, want *gfx.Surface) {
	const most = 4 // levels of 255
	n, worst := 0, 0
	round := int(9 * t.win.Scale()) // Windows 11 rounds the lower corners off
	for y := range want.H {
		for x := range want.W {
			if y >= want.H-round && (x < round || x >= want.W-round) {
				continue
			}
			if whole := t.win.Scale() == math.Trunc(t.win.Scale()); !whole && (x == want.W-1 || y == want.H-1) {
				continue // may not be in the window
			}
			off := 0
			for k := range 3 {
				d := int(got.Pix[y*got.Stride+4*x+k]) - int(want.Pix[y*want.Stride+4*x+k])
				off = max(off, d, -d)
			}
			if off > most {
				n++
			}
			worst = max(worst, off)
		}
	}
	log.Printf("%s: the screen differs from the CPU's picture by at most %d levels", name, worst)
	if n > want.W*want.H/100000 {
		t.fail("%s: %d pixels of the screen differ by more than %d levels", name, n, most)
	}
}

func (t *test) save(name string, s *gfx.Surface) {
	if t.out == "" {
		return
	}
	err := os.MkdirAll(t.out, 0o755)
	if err == nil {
		var f *os.File
		if f, err = os.Create(filepath.Join(t.out, name+".png")); err == nil {
			err = errors.Join(png.Encode(f, s), f.Close())
		}
	}
	if err != nil {
		t.fail("%v", err)
	}
}

func (t *test) wheel(dy float64) {
	w, h := t.win.Size()
	t.root.Handle(window.ScrollEvent{Window: t.win, X: float64(w) / 4, Y: float64(h) / 2, DY: dy, Precise: dy != math.Trunc(dy)})
}

func (t *test) theme(s widget.Scheme, scrim float64) {
	key := fmt.Sprint(s, scrim)
	th := t.themes[key]
	if th == nil {
		var err error
		if th, err = widget.NewTheme(s); err != nil {
			t.fail("%v", err)
			return
		}
		th.ScrimBlur, th.NoSubpixelText = scrim, t.grey
		if t.themes == nil {
			t.themes = map[string]*widget.Theme{}
		}
		t.themes[key] = th
	}
	t.root.SetTheme(th)
}

func (t *test) scenes() []scene {
	const sec = time.Second
	const hitch = 500 * time.Millisecond // for the CPU renderer to take over
	var stop func(most time.Duration)
	var closeMenu func()
	var dialog *widget.Dialog
	var second *widget.Root
	down := func(speed float64) func(time.Duration) {
		return func(at time.Duration) { t.wheel(math.Copysign(speed, math.Sin(at.Seconds()*math.Pi))) }
	}
	show := func(k int) func() { return func() { t.tabs.Select(0); t.stage.kind = k } }
	each := func(at time.Duration) { t.stage.at = at; t.root.Invalidate() }
	open := func(o window.Options) {
		var err error
		second, err = t.root.App().OpenWindow(o, func(*widget.Root) widget.Widget {
			t.stage2 = &stage{kind: gradient}
			if o.Translucent {
				t.stage2.kind = glass
			}
			return t.stage2
		})
		if err != nil {
			t.fail("a second window: %v", err)
		}
	}
	all := []scene{
		{name: "start", took: 2 * sec, begin: func() { t.tabs.Select(1) }, still: true},
		{name: "scroll list", took: 3 * sec, begin: func() { t.tabs.Select(2) }, each: down(9)},
		{name: "scroll by fractions", took: 3 * sec, each: down(2.3), still: true},
		{name: "scroll text", took: 3 * sec, begin: func() { t.tabs.Select(3) }, each: down(9), still: true},
		{name: "dialog", took: sec, begin: func() {
			dialog = t.root.Alert("A dialog", "It has a soft shadow, and the window behind it is dimmed.", nil)
		}, still: true, end: func() { dialog.Close() }},
		{name: "dialog on blur", took: sec, begin: func() {
			t.theme(widget.Light, 8)
			dialog = t.root.Alert("A dialog", "The window behind it is blurred.", nil)
		}, still: true, end: func() { dialog.Close(); t.theme(widget.Light, 0) }},
		{name: "menu", took: sec, begin: func() {
			closeMenu = t.root.PopupMenu([]*widget.MenuItem{{Label: "Cut", Shortcut: "Primary+X"}, {Label: "Copy"}, widget.Sep(),
				{Label: "More", Submenu: []*widget.MenuItem{{Label: "Even more"}}}}, gfx.Pt(200, 200), nil)
		}, still: true, end: func() { closeMenu() }},
		{name: "dark", took: sec, begin: func() { t.theme(widget.Dark, 0); t.tabs.Select(1) }, still: true},
		{name: "resize", took: 3 * sec, each: func(at time.Duration) {
			if !t.full {
				d := int(120 * math.Sin(at.Seconds()*math.Pi))
				t.win.SetSize(t.size[0]+d, t.size[1]+d/2)
			}
			t.root.Invalidate()
		}, end: func() { t.theme(widget.Light, 0) }},
		{name: "hide and show", took: 2 * sec, begin: func() {
			t.win.Hide()
			t.root.After(700*time.Millisecond, func() { t.frames = nil; t.win.Show() })
		}, end: func() {
			if len(t.frames) == 0 {
				t.fail("nothing was drawn after Show")
			}
		}, still: true},
		{name: "picture twice as large", took: 3 * sec, begin: show(scaled), each: each},
		{name: "gradient", took: 3 * sec, begin: show(gradient), each: each, still: true},
		{name: "fading layer", took: 3 * sec, begin: show(fading), each: each},
		{name: "shadows", took: 3 * sec, begin: show(shadows), each: each, still: true},
		{name: "blurred backdrop", took: 3 * sec, begin: show(backdrop), each: each, still: true},
		{name: "text all over", took: 3 * sec, begin: show(words), each: each, still: true},
		{name: "two windows", took: 3 * sec, begin: func() { show(gradient)(); open(t.options("radgo window test, second")) },
			each: func(at time.Duration) {
				each(at)
				t.stage2.at = at
				t.stage2.Invalidate()
			}, still: true, end: func() { second.Window().Close() }},
		{name: "see-through window", took: sec, begin: func() {
			o := t.options("radgo window test, see-through")
			o.Translucent, o.Width, o.Height = true, 500, 400
			open(o)
		}, still: true, end: func() { second.Window().Close() }},
		{name: "helper killed", took: sec, begin: func() { show(gradient)(); stop = t.watch(); t.kill() }, each: each, cpu: true, still: true,
			end: func() { stop(hitch) }},
		{name: "after that", took: 12 * sec, each: each},
		// Its last frame may be lost, and nothing moves.
		{name: "helper killed at rest", took: sec, begin: func() { show(shadows)(); t.root.Invalidate(); t.root.After(sec/2, t.kill) }, cpu: true, still: true},
		{name: "after that", took: 18 * sec, each: each},
		{name: "helper hangs", took: 7 * sec, begin: func() { show(gradient)(); stop = t.watch(); t.harm("stopped", suspend) }, each: each, cpu: true, still: true,
			end: func() { stop(5 * sec) }},
	}
	if t.round > 0 {
		// A card that is lost more often is given up.
		i := slices.IndexFunc(all, func(s scene) bool { return s.name == "helper killed" })
		all = all[:i]
	}
	return all
}

// kill ends the process that runs the graphics driver, as if that had
// crashed.
func (t *test) kill() {
	t.harm("killed", func(pid int) error {
		p, err := os.FindProcess(pid)
		if err == nil {
			err = p.Kill()
		}
		return err
	})
}

// harm does something bad to the helper.
func (t *test) harm(what string, do func(pid int) error) {
	if t.renderer == nil {
		return
	}
	pids := helpers()
	for _, pid := range pids {
		if err := do(pid); err != nil {
			t.fail("the helper can't be %s: %v", what, err)
		}
	}
	log.Printf("%s %d helpers", what, len(pids))
	if len(pids) != 1 {
		t.fail("there were %d helpers", len(pids))
	}
}

// watch measures how long the app is too busy to do anything else, until the
// function that it returns is called with what may be the longest.
func (t *test) watch() (stop func(most time.Duration)) {
	worst, last, on := time.Duration(0), time.Now(), true
	var tick func()
	tick = func() {
		worst = max(worst, time.Since(last)-5*time.Millisecond)
		if last = time.Now(); on {
			t.root.After(5*time.Millisecond, tick)
		}
	}
	t.root.After(5*time.Millisecond, tick)
	return func(most time.Duration) {
		on = false
		worst = max(worst, time.Since(last)-5*time.Millisecond)
		log.Printf("the app stood still for %v at most", worst.Round(time.Millisecond))
		if worst > most {
			t.fail("the app stood still for %v", worst)
		}
	}
}

// memory logs what this process and its helpers have in use.
func (t *test) memory() {
	log.Print("memory: the program ", memory(os.Getpid()))
	for _, pid := range helpers() {
		log.Print("memory: the helper ", memory(pid))
	}
}

func (t *test) content() widget.Widget {
	t.stage = &stage{}
	area := widget.NewTextArea()
	area.SetText(strings.Repeat("The quick brown fox jumps over the lazy dog, and goes on to the next line. Ünïcödé, שלום, 你好.\n", 1200)) // more than is scrolled through
	t.list = widget.NewList(5000, func(i int) string { return fmt.Sprintf("Row %d of the list", i+1) })
	table := widget.NewTable([]widget.TableColumn{{Title: "Name"}, {Title: "Size", Width: 90, Align: text.AlignRight}}, 5000, func(r, c int) string {
		if c == 0 {
			return fmt.Sprintf("file-%04d", r)
		}
		return fmt.Sprint((r * 7919) % 100000)
	})
	controls := widget.Column(
		widget.NewHeading("Buttons"),
		widget.Row(widget.NewButton("Normal", nil), widget.NewPrimaryButton("Primary", nil), widget.NewSwitch("Wi-Fi", nil), widget.NewCheckbox("Check me", nil)),
		widget.Row(widget.Grow(widget.NewSlider(0, 100, 40, nil), 1), widget.NewSpinBox(1, 99, 7, 1, nil)),
		widget.NewProgressBar(0.6),
		widget.Row(widget.NewDropdown([]string{"Small", "Medium", "Large"}, 1, nil), widget.NewCountBadge(7), widget.NewChip("Chip"), widget.NewAvatar("Ada Lovelace")),
		widget.Row(widget.WithSize(widget.NewImage(photo(320, 200)), 320, 200), widget.NewColorPicker(gfx.RGB(200, 60, 120), nil)),
		widget.NewParagraph(strings.Repeat("Wrapped text that goes on for several lines. ", 12)),
	).WithPadding(widget.Pad(14)).WithAlign(widget.AlignStretch)
	t.tabs = widget.NewTabs().
		AddTab("Stage", t.stage).
		AddTab("Controls", widget.NewScrollView(controls)).
		AddTab("Lists", widget.Row(widget.Grow(t.list, 1), widget.Grow(table, 1)).WithAlign(widget.AlignStretch)).
		AddTab("Text", area)
	return t.tabs
}
