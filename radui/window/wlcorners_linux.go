package window

import (
	"bufio"
	"bytes"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Round corners on Wayland (#701).
//
// The compositor rounds only the windows it draws the frame of, so the
// corners of all others are cut out of what is shown: the pixels outside of
// the curve go, and the window's shadow, if it has one, takes their place.
// The app must not see that, since it draws only what has changed and
// continues with the pixels of earlier frames. So with the CPU renderer it
// draws on a surface of its own (wlBack), from which each frame's changes are
// copied to the buffer that is shown. A Renderer keeps the app's pixels apart
// from the shown ones anyway (render.CornerWindow).

// wlRadii are the radii of a window's upper and lower corners, in logical
// units.
type wlRadii struct{ top, bottom float64 }

// defaultCorner is the radius for CornersRound where the desktop has none.
const defaultCorner = 10

// cornerStyle returns the window's corners for when it floats.
func (ww *wlWindow) cornerStyle() wlRadii {
	w := ww.w
	if !ww.csd || ww.popup != nil || w.parent != nil || w.layer != nil || w.corners == CornersSquare {
		return wlRadii{}
	}
	r := ww.b.desktopCorners()
	if w.corners == CornersAuto {
		if ww.frame.bare && w.translucent {
			return wlRadii{} // the app draws its shape
		}
		return r
	}
	most := max(r.top, r.bottom)
	if most == 0 {
		most = defaultCorner
	}
	return wlRadii{most, most}
}

// corners returns the window's corners as it is now.
func (ww *wlWindow) corners() wlRadii {
	if ww.maximized || ww.fullscreen || ww.tiled {
		return wlRadii{}
	}
	r := ww.cornerStyle()
	most := float64(min(ww.w.width, ww.w.height)) / 2
	return wlRadii{min(r.top, most), min(r.bottom, most)}
}

func (ww *wlWindow) cornersChanged() bool {
	ww.w.wantFrame()
	return true
}

var _ cornersBackend = (*wlWindow)(nil)

// cutOff returns the edges to resize by at a place in the window, title bar
// included, of gw by gh that a round corner leaves out, or 0.
func (r wlRadii) cutOff(x, y, gw, gh float64) uint32 {
	var e uint32
	rad := r.top
	dy := rad - y
	if e = wayland.EdgeTop; y > gh/2 {
		rad, e = r.bottom, wayland.EdgeBottom
		dy = rad - (gh - y)
	}
	dx := rad - x
	if x > gw/2 {
		dx = rad - (gw - x)
		e |= wayland.EdgeRight
	} else {
		e |= wayland.EdgeLeft
	}
	if dx <= 0 || dy <= 0 || dx*dx+dy*dy <= rad*rad {
		return 0
	}
	return e
}

// wlCornerKey is what the pixels of the corners depend on: the buffer's
// layout, and the radii.
type wlCornerKey struct {
	fw, fh, m, t int
	scale        float64
	r            wlRadii
}

// wlCorner is a corner of a buffer.
type wlCorner struct {
	at    image.Rectangle // in the buffer
	cut   *gfx.Mask       // how much of each pixel goes
	under *gfx.Surface    // what comes in its place, already times cut
}

// wlCorners are the corners made last. A new layout makes new ones: a
// Renderer keeps copies of the pictures it is given.
type wlCorners struct {
	key  wlCornerKey
	list []wlCorner
}

// cornersFor returns the round corners of a buffer with the layout.
func (ww *wlWindow) cornersFor(fw, fh, m, t int) (wlCornerKey, []wlCorner) {
	k := wlCornerKey{fw, fh, m, t, ww.w.scale, ww.corners()}
	c := &ww.round
	if c.key == k {
		return k, c.list
	}
	c.key, c.list = k, nil
	win := image.Rect(m, m, m+fw, m+t+fh)
	add := func(r float64, right, bottom bool) {
		n := int(math.Ceil(r*k.scale - 1e-6))
		if n <= 0 {
			return
		}
		at := image.Rectangle{Min: win.Min, Max: win.Min.Add(image.Pt(n, n))}
		if right {
			at = at.Add(image.Pt(win.Dx()-n, 0))
		}
		if bottom {
			at = at.Add(image.Pt(0, win.Dy()-n))
		}
		c.list = append(c.list, ww.makeCorner(at, win, r))
	}
	add(k.r.top, false, false)
	add(k.r.top, true, false)
	add(k.r.bottom, false, true)
	add(k.r.bottom, true, true)
	return k, c.list
}

func (ww *wlWindow) makeCorner(at, win image.Rectangle, r float64) wlCorner {
	n := at.Dx()
	shape := gfx.NewSurface(n, n)
	var p gfx.Path
	p.RoundRect(gfx.Rect{X: float64(win.Min.X - at.Min.X), Y: float64(win.Min.Y - at.Min.Y),
		W: float64(win.Dx()), H: float64(win.Dy())}, r*ww.w.scale)
	shape.Fill(&p, gfx.RGB(255, 255, 255))
	c := wlCorner{at: at, cut: &gfx.Mask{Pix: make([]uint8, n*n), Stride: n, W: n, H: n}, under: gfx.NewSurface(n, n)}
	if ww.marginW() > 0 {
		c.under.Translate(float64(-at.Min.X), float64(-at.Min.Y))
		ww.drawShadow(c.under)
		c.under.ResetState()
	}
	for y := range n {
		in, out := shape.Pix[y*shape.Stride:], c.under.Pix[y*c.under.Stride:]
		for x := range n {
			cut := 255 - in[x*4+3]
			c.cut.Pix[y*n+x] = cut
			for i := x * 4; i < x*4+4; i++ {
				out[i] = times(out[i], cut)
			}
		}
	}
	return c
}

// times returns a*b/255, rounded.
func times(a, b uint8) uint8 {
	v := uint32(a)*uint32(b) + 128
	return uint8((v + v>>8) >> 8)
}

// apply cuts the corner out of the buffer s, which has the app's pixels or
// the title bar's there.
func (c *wlCorner) apply(s *gfx.Surface) {
	n := c.at.Dx()
	for y := range n {
		row := s.Pix[(c.at.Min.Y+y)*s.Stride+c.at.Min.X*4:][:n*4]
		under := c.under.Pix[y*c.under.Stride:][:n*4]
		for x, cut := range c.cut.Pix[y*n:][:n] {
			if cut == 0 {
				continue
			}
			for i := x * 4; i < x*4+4; i++ {
				row[i] = uint8(min(uint32(times(row[i], 255-cut))+uint32(under[i]), 255))
			}
		}
	}
}

// drawShadow draws the window's shadow on a surface whose origin is the
// buffer's. It leaves the window itself out only roughly.
func (ww *wlWindow) drawShadow(s *gfx.Surface) {
	m, t := float64(ww.marginW()), float64(ww.titleH())
	gw, gh := float64(ww.w.width), float64(ww.w.height)+t
	r := ww.corners()
	s.Scale(ww.w.scale, ww.w.scale)
	// Soft shadow: concentric outlines fading outwards.
	draw := func(r float64) {
		first := 1.0
		if r == 0 {
			r = 2 // its corners are round all the same
		} else {
			first = 0 // no gap at the curve
		}
		for i := first; i <= m; i++ {
			a := uint8(60 * (1 - i/m) * (1 - i/m))
			var p gfx.Path
			p.RoundRect(gfx.Rect{X: m - i + 0.5, Y: m - i + 1.5, W: gw + 2*i - 1, H: gh + 2*i - 1}, i+r)
			s.Stroke(&p, gfx.StrokeStyle{Width: 1}, gfx.RGBA(0, 0, 0, a))
		}
	}
	if r.top == r.bottom {
		draw(r.top)
		return
	}
	half := math.Round(m+gh/2) + m
	s.Save()
	s.ClipRect(gfx.Rect{W: gw + 2*m, H: half})
	draw(r.top)
	s.Restore()
	s.Save()
	s.ClipRect(gfx.Rect{Y: half, W: gw + 2*m, H: gh + 2*m - half})
	draw(r.bottom)
	s.Restore()
}

// --- the CPU renderer ---

// wlBack is what the app draws on while its window has round corners.
type wlBack struct {
	s     *gfx.Surface // nil while it draws on the buffers themselves
	shown bool         // s has the frame presented last
	// hist has what changed in the last frames, the newest first, in pixels
	// of the content; nil means everything.
	hist [3][]image.Rectangle
	n    int         // how many of hist there are
	key  wlCornerKey // of the last frame
}

// drawOn returns the surface that the app draws the frame for sb on, and
// that frame's age.
func (ww *wlWindow) drawOn(sb *shmBuffer) (*gfx.Surface, int) {
	b := &ww.back
	if ww.corners() == (wlRadii{}) {
		if b.s != nil {
			// The buffers have cut corners.
			ww.dropBack()
			for _, x := range ww.buffers {
				x.frame = 0
			}
		}
		if sb.frame == 0 {
			return sb.view, 0
		}
		return sb.view, int(ww.presents + 1 - sb.frame)
	}
	if b.s == nil || b.s.W != sb.view.W || b.s.H != sb.view.H {
		ww.dropBack()
		b.s = gfx.NewSurface(sb.view.W, sb.view.H)
	}
	b.s.ResetState()
	if !b.shown {
		return b.s, 0
	}
	return b.s, 1
}

// dropBack frees the surface. The app may still hold it.
func (ww *wlWindow) dropBack() {
	emptySurface(ww.back.s)
	ww.back = wlBack{}
}

// takeFrame copies the app's frame to sb, and cuts the corners. sb has its
// new title bar already. It reports whether more than damage
// differs from the frame shown last.
func (ww *wlWindow) takeFrame(sb *shmBuffer, damage []gfx.Rect) (more bool) {
	b := &ww.back
	at := image.Pt(sb.viewAt[0], sb.viewAt[1])
	all := image.Rect(0, 0, b.s.W, b.s.H)
	k, list := ww.cornersFor(b.s.W, b.s.H, at.X, at.Y-at.X)
	if !b.shown {
		b.n = 0
		damage, more = nil, true // it may have frames that were never shown
	}
	copy(b.hist[1:], b.hist[:])
	b.hist[0] = nil
	if damage != nil {
		b.hist[0] = deviceRects(damage, ww.w.scale, all)
	}
	b.n = min(b.n+1, len(b.hist))

	// What sb lacks: all that changed since it was shown.
	parts := []image.Rectangle{all}
	if n := ww.presents + 1 - sb.frame; sb.frame != 0 && n <= uint64(b.n) && sb.corners == k {
		parts = nil
		for _, h := range b.hist[:n] {
			if h == nil {
				parts = []image.Rectangle{all}
				break
			}
			parts = append(parts, h...)
		}
	}
	for _, r := range parts {
		sb.view.CopyFrom(b.s, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), r.Min.X, r.Min.Y)
	}
	for i := range list {
		c := &list[i]
		if c.at.Min.Y < at.Y {
			continue // the title bar's
		}
		r := c.at.Sub(at)
		sb.view.CopyFrom(b.s, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), r.Min.X, r.Min.Y)
		c.apply(sb.surf)
	}
	more = more || b.key != k
	sb.corners, b.key, b.shown = k, k, true
	return more
}

// --- a Renderer ---

// giveCorners tells the window's Renderer of its corners, and reports
// whether they have changed.
func (ww *wlWindow) giveCorners() bool {
	g := &ww.gpu
	r, ok := g.r.(render.CornerWindow)
	if !ok {
		return false
	}
	k, list := ww.cornersFor(g.content.Dx(), g.content.Dy(), g.content.Min.X, g.content.Min.Y-g.content.Min.X)
	var out []render.Corner
	for _, c := range list {
		if c.at.Min.Y >= g.content.Min.Y {
			out = append(out, render.Corner{At: c.at.Min.Sub(g.content.Min), Cut: c.cut, Under: c.under})
		}
	}
	r.SetCorners(out)
	changed := g.corners != k
	g.corners = k
	return changed
}

// seeThrough reports whether the window's buffers have parts that can be
// seen through apart from its content.
func (ww *wlWindow) seeThrough() bool {
	return ww.popup == nil && (ww.ownFrame() || ww.cornerStyle() != wlRadii{})
}

// --- regions ---

// opaqueParts returns rectangles inside of r, a window's content or its
// title bar, that leave out round corners of the radii.
func opaqueParts(r image.Rectangle, c wlRadii) [3]image.Rectangle {
	t, b := int(math.Ceil(c.top)), int(math.Ceil(c.bottom))
	return [3]image.Rectangle{
		image.Rect(r.Min.X+t, r.Min.Y, r.Max.X-t, r.Min.Y+t),
		image.Rect(r.Min.X, r.Min.Y+t, r.Max.X, r.Max.Y-b),
		image.Rect(r.Min.X+b, r.Max.Y-b, r.Max.X-b, r.Max.Y),
	}
}

// roundedRows returns r without its round corners, row by row there.
func roundedRows(r image.Rectangle, c wlRadii) []image.Rectangle {
	t, b := int(math.Ceil(c.top)), int(math.Ceil(c.bottom))
	out := []image.Rectangle{image.Rect(r.Min.X, r.Min.Y+t, r.Max.X, r.Max.Y-b)}
	in := func(rad float64, i int) int { // at the middle of row i
		d := rad - float64(i) - 0.5
		return int(math.Round(rad - math.Sqrt(max(0, rad*rad-d*d))))
	}
	for i := range t {
		x := in(c.top, i)
		out = append(out, image.Rect(r.Min.X+x, r.Min.Y+i, r.Max.X-x, r.Min.Y+i+1))
	}
	for i := range b {
		x := in(c.bottom, i)
		out = append(out, image.Rect(r.Min.X+x, r.Max.Y-i-1, r.Max.X-x, r.Max.Y-i))
	}
	return out
}

// --- the desktop's own corners ---

// desktopCorners returns the corners of the desktop's own windows. They are
// looked up once.
func (b *wlBackend) desktopCorners() wlRadii {
	if b.deskCorners == nil {
		r := readDesktopCorners(os.Getenv, readSmall)
		b.deskCorners = &r
	}
	return *b.deskCorners
}

// readSmall reads a settings file.
func readSmall(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// readDesktopCorners finds out what corners the desktop gives its windows.
// No protocol says so.
func readDesktopCorners(getenv func(string) string, read func(string) ([]byte, error)) wlRadii {
	for _, d := range strings.Split(getenv("XDG_CURRENT_DESKTOP"), ":") {
		switch strings.ToUpper(strings.TrimSpace(d)) {
		case "KDE":
			return kdeCorners(getenv, read)
		case "GNOME":
			return wlRadii{15, 15} // libadwaita's --window-radius
		}
	}
	return wlRadii{}
}

// kdeCorners returns the corners of KWin's Breeze decoration. Those of others
// aren't known.
//
// Their radius is 2.5 times kdecoration's smallSpacing (twice before Plasma
// 6.3), a quarter of the title font's M in whole units: 2 for the default font
// and all others below about 12 points, which this takes it to be. The lower
// ones are round from Plasma 6.5 on,
// where the user can turn them off.
func kdeCorners(getenv func(string) string, read func(string) ([]byte, error)) wlRadii {
	value := kdeSettings(getenv, read)
	if value("kwinrc", kdeDecoration, "library", "org.kde.breeze") != "org.kde.breeze" ||
		value("kwinrc", kdeDecoration, "NoPlugin", "false") == "true" {
		return wlRadii{}
	}
	switch major, minor := plasmaVersion(getenv, read); {
	case major < 6 || minor < 3 && major == 6:
		return wlRadii{top: 4}
	case minor < 5 && major == 6:
		return wlRadii{top: 5}
	}
	if value("breezerc", "Common", "RoundedCorners", "true") == "false" {
		return wlRadii{top: 5}
	}
	return wlRadii{5, 5}
}

// kdeDecoration is the group of KWin's settings for title bars, also in
// Plasma 6.
const kdeDecoration = "org.kde.kdecoration2"

// kdeSettings returns a function that looks a setting of KDE's up, in the
// user's file first.
func kdeSettings(getenv func(string) string, read func(string) ([]byte, error)) func(file, group, key, unset string) string {
	config := append([]string{orElse(getenv("XDG_CONFIG_HOME"), filepath.Join(getenv("HOME"), ".config"))},
		strings.Split(orElse(getenv("XDG_CONFIG_DIRS"), "/etc/xdg"), ":")...)
	return func(file, group, key, unset string) string {
		for _, dir := range config {
			if !filepath.IsAbs(dir) {
				continue
			}
			if data, err := read(filepath.Join(dir, file)); err == nil {
				if v, ok := kconfigValue(data, group, key); ok {
					return v
				}
			}
		}
		return unset
	}
}

// plasmaVersion returns the version in the file that starts the session. In a
// sandbox that file is out of reach: then it is taken for a current one.
func plasmaVersion(getenv func(string) string, read func(string) ([]byte, error)) (major, minor int) {
	for _, dir := range strings.Split(orElse(getenv("XDG_DATA_DIRS"), "/usr/local/share:/usr/share"), ":") {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range []string{"plasma.desktop", "plasmawayland.desktop"} {
			data, err := read(filepath.Join(dir, "wayland-sessions", name))
			if err != nil {
				continue
			}
			v, _ := kconfigValue(data, "Desktop Entry", "X-KDE-PluginInfo-Version")
			p := strings.Split(v, ".")
			if len(p) < 2 {
				continue
			}
			major, err1 := strconv.Atoi(p[0])
			minor, err2 := strconv.Atoi(p[1])
			if err1 == nil && err2 == nil {
				return major, minor
			}
		}
	}
	if v := getenv("KDE_SESSION_VERSION"); v == "5" {
		return 5, 27
	}
	return 6, math.MaxInt32
}

func orElse(s, unset string) string {
	if s == "" {
		return unset
	}
	return s
}

// kconfigValue returns the value of a key in a file of KDE's, whose groups
// and keys can have flags such as [$i] after them.
func kconfigValue(data []byte, group, key string) (value string, ok bool) {
	in := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			in = line == "["+group+"]" || strings.HasPrefix(line, "["+group+"][$")
			continue
		}
		k, v, found := strings.Cut(line, "=")
		if !in || !found {
			continue
		}
		k, _, _ = strings.Cut(k, "[$")
		if strings.TrimSpace(k) == key {
			value, ok = strings.TrimSpace(v), true // the last one counts
		}
	}
	return value, ok
}
