//go:build linux && (amd64 || arm64)

// Command showtest shows moving pictures in a Wayland window the way the
// GPU renderer does, and prints how that went: which card and layout, how
// many refreshes of the screen it missed, how long each step took, and
// whether the compositor put the pictures on the screen without a copy of
// its own.
//
// Every picture that the compositor gives back is painted red at once, and
// painted over before it is shown again. Red on the screen is a fault: a
// picture was given back too early.
package main

import (
	"flag"
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/present"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func main() {
	var o options
	flag.StringVar(&o.card, "card", "", "part of the card's name; without it the one that the compositor uses")
	flag.IntVar(&o.w, "w", 1024, "width of the window")
	flag.IntVar(&o.h, "h", 768, "height of the window")
	flag.StringVar(&o.output, "fullscreen", "", "name of the output to fill, such as HDMI-A-3; empty for a window")
	flag.DurationVar(&o.length, "time", 8*time.Second, "how long to show pictures")
	flag.BoolVar(&o.red, "red", true, "paint returned pictures red")
	flag.BoolVar(&o.translucent, "translucent", false, "a window that one can see through")
	flag.BoolVar(&o.implicit, "implicit", false, "act as if the compositor had no explicit synchronization")
	flag.IntVar(&o.load, "load", 0, "extra full layers to draw in each frame, to keep the card busy")
	flag.BoolVar(&o.resize, "resize", false, "change the size of the window all the time")
	flag.Parse()
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "showtest:", err)
		os.Exit(1)
	}
}

type options struct {
	card, output                       string
	w, h, load                         int
	length                             time.Duration
	red, translucent, implicit, resize bool
}

type output struct {
	wl      *wayland.Output
	name    string
	refresh int32
}

func run(o options) error {
	display, err := wayland.Dial()
	if err != nil {
		return err
	}
	conn := display.Conn()
	defer conn.Close()
	reg, err := display.GetRegistry()
	if err != nil {
		return err
	}
	if err := conn.Roundtrip(); err != nil {
		return err
	}
	comp, wm, timing := &wayland.Compositor{}, &wayland.WmBase{}, &wayland.Presentation{}
	for _, b := range []struct {
		iface string
		ver   uint32
		p     *wayland.Proxy
		obj   wayland.Object
	}{
		{"wl_compositor", 4, &comp.Proxy, comp}, {"xdg_wm_base", 1, &wm.Proxy, wm}, {"wp_presentation", 1, &timing.Proxy, timing},
	} {
		g, ok := reg.Find(b.iface)
		if !ok || g.Version < b.ver {
			return fmt.Errorf("the compositor has no %s of version %d", b.iface, b.ver)
		}
		if err := reg.Bind(g, b.ver, b.p, b.obj); err != nil {
			return err
		}
	}
	var outputs []*output
	for _, g := range reg.Globals {
		if g.Interface == "wl_output" && g.Version >= 4 {
			out := &output{wl: &wayland.Output{}}
			if err := reg.Bind(g, 4, &out.wl.Proxy, out.wl); err != nil {
				return err
			}
			outputs = append(outputs, out)
		}
	}
	if o.implicit {
		reg.Globals = without(reg.Globals, "wp_linux_drm_syncobj_manager_v1")
	}
	show, err := present.NewDisplay(reg)
	if err != nil {
		return err
	}
	number, err := show.Card()
	if err != nil {
		return err
	}
	begin := time.Now()
	vo := vulkan.Options{Card: number, Log: func(s string) { fmt.Println("driver:", s) }}
	if o.card != "" {
		vo.Card, vo.Name = 0, o.card
	}
	card, err := vulkan.Open(vo)
	if err != nil {
		return err
	}
	defer card.Close()
	fmt.Printf("card: %s, opened in %v\n", card.Info().Name, time.Since(begin).Round(time.Millisecond))
	if p, r := card.Card(); p != number && r != number {
		fmt.Println("NOTE: the compositor uses another card")
	}

	s := &shower{options: o, conn: conn, card: card, timing: timing, layouts: map[string]int{}}
	if s.surface, err = comp.CreateSurface(); err != nil {
		return err
	}
	names := map[uint32]string{}
	for _, out := range outputs {
		names[out.wl.ID()] = out.wl.Info.Name
	}
	started := time.Now()
	s.surface.OnEnter = func(id uint32) {
		fmt.Printf("%4d ms: on screen %s\n", time.Since(started).Milliseconds(), names[id])
	}
	s.surface.OnLeave = func(id uint32) {
		fmt.Printf("%4d ms: off screen %s\n", time.Since(started).Milliseconds(), names[id])
	}
	if s.chain, err = show.NewChain(card, s.surface, o.translucent); err != nil {
		return err
	}
	defer s.chain.Close()
	xs, err := wm.GetXdgSurface(s.surface)
	if err != nil {
		return err
	}
	top, err := xs.GetToplevel()
	if err != nil {
		return err
	}
	top.OnClose = func() { s.closed = true }
	size, configured := image.Pt(o.w, o.h), false
	top.OnConfigure = func(w, h int32, _ []uint32) {
		if w > 0 && h > 0 && (o.output != "" || !o.resize) {
			size = image.Pt(int(w), int(h))
		}
	}
	xs.OnConfigure = func(serial uint32) { s.size, configured = size, true }
	top.SetTitle("radgo showtest: must never flash red")
	top.SetAppID("radgo-showtest")
	if o.output != "" {
		var on *wayland.Output
		for _, out := range outputs {
			if out.wl.Info.Name == o.output {
				on = out.wl
			}
		}
		if on == nil {
			return fmt.Errorf("no output %s", o.output)
		}
		if err := top.SetFullscreen(on); err != nil {
			return err
		}
	}
	if err := s.surface.Commit(); err != nil {
		return err
	}
	for !configured {
		if err := conn.Dispatch(); err != nil {
			return err
		}
	}
	return s.loop()
}

func without(gs map[uint32]wayland.Global, iface string) map[uint32]wayland.Global {
	for k, g := range gs {
		if g.Interface == iface {
			delete(gs, k)
		}
	}
	return gs
}

type shower struct {
	options
	conn    *wayland.Conn
	card    *vulkan.Device
	timing  *wayland.Presentation
	surface *wayland.Surface
	chain   *present.Chain
	size    image.Point
	closed  bool

	canvas, atlas, crimson device.Texture
	list                   []uint8

	layouts                                map[string]int
	drawT, sendT, attachT, gpuT, latency   []time.Duration
	presented, missed, zeroCopy, discarded int
	refresh                                uint32
	lastAt                                 time.Duration
	flags                                  wayland.PresentedFlags
	painted                                int
	begin                                  time.Time
	tallies                                []tally
}

const flower = 512 // side of the turning shape

func (s *shower) loop() error {
	var err error
	if s.atlas, err = s.card.NewTexture(device.R8, flower, flower, false); err != nil {
		return err
	}
	begin := time.Now()
	s.begin = begin
	ready, waits, frames := true, 0, 0
	type flight struct {
		t    device.Ticket
		sent time.Time
	}
	fences := make(chan flight, 64)
	times := make(chan time.Duration, 4096)
	go func() {
		defer close(times)
		for f := range fences {
			f.t.Wait(time.Second)
			times <- time.Since(f.sent)
		}
	}()
	cpu := processTime()
	for !s.closed && time.Since(begin) < s.length {
		if s.red {
			if err := s.paintRed(); err != nil {
				return err
			}
		}
		if ready {
			if s.resize {
				a := time.Since(begin).Seconds()
				s.size = image.Pt(s.w+int(200*math.Sin(a*3)), s.h+int(150*math.Cos(a*2)))
			}
			p, err := s.chain.Next(s.size)
			if err != nil {
				return err
			}
			if p == nil {
				waits++
				s.second().waits++
			} else {
				k, sent, err := s.show(p, frames, time.Since(begin).Seconds())
				if err != nil {
					return err
				}
				ready = false
				frames++
				cb, err := s.surface.Frame()
				if err != nil {
					return err
				}
				cb.OnDone = func(uint32) { ready = true }
				if err := s.surface.Commit(); err != nil {
					return err
				}
				fences <- flight{k, sent}
			}
		}
		if _, err := s.conn.DispatchTimeout(100 * time.Millisecond); err != nil {
			return err
		}
	}
	length := time.Since(begin)
	cpu = processTime() - cpu
	close(fences)
	for t := range times {
		s.gpuT = append(s.gpuT, t)
	}
	if err := s.card.Err(); err != nil {
		return err
	}
	if s.presented == 0 {
		return fmt.Errorf("no picture was shown, of %d", frames)
	}
	for l, n := range s.layouts {
		fmt.Printf("layout %s: %d frames\n", l, n)
	}
	fmt.Printf("size %v, %d frames in %.1f s: %.1f a second; the screen refreshes %.1f times a second\n",
		s.size, frames, length.Seconds(), float64(frames)/length.Seconds(), 1e9/float64(max(s.refresh, 1)))
	fmt.Printf("shown %d, never shown %d, refreshes missed %d, put on the screen without a copy %d\n", s.presented, s.discarded, s.missed, s.zeroCopy)
	fmt.Printf("flags of the shown ones: %#x (1 at a refresh, 2 clock of the screen, 4 its signal, 8 without a copy)\n", uint32(s.flags))
	fmt.Println("second  sent  shown  never shown  missed  longest gap  no free picture")
	for i, k := range s.tallies {
		fmt.Printf("%6d %5d %6d %12d %7d %9.1f ms %16d\n", i, k.committed, k.presented, k.discarded, k.missed, float64(k.gap)/1e6, k.waits)
	}
	fmt.Printf("the app's processor time: %v a frame; no free picture: %d times; pictures painted red: %d\n",
		(cpu / time.Duration(frames)).Round(time.Microsecond), waits, s.painted)
	fmt.Println("milliseconds             middle    99%    worst")
	for _, l := range []struct {
		name string
		t    []time.Duration
	}{
		{"coverage on the CPU", s.drawT}, {"hand the frame over", s.sendT}, {"attach", s.attachT},
		{"until the card is done", s.gpuT}, {"until it is on the screen", s.latency},
	} {
		slices.Sort(l.t)
		if n := len(l.t); n > 0 {
			ms := func(d time.Duration) float64 { return float64(d) / 1e6 }
			fmt.Printf("%-25s%6.2f %6.2f %7.2f\n", l.name, ms(l.t[n/2]), ms(l.t[n*99/100]), ms(l.t[n-1]))
		}
	}
	return nil
}

func quad(f *device.Frame, p *device.Pass, r image.Rectangle, c gfx.Color, b device.Blend) {
	m := func(v uint8) uint32 { return (uint32(v)*uint32(c.A) + 127) / 255 }
	n := device.Add(&f.Instances, device.FillInstance{
		X0: int16(r.Min.X), Y0: int16(r.Min.Y), X1: int16(r.Max.X), Y1: int16(r.Max.Y),
		Color: m(c.B) | m(c.G)<<8 | m(c.R)<<16 | uint32(c.A)<<24,
	})
	p.Draws = append(p.Draws, device.Draw{Shader: device.Fill, Blend: b, Clip: image.Rectangle{Max: p.Target.Size()}, First: n, Count: 1})
}

// show draws frame n into the window's picture, sends it to the card and
// attaches it.
func (s *shower) show(p *present.Picture, n int, at float64) (device.Ticket, time.Time, error) {
	none := time.Time{}
	if s.canvas == nil || s.canvas.Size() != s.size {
		if s.canvas != nil {
			s.canvas.Free()
		}
		var err error
		if s.canvas, err = s.card.NewTexture(device.BGRA8, s.size.X, s.size.Y, true); err != nil {
			return nil, none, err
		}
	}
	begin := time.Now()
	path := gfx.NewPath()
	for i := range 7 {
		a := at + float64(i)*2*math.Pi/7
		x, y := flower/2+130*math.Cos(a), flower/2+130*math.Sin(a)
		path.Circle(x, y, 100)
	}
	s.list = slices.Grow(s.list[:0], flower*flower)[:flower*flower]
	clear(s.list)
	bounds := image.Rect(0, 0, flower, flower)
	var z gfx.Rasterizer
	z.Runs(path, gfx.Identity, 0.1, bounds, bounds, func(y, x0, x1 int, cov []uint8) {
		row := s.list[y*flower+x0:][:x1-x0]
		if cov != nil {
			copy(row, cov)
			return
		}
		for i := range row {
			row[i] = 255
		}
	})
	s.drawT = append(s.drawT, time.Since(begin))

	sent := time.Now()
	f, err := s.card.NewFrame()
	if err != nil {
		return nil, none, err
	}
	copy(f.Upload(s.atlas, bounds, true), s.list)
	back := gfx.RGB(245, 246, 250)
	if s.translucent {
		back = gfx.RGBA(20, 24, 40, 150)
	}
	pass := f.Pass(s.canvas, device.Discard, [4]float32{})
	all := image.Rectangle{Max: s.size}
	quad(f, pass, all, back, device.Replace)
	for range s.load {
		quad(f, pass, all, gfx.RGBA(back.R, back.G, back.B, 3), device.Over)
	}
	x := n * 8 % s.size.X
	quad(f, pass, image.Rect(x, 0, x+24, s.size.Y), gfx.RGB(20, 20, 20), device.Over)
	at0 := s.size.Div(2).Sub(image.Pt(flower/2, flower/2))
	i := device.Add(&f.Instances, device.FillInstance{
		X0: int16(at0.X), Y0: int16(at0.Y), X1: int16(at0.X + flower), Y1: int16(at0.Y + flower),
		Flags: device.HasCoverage, Color: 0xc8000000 | 0x46<<16 | 0x1e<<8 | 0x96,
	})
	pass.Draws = append(pass.Draws, device.Draw{
		Shader: device.Fill, Blend: device.Over, Textures: [device.Slots]device.Texture{s.atlas}, Clip: all, First: i, Count: 1,
	})
	// Only what red can't have touched could be left out, so all of it is
	// copied.
	s.chain.Copy(f, p, s.canvas, []image.Rectangle{all})
	k, err := s.card.Submit(f)
	if err != nil {
		return nil, none, err
	}
	s.sendT = append(s.sendT, time.Since(sent))
	begin = time.Now()
	if err := s.chain.Attach(p, k); err != nil {
		return nil, none, err
	}
	s.surface.DamageBuffer(0, 0, int32(s.size.X), int32(s.size.Y))
	s.attachT = append(s.attachT, time.Since(begin))
	s.layouts[fmt.Sprintf("%#x, %d planes", p.Texture.Modifier, len(p.Texture.Planes))]++
	return k, sent, s.feedback(sent)
}

func (s *shower) feedback(sent time.Time) error {
	fb, err := s.timing.Feedback(s.surface)
	if err != nil {
		return err
	}
	s.second().committed++
	fb.OnDiscarded = func() {
		s.discarded++
		s.second().discarded++
	}
	fb.OnPresented = func(p wayland.Presented) {
		s.presented++
		k := s.second()
		k.presented++
		s.flags |= p.Flags
		if p.Flags&wayland.PresentedZeroCopy != 0 {
			s.zeroCopy++
		}
		if p.Refresh != 0 {
			s.refresh = p.Refresh
		}
		// KWin sends no counter of refreshes, so the time has to do.
		at := time.Duration(p.Sec*1e9 + uint64(p.Nsec))
		if gap := at - s.lastAt; s.lastAt != 0 && s.refresh != 0 {
			missed := max(0, int(math.Round(float64(gap)/float64(s.refresh)))-1)
			s.missed += missed
			k.missed += missed
			k.gap = max(k.gap, gap)
		}
		s.lastAt = at
		if s.presented > 10 { // the first ones wait for the window to open
			now := monotonic()
			s.latency = append(s.latency, at-(now-time.Since(sent)))
		}
	}
	return nil
}

// tally counts what happened in one second of the run.
type tally struct {
	committed, presented, discarded, missed, waits int
	gap                                            time.Duration
}

func (s *shower) second() *tally {
	n := int(time.Since(s.begin) / time.Second)
	for len(s.tallies) <= n {
		s.tallies = append(s.tallies, tally{})
	}
	return &s.tallies[n]
}

// paintRed paints the pictures red that the compositor is done with.
func (s *shower) paintRed() error {
	free, err := s.chain.Released()
	if err != nil || len(free) == 0 {
		return err
	}
	f, err := s.card.NewFrame()
	if err != nil {
		return err
	}
	size := free[0].Size
	if s.crimson == nil || s.crimson.Size() != size {
		if s.crimson != nil {
			s.crimson.Free()
		}
		if s.crimson, err = s.card.NewTexture(device.BGRA8, size.X, size.Y, true); err != nil {
			return err
		}
		f.Pass(s.crimson, device.Clear, [4]float32{1, 0, 0, 1})
	}
	for _, p := range free {
		if p.Size != size {
			continue // it won't be used again
		}
		f.Copy(p.Texture.Texture, image.Point{}, s.crimson, image.Rectangle{Max: size})
		s.painted++
	}
	_, err = s.card.Submit(f)
	return err
}
