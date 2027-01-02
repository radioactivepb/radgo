// Package ass draws the subtitles of ASS and SSA scripts the way their
// authors styled them: placed, turned in space, outlined, blurred, moving,
// fading, sung along, clipped, and drawn from shapes, in the fonts that the
// file brings along.
//
// Package subtitle reads the scripts and gives every cue the line it came
// from (subtitle.Cue.ASS). A Renderer turns the cues of a moment into a list
// of Layers: coverage masks with a colour each, to be painted in order over
// the video's picture with gfx.Canvas.DrawMask. Widget videoview does all
// this by itself. Use the package for pictures of your own, such as a
// thumbnail with its subtitles.
//
// It is a Go version of libass, and its pictures are checked against those
// of libass. Where VSFilter, which the format comes from, is odd, libass
// copies it, and so does this package. It leaves out what libass has for
// players with settings of their own, such as margins outside the picture,
// and doesn't correct colours by the script's "YCbCr Matrix".
//
// # Scripts from strangers
//
// A script can ask for any amount of work. The limits in Options bound the
// events, the text and the drawing of one picture. What goes past them is
// left out of that picture, and no script makes Render fail. The Layers of a
// Frame are bounded too, in number, area and memory, since they are to be
// painted in every picture.
//
// # Speed
//
// Outlines, their pictures, and the blurred pictures of whole lines are
// kept, so lines that only move, fade or change colour aren't drawn again,
// and events that don't change cost next to nothing.
//
// # Status
//
// Experimental: new in 1.5.
package ass

import (
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// Limits that a zero Options has.
const (
	DefaultMaxEvents = 4096
	DefaultMaxText   = 1 << 16
	DefaultMaxWork   = 1 << 29
	DefaultMaxCache  = 192 << 20
)

// Options changes how a Renderer works. The zero value is fine.
type Options struct {
	// Fonts come with the subtitles, such as those attached to a Matroska
	// file. They are looked through before the system's. A script's own
	// [Fonts] are used without being given here.
	Fonts []subtitle.Font

	// SystemFonts are the installed fonts to look through. nil means all of
	// them, which are searched for once in a process, when the first event
	// is drawn. An empty list means none.
	SystemFonts []sysfont.Font

	// MaxEvents is how many events one picture may show, and MaxText how
	// many bytes of each are read. 0 means DefaultMaxEvents and
	// DefaultMaxText, less than 0 no limit.
	MaxEvents, MaxText int

	// MaxWork bounds the drawing for one picture, in pixels worked on. What
	// is kept from earlier pictures costs nothing. The default, for 0, is
	// DefaultMaxWork, about a second on one core and far more than scripts
	// need in 4K. Less than 0 means no limit.
	MaxWork int

	// MaxCache is how many bytes of pictures are kept for later. 0 means
	// DefaultMaxCache. What is shown is kept besides, up to the area that a
	// Frame may have.
	MaxCache int
}

// View is the picture that subtitles are drawn for.
type View struct {
	// Width and Height are the size of the video on the screen, in pixels.
	Width, Height int

	// VideoWidth and VideoHeight are the size of the video's own pictures,
	// which the depth of turned text and the width of blurs, and in many
	// scripts of borders, are measured by. 0 means not known.
	VideoWidth, VideoHeight int

	// Scale enlarges the text of events that have no place of their own in
	// the picture. 0 means 1.
	Scale float64

	// Lift moves the lines at the bottom up by this many pixels, unless the
	// script has placed them: to make room for a player's controls, say.
	Lift float64
}

// Layer is a part of the picture in one colour.
type Layer struct {
	// Mask says how much of each pixel is covered. It is shared with later
	// pictures and must not be changed. Its X and Y are 0.
	Mask *gfx.Mask
	// X and Y are where the mask's first pixel goes, from the video's top
	// left corner.
	X, Y  int
	Color color.NRGBA
}

// Frame is what the subtitles look like at one time.
type Frame struct {
	// Layers are painted in order. They lie inside the View. There are at
	// most 8192, with an area of 32 Views together. What doesn't fit is
	// left out.
	Layers []Layer
	// Until is how long the same cues look like this: the time that was asked
	// for itself while something moves, and a very long time if nothing ever
	// changes.
	Until time.Duration
}

// Renderer draws the events of a script. It is not safe for use by several
// goroutines at once.
type Renderer struct {
	opt     Options
	fonts   fontSet
	scripts map[*subtitle.ASSScript]*script
	faces   map[faceKey]*face

	shapes   cache[shapeKey, *shapeOutline]
	bitmaps  cache[bitmapKey, *bitmap]
	pictures cache[string, *picture]

	view   View
	size   image.Point
	par    float64
	events map[*subtitle.ASSEvent]*drawn
	frame  uint64
	held   holder

	// What is left for this picture.
	work      int64
	shapeWork int
	short     bool // it wasn't enough

	// Scratch.
	lay    layout
	runes  []rune
	runs   []run
	key    []byte
	ids    uint64
	raster gfx.Rasterizer
	path   gfx.Path
	mask   *gfx.Mask
	planes [2]plane
	shown  []*drawn
}

// New returns a Renderer. opt may be nil.
func New(opt *Options) *Renderer {
	r := &Renderer{}
	if opt != nil {
		r.opt = *opt
	}
	def := func(v *int, d int) {
		if *v == 0 {
			*v = d
		} else if *v < 0 {
			*v = math.MaxInt
		}
	}
	def(&r.opt.MaxEvents, DefaultMaxEvents)
	def(&r.opt.MaxText, DefaultMaxText)
	def(&r.opt.MaxWork, DefaultMaxWork)
	def(&r.opt.MaxCache, DefaultMaxCache)
	r.shapes = newCache[shapeKey, *shapeOutline](r.opt.MaxCache / 8)
	r.bitmaps = newCache[bitmapKey, *bitmap](r.opt.MaxCache / 2)
	r.pictures = newCache[string, *picture](r.opt.MaxCache / 8 * 3)
	r.scripts = map[*subtitle.ASSScript]*script{}
	r.faces = map[faceKey]*face{}
	r.events = map[*subtitle.ASSEvent]*drawn{}
	r.fonts.open = map[sysKey]*fontFile{}
	r.fonts.add(r.opt.Fonts)
	return r
}

// maxScripts bounds the scripts whose styles are kept. A video has one for
// each of its subtitle tracks.
const maxScripts = 64

func (r *Renderer) script(s *subtitle.ASSScript) *script {
	if sc := r.scripts[s]; sc != nil {
		return sc
	}
	if len(r.scripts) >= maxScripts {
		clear(r.scripts)
		clear(r.faces)
		r.fonts.own = nil
		r.fonts.add(r.opt.Fonts)
	}
	header := ""
	if s != nil {
		header = s.Header
		if len(s.Fonts) > 0 {
			r.fonts.add(s.Fonts)
			clear(r.faces)
		}
	}
	sc := parseScript(header)
	r.scripts[s] = sc
	return sc
}

// drawn is an event's part of the picture.
type drawn struct {
	event  *subtitle.ASSEvent
	index  int // in the cues
	layers []Layer
	holds  []*bitmap // the pictures of the layers, counted in Renderer.held
	over   int       // if they were too many: what was held then

	top, left, width, height int
	fixed, up                bool

	from, until time.Duration // as long as it looks like this
	short       bool
	frame       uint64 // when it was last shown
	made        uint64 // and drawn

	// Where it went, so as not to jump when other events end.
	placed         bool
	placeX, placeY int
	placeW, placeH int
}

// Render draws the cues that are shown at t. Cues without an ASS line, and
// those of other times, are passed over. The cues' lines are kept in mind by
// their pointers, so pass the same ones every time.
func (r *Renderer) Render(v View, t time.Duration, cues []subtitle.Cue) Frame {
	const maxSize = 1 << 15
	if v.Width <= 0 || v.Height <= 0 || v.Width > maxSize || v.Height > maxSize {
		return Frame{Until: math.MaxInt64}
	}
	if v.Scale == 0 {
		v.Scale = 1
	}
	if v != r.view {
		r.view, r.size = v, image.Pt(v.Width, v.Height)
		clear(r.events)
		r.held = holder{max: maxScreens*v.Width*v.Height + 16<<20, of: map[*bitmap]int{}}
	}
	r.frame++
	r.work, r.shapeWork, r.short = int64(r.opt.MaxWork), 1<<23, false
	// Make room first.
	count := 0
	for i := range cues {
		if c := &cues[i]; c.ASS != nil && t >= c.Start && t < c.End {
			if count++; count > r.opt.MaxEvents {
				break
			}
			if d := r.events[c.ASS]; d != nil {
				d.frame = r.frame
			}
		}
	}
	for k, d := range r.events {
		if d.frame != r.frame {
			r.held.drop(d)
			delete(r.events, k)
		}
	}
	shown := r.shown[:0]
	for i := range cues {
		c := &cues[i]
		if c.ASS == nil || t < c.Start || t >= c.End {
			continue
		}
		if len(shown) >= r.opt.MaxEvents {
			break
		}
		d := r.events[c.ASS]
		if d != nil && d.made == r.frame {
			continue // given twice
		}
		if d == nil || t < d.from || t >= d.until || d.short || r.held.size < d.over {
			first := r.work == int64(r.opt.MaxWork)
			if d != nil {
				r.held.drop(d)
			}
			n := r.event(c, t)
			if first {
				// It won't get more than this in another picture.
				n.short = false
			}
			if d != nil {
				n.placed, n.placeX, n.placeY, n.placeW, n.placeH = d.placed, d.placeX, d.placeY, d.placeW, d.placeH
			}
			d = n
			r.events[c.ASS] = d
		}
		d.frame, d.made, d.index = r.frame, r.frame, i
		shown = append(shown, d)
	}
	r.shown = shown
	slices.SortStableFunc(shown, func(a, b *drawn) int {
		if a.event.Layer != b.event.Layer {
			if a.event.Layer < b.event.Layer {
				return -1
			}
			return 1
		}
		return a.event.ReadOrder - b.event.ReadOrder
	})
	f := Frame{Until: math.MaxInt64}
	for i := range cues {
		if c := &cues[i]; c.ASS != nil && c.End > c.Start {
			if c.Start > t {
				f.Until = min(f.Until, c.Start)
			} else if c.End > t {
				f.Until = min(f.Until, c.End)
			}
		}
	}
	for i := 0; i < len(shown); {
		j := i
		for j < len(shown) && shown[j].event.Layer == shown[i].event.Layer {
			j++
		}
		r.collide(shown[i:j])
		i = j
	}
	area := maxScreens * v.Width * v.Height
	for _, d := range shown {
		f.Until = min(f.Until, d.until)
		if d.short {
			f.Until = t
		}
		dy := 0
		if d.placed {
			dy = d.placeY - d.top
		}
		for _, l := range d.layers {
			if dy != 0 {
				if l = r.lower(l, dy); l.Mask == nil {
					continue
				}
			}
			// Small ones, such as what is said, may still fit after a large one.
			if n := l.Mask.W * l.Mask.H; n <= area && len(f.Layers) < maxLayers {
				area -= n
				f.Layers = append(f.Layers, l)
			}
		}
	}
	clear(shown)
	const keep = 1 << 23
	for i := range r.planes {
		if cap(r.planes[i].p) > keep {
			r.planes[i].p = nil
		}
	}
	if r.mask != nil && cap(r.mask.Pix) > keep {
		r.mask = nil
	}
	return f
}

const (
	maxLayers  = 8192 // in a Frame
	maxScreens = 32   // the area of its layers, in Views
)

// holder counts the memory of the pictures that events on the screen have.
// Caches may have dropped them long ago.
type holder struct {
	of        map[*bitmap]int // how often each is used
	size, max int
}

const layerBytes = 160 // of a Layer and its Mask

// take counts a layer of d with the picture b, if there is room.
func (h *holder) take(d *drawn, b *bitmap) bool {
	n := layerBytes
	if h.of[b] == 0 {
		n += len(b.pix)
	}
	if h.size+n > h.max {
		return false
	}
	h.size += n
	h.of[b]++
	d.holds = append(d.holds, b)
	return true
}

// drop gives back what d holds.
func (h *holder) drop(d *drawn) {
	for _, b := range d.holds {
		h.size -= layerBytes
		if h.of[b]--; h.of[b] == 0 {
			h.size -= len(b.pix)
			delete(h.of, b)
		}
	}
	d.holds, d.layers = nil, nil
}

// lower moves a layer down by dy and cuts it at the picture's edges.
func (r *Renderer) lower(l Layer, dy int) Layer {
	l.Y += dy
	m := *l.Mask
	if l.Y < 0 {
		cut := min(-l.Y, m.H)
		m.H -= cut
		m.Pix = m.Pix[min(cut*m.Stride, len(m.Pix)):]
		l.Y = 0
	}
	m.H = min(m.H, r.size.Y-l.Y)
	if m.H <= 0 {
		return Layer{}
	}
	l.Mask = &m
	return l
}

// span is a box on the screen that other events keep out of.
type span struct{ x0, y0, x1, y1 int }

// collide moves events of one layer apart.
func (r *Renderer) collide(shown []*drawn) {
	var used []span
	free := func(d *drawn) bool { return !d.fixed && d.width != 0 && d.height != 0 }
	insert := func(s span) {
		i, _ := slices.BinarySearchFunc(used, s, func(a, b span) int { return a.y0 - b.y0 })
		used = slices.Insert(used, i, s)
	}
	for _, d := range shown {
		if !free(d) {
			d.placed = false
			continue
		}
		if !d.placed {
			continue
		}
		s := span{d.placeX, d.placeY, d.placeX + d.placeW, d.placeY + d.placeH}
		if d.placeH != d.height {
			d.placed = false
		}
		for _, u := range used {
			if s.y0 < u.y1 && u.y0 < s.y1 && s.x0 < u.x1 && u.x0 < s.x1 {
				d.placed = false
				break
			}
		}
		if d.placed {
			insert(s)
		}
	}
	for _, d := range shown {
		if d.placed || !free(d) {
			continue
		}
		s := span{d.left, d.top, d.left + d.width, d.top + d.height}
		dy := 0
		try := func(u span) {
			if s.y1+dy <= u.y0 || s.y0+dy >= u.y1 || s.x1 <= u.x0 || s.x0 >= u.x1 {
				return
			}
			if d.up {
				dy = u.y0 - s.y1
			} else {
				dy = u.y1 - s.y0
			}
		}
		if d.up {
			for i := len(used) - 1; i >= 0; i-- {
				try(used[i])
			}
		} else {
			for _, u := range used {
				try(u)
			}
		}
		s.y0 += dy
		s.y1 += dy
		insert(s)
		d.placed = true
		d.placeX, d.placeY, d.placeW, d.placeH = s.x0, s.y0, d.width, d.height
	}
}

// millis is a time in an event, in milliseconds.
func millis(d time.Duration) int32 {
	return int32(min(d/time.Millisecond, math.MaxInt32))
}

// event draws one event.
func (r *Renderer) event(c *subtitle.Cue, t time.Duration) *drawn {
	e := c.ASS
	d := &drawn{event: e, fixed: true, from: t}
	text := e.Text
	if len(text) > r.opt.MaxText {
		text = text[:r.opt.MaxText]
	}
	cost := 16 * int64(len(text)+len(e.Style)+len(e.Effect))
	if r.work <= cost {
		d.short = true
		return d
	}
	r.work -= cost
	short := r.short
	r.short = false
	defer func() { r.short = r.short || short }()
	sc := r.script(e.Script)
	if r.fonts.system == nil {
		if r.opt.SystemFonts == nil {
			r.fonts.system = installedFonts()
		} else {
			r.fonts.system = newSystemFonts(r.opt.SystemFonts, func(family string) []string { return []string{family} })
		}
	}
	fw, fh := float64(r.size.X), float64(r.size.Y)
	lx, ly := sc.layoutRes(r.view)
	r.par = 1
	if sc.layoutX > 0 && sc.layoutY > 0 || r.view.VideoWidth > 0 && r.view.VideoHeight > 0 {
		r.par = fw / fh / (lx / ly)
	}

	s := state{
		r: r, sc: sc,
		now: millis(t - c.Start), length: millis(c.End - c.Start), next: math.MaxInt64,
		wrap: sc.wrap,
		clip: [4]float64{0, 0, sc.resX, sc.resY},
	}
	st := sc.style(e.Style)
	s.base = st
	s.scrolling(e.Effect, r.view)
	s.explicit = s.scroll != noScroll || placed(text)
	s.screen = dvec{fw / sc.resX, fh / sc.resY}
	s.soft = dvec{fw / lx, fh / ly}
	s.edge = s.soft
	if sc.scaledBorder {
		s.edge = s.screen
	}
	if k := r.view.Scale; !s.explicit {
		for _, v := range [...]*dvec{&s.screen, &s.soft, &s.edge} {
			*v = dvec{v.x * k, v.y * k}
		}
	}
	if r.faces[faceKey{bold: 400}] == nil {
		s.bold = 400
		s.pickFont()
		s.bold = 0
	}
	s.reset(st)
	s.align = st.align

	l := &r.lay
	*l = layout{state: &s, g: l.g[:0], lines: l.lines, levels: l.levels, order: l.order}
	l.read(text, r.opt.MaxText)
	r.work -= 1024 * int64(len(l.g))
	defer func() {
		d.until = math.MaxInt64
		if s.next <= int64(s.now) {
			d.until = t
		} else if s.next < math.MaxInt64 {
			d.until = c.Start + time.Duration(s.next)*time.Millisecond
		}
		clear(l.g)
		l.state = nil
	}()
	if len(l.g) == 0 || r.work < 0 {
		d.short = r.work < 0
		return d
	}
	l.whole = s.encoding == -1
	l.split()
	l.groups()
	l.embed()
	l.shapeText()
	l.outlines()
	l.pens()

	margin := func(own int, std int32) float64 {
		if own != 0 {
			return float64(own)
		}
		return float64(std)
	}
	left := margin(e.MarginL, s.style.marginL)
	right := margin(e.MarginR, s.style.marginR)
	vert := margin(e.MarginV, s.style.marginV)
	toX := func(x float64) float64 { return x * fw / r.par / sc.resX }
	toY := func(y float64) float64 { return y * fh / sc.resY }
	width := toX(sc.resX-right) - toX(left)
	l.wrapText(width)
	l.sing()
	l.reorder()
	l.visual()
	l.alignLines(width)
	b := l.bounds()
	l.shear()

	var x, y float64
	if s.positioned {
		bx, by := l.basePoint(b)
		x, y = toX(s.posX)-bx, toY(s.posY)-by
	}
	switch {
	case s.scroll == scrollLeft:
		x = toX(sc.resX - s.scrollShift)
	case s.scroll == scrollRight:
		x = toX(s.scrollShift) - (b.x1 - b.x0)
	case !s.positioned:
		x = toX(left)
	}
	valign := s.align & 12
	switch {
	case s.scroll == scrollDown:
		y = toY(s.scrollY0+s.scrollShift) - b.y1
	case s.scroll == scrollUp:
		y = toY(s.scrollY1-s.scrollShift) - b.y0
	case s.positioned:
	case valign == alignTop:
		y = toY(vert) + l.lines[0].asc
	case valign == alignMiddle:
		y = toY(sc.resY/2) - (b.y0+b.y1)/2
	default:
		y = toY(sc.resY-vert) - l.height + l.lines[0].asc
		if !s.explicit {
			y -= r.view.Lift
		}
	}

	// Where it may be seen.
	full := image.Rectangle{Max: r.size}
	trunc := func(v float64) int { return int(toInt(v)) }
	cx := func(v float64) float64 { return v * fw / sc.resX }
	clip := image.Rectangle{
		Min: image.Pt(trunc(max(cx(s.clip[0]), 0)), trunc(max(toY(s.clip[1]), 0))),
		Max: image.Pt(trunc(min(cx(s.clip[2]), fw)), trunc(min(toY(s.clip[3]), fh))),
	}
	if s.scroll == scrollUp || s.scroll == scrollDown {
		clip.Min.Y = max(clip.Min.Y, trunc(toY(s.scrollY0)))
		clip.Max.Y = min(clip.Max.Y, trunc(toY(s.scrollY1)))
	}
	k := clipper{r: r, d: d, rects: []image.Rectangle{clip}}
	if s.clipInverse {
		k.rects = []image.Rectangle{
			{full.Min, image.Pt(clip.Min.X, full.Max.Y)},
			{image.Pt(clip.Min.X, 0), image.Pt(clip.Max.X, clip.Min.Y)},
			{image.Pt(clip.Min.X, clip.Max.Y), image.Pt(clip.Max.X, full.Max.Y)},
			{image.Pt(clip.Max.X, 0), full.Max},
		}
		for i, r := range k.rects {
			k.rects[i] = r.Intersect(full)
		}
	} else {
		k.rects[0] = clip.Intersect(full)
	}

	// Turning is around the base point or \org.
	ox, oy := l.basePoint(b)
	ox, oy = x+ox, y+oy
	if s.hasOrigin {
		ox, oy = toX(s.orgX), toY(s.orgY)
	}
	for i := range l.g {
		for g := &l.g[i]; g != nil; g = g.next {
			g.shift = vec{
				g.pos.x + d6(x-ox+g.shadowX*s.edge.x/r.par),
				g.pos.y + d6(y-oy+g.shadowY*s.edge.y),
			}
		}
	}

	runs := l.draw(x, y)
	if s.hasClipPath {
		k.inverse = s.pathInverse
		k.path(&s, full)
	}
	for i := range runs {
		if p := runs[i].pic; p != nil && s.border != 4 {
			rn := &runs[i]
			k.put(p.shadow, rn.x, rn.y, rn.c[3], rn.c[3], 0)
		}
	}
	for i := range runs {
		if p := runs[i].pic; p != nil {
			rn := &runs[i]
			if rn.effect != karaokeEdge || rn.sweep > 0 {
				k.put(p.edge, rn.x, rn.y, rn.c[2], rn.c[2], 0)
			}
		}
	}
	for i := range runs {
		p := runs[i].pic
		if p == nil {
			continue
		}
		rn := &runs[i]
		c0, c1, split := rn.c[0], rn.c[0], 0
		switch rn.effect {
		case karaoke, karaokeEdge:
			if rn.sweep <= 0 {
				c0, c1 = rn.c[1], rn.c[1]
			}
		case karaokeFill:
			c1, split = rn.c[1], int(rn.sweep)
		}
		k.put(p.fill, rn.x, rn.y, c0, c1, split)
	}
	clear(runs)

	d.top = trunc(y - l.lines[0].asc - l.borderTop)
	d.height = trunc(l.height + l.borderBot + l.borderTop)
	d.left = trunc((x+b.x0)*r.par - l.borderW + 0.5)
	d.width = trunc((b.x1-b.x0)*r.par + 2*l.borderW + 0.5)
	const far = 1 << 24 // sums of these still fit
	for _, v := range [...]*int{&d.top, &d.height, &d.left, &d.width} {
		*v = min(max(*v, -far), far)
	}
	d.fixed, d.up = s.fixed, valign == 0
	if s.border == 4 {
		d.back(&s, full)
	}
	d.short = r.short
	if k.over {
		d.over = r.held.size
	}
	return d
}

// path draws the shape of a \clip.
func (k *clipper) path(s *state, full image.Rectangle) {
	k.mask = &bitmap{}
	o := s.r.drawing(s.clipPath)
	if o == nil {
		k.mask = nil
		return
	}
	w := 0.0
	if n := (s.clipScale - 1) & 31; n < 31 {
		w = 1 / float64(int32(1)<<n)
	}
	m := mat3{{s.screen.x * w}, {0, s.screen.y * w}, {0, 0, 1}}
	key := bitmapKey{of: o}
	pos, ok := key.quantize(&m, &sharedOffset{})
	if !ok {
		k.mask = nil
		return
	}
	if b := s.r.bitmap(key, pos, full); b != nil {
		k.mask, k.at = b, pos
	}
}

// back puts one box behind the whole event.
func (d *drawn) back(s *state, full image.Rectangle) {
	sx := trunc0(math.Round(max(s.shadowX, 0) * s.edge.x))
	sy := trunc0(math.Round(max(s.shadowY, 0) * s.edge.y))
	// Not image.Rect, which would turn around what has less than no width.
	r := image.Rectangle{
		Min: image.Pt(d.left-sx, d.top-sy),
		Max: image.Pt(d.left+d.width+sx, d.top+d.height+sy),
	}.Intersect(full)
	if r.Empty() || s.c[3]&0xff == 0xff || !s.r.spend(r.Dx(), r.Dy(), 1) {
		return
	}
	b := newBitmap(r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	if !s.r.held.take(d, b) {
		return
	}
	for i := range b.pix {
		b.pix[i] = 255
	}
	m := &gfx.Mask{Pix: b.pix, Stride: b.w, W: b.w, H: b.h}
	d.layers = slices.Insert(d.layers, 0, Layer{Mask: m, X: r.Min.X, Y: r.Min.Y, Color: colour(s.c[3])})
}

func trunc0(v float64) int { return int(toInt(min(v, 1<<24))) }
