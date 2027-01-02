package video

import (
	"image"
	"math"
	"math/bits"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/internal/stored"
	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// Canvas is a gfx.Canvas that draws frames itself, as those of the graphics
// card do.
type Canvas interface {
	gfx.Canvas
	// DrawVideo draws f scaled into dst, as Frame.Draw says. f has been
	// checked, except for the planes of one whose samples are elsewhere: see
	// Frame.Load. The canvas has what it needs of f when the call returns.
	DrawVideo(f *Frame, dst gfx.Rect)
}

// Draw draws the picture scaled into dst, under the canvas's transform, clip,
// opacity and blend mode. Turn the canvas for a video that was filmed upright
// (media.Track.Rotation). Of an interlaced frame it draws one of its two
// pictures, see Frame.Split. A frame that Check has an error for isn't drawn.
func (f *Frame) Draw(c gfx.Canvas, dst gfx.Rect) {
	if dst.Empty() || f.check(f.there()) != nil {
		return
	}
	if v, ok := c.(Canvas); ok {
		v.DrawVideo(f, dst)
		return
	}
	// Scaled here to the pixels it will have, so that nothing scales it
	// twice. A picture that is turned is scaled along its own axes.
	m := c.Transform()
	w := int(math.Round(math.Min(math.Hypot(m.A, m.B)*dst.W, 1<<14)))
	h := int(math.Round(math.Min(math.Hypot(m.C, m.D)*dst.H, 1<<14)))
	if w <= 0 || h <= 0 {
		return
	}
	to, plain := c.(*gfx.Surface)
	if plain && m.A*dst.W < 1<<14 && m.D*dst.H < 1<<14 {
		// Most often the pixels can go where they are shown at once.
		if at, ok := stored.Opaque(to, dst.X, dst.Y, dst.W, dst.H); ok {
			f.drawPixels(at)
			return
		}
	}
	if gw, gh := c.Size(); w > 4*max(gw, gh) || h > 4*max(gw, gh) {
		w, h = min(w, f.Width), min(h, f.Height) // most of it is outside
	}
	s := surfaces.Get().(*gfx.Surface)
	if n := w * h * 4; cap(s.Pix) < n {
		s = gfx.NewSurface(w, h)
	} else {
		s = gfx.NewSurfaceFrom(s.Pix[:n], w, h, 4*w)
	}
	if f.drawTo(s) {
		c.DrawImage(s, dst)
	}
	if plain { // others may keep it for later
		surfaces.Put(s)
	}
}

var surfaces = sync.Pool{New: func() any { return new(gfx.Surface) }}

// DrawTo fills s with the picture, scaled to its size, as Draw would. A large
// one is drawn on several CPU cores at once. A frame that Check has an error for
// isn't drawn.
func (f *Frame) DrawTo(s *gfx.Surface) {
	f.drawTo(s)
}

// drawTo reports whether s was filled. A reused surface can still
// contain the previous picture if the frame could not be loaded.
func (f *Frame) drawTo(s *gfx.Surface) bool {
	all := image.Rect(0, 0, s.W, s.H)
	return f.drawPixels(stored.Pixels{At: all, Visible: all, Pix: s.Pix, Stride: s.Stride})
}

// drawPixels draws the visible part of the picture and reports whether it did.
func (f *Frame) drawPixels(to stored.Pixels) bool {
	if to.At.Empty() || to.Visible.Empty() || f.Load() != nil || f.Check() != nil {
		return false
	}
	w, h := to.At.Dx(), to.At.Dy()
	m := gfx.Scale(float64(f.Width)/float64(w), float64(f.Height)/float64(h))
	p, ok := yuv.NewPlace(m, f.chroma(), image.Rect(0, 0, w, h))
	if !ok {
		return false
	}
	d := drawings.Get().(*drawing)
	d.f, d.to, d.p = f, to, p
	d.vis = to.Visible.Sub(to.At.Min)
	d.prepare()
	const band = 32 // rows
	rows := d.vis.Dy()
	bands := (rows + band - 1) / band
	var next atomic.Int64
	work := func() {
		w := d.worker()
		for {
			i := int(next.Add(1)) - 1
			if i >= bands {
				break
			}
			for y := i * band; y < min((i+1)*band, rows); y++ {
				w.row(y)
			}
		}
		w.d = nil
		workers.Put(w)
	}
	var wg sync.WaitGroup
	for range min(d.cores(), runtime.GOMAXPROCS(0), bands) - 1 {
		wg.Add(1)
		go func() { defer wg.Done(); work() }()
	}
	work()
	wg.Wait()
	d.f, d.to, d.planes = nil, stored.Pixels{}, [3]plane{}
	drawings.Put(d)
	return true
}

// cores returns how many cores to draw on. Waking one for each frame of a video
// costs more than a small part of the picture, and so does looking for work
// that isn't there. A processor that has more to do for a short while also runs
// faster than several that nap, or has fast cores besides slow ones: on an M5,
// HDR video took 116 % of a core on all ten and 69 % on three. So each gets
// about 6 ms of work, which still leaves time in the 16 of a frame.
func (d *drawing) cores() int {
	n := int64(d.vis.Dx()) * int64(d.vis.Dy())
	taps := int64(d.p.Taps)
	switch {
	case d.conv.Tables != nil && !d.vector:
		n *= 24 + taps*taps
	case d.conv.Tables != nil:
		n *= 7 + taps*taps
	case !d.vector:
		n *= 7 + taps*taps
	default:
		n *= taps * taps
	}
	const share = 3 << 21
	return int((n + share - 1) / share)
}

var (
	drawings = sync.Pool{New: func() any { return new(drawing) }}
	workers  = sync.Pool{New: func() any { return new(worker) }}
)

// vectors says whether to use vector code. Tests turn it off.
var vectors = codec.HaveDraw

// drawing is what the goroutines that draw one frame share.
type drawing struct {
	f            *Frame
	to           stored.Pixels
	vis          image.Rectangle // of the picture
	p            yuv.Place
	planes       [3]plane
	luma, chroma across
	conv         yuv.Conversion
	k            [3][4]int64 // conv.M for sums, see show
	colours      codec.Colours
	m            [3][4]float32 // conv.M for sums, where there are tables
	tones        codec.Tones
	vector       bool // the vector code of package codec can be used
	quick        bool // that for colours too
	shown        int  // Frame.rows
}

// across says how the rows of a plane are scaled across.
type across struct {
	cols  []codec.Column // for each of Taps points in a pixel
	plain bool           // each pixel has a sample of its own, from cols[0].A on
	picks [2]codec.Picks // cols for samples of 8 and of 16 bits
	quick [2]bool        // whether those can be used
}

// plane is a plane of samples, of which each step-th one counts.
type plane struct {
	pix    []byte
	stride int
	w, h   int
	step   int
	wide   bool // 16 bits
}

func (d *drawing) prepare() {
	f := d.f
	size := f.Format.SampleBytes()
	for i := range 3 {
		k := min(i, f.Format.Planes()-1)
		row, rows := f.Format.PlaneSize(k, f.Width, f.Height)
		q := plane{pix: f.Planes[k], stride: f.Stride[k], w: row / size, h: rows, step: 1, wide: size == 2}
		if f.Format.Planes() == 2 && i > 0 {
			q.w, q.step = q.w/2, 2
			if i == 2 {
				q.pix = q.pix[size:]
			}
		}
		d.planes[i] = q
	}
	d.shown = f.rows()
	d.vector = vectors
	made := f.Format.SampleBytes() == 2 || d.shown != 0 // rows with 16 bits
	d.columns(&d.luma, d.p.X, &d.planes[0], made)
	d.columns(&d.chroma, d.p.CX, &d.planes[1], made)
	d.conv = f.conversion()
	for i, r := range d.conv.M {
		// Sums have 16 bits after the point.
		for j := range 3 {
			d.k[i][j] = int64(math.Round(r[j] * (1 << 24)))
		}
		d.k[i][3] = int64(math.Round((r[3] + 0.5) * (1 << 40)))
	}
	if t := d.conv.Tables; t != nil {
		for i, r := range d.conv.M {
			for j, v := range r {
				d.m[i][j] = float32(v)
				if j < 3 {
					d.m[i][j] /= 1 << 16
				}
			}
		}
		if d.vector {
			d.tones.Set(&d.m, &t.Gamut, (*codec.Steps)(&t.LightSteps), (*codec.Steps)(&t.GainSteps), (*codec.Steps)(&t.ShownSteps))
		}
	}
	d.quick = d.vector && d.conv.Tables == nil && d.colours.Set(&d.k)
}

func (d *drawing) columns(a *across, l yuv.Line, q *plane, words bool) {
	taps := d.p.Taps
	n := d.vis.Dx() * taps
	if cap(a.cols) < n {
		a.cols = make([]codec.Column, n)
	}
	a.cols = a.cols[:n]
	a.plain = taps == 1
	from := d.vis.Min.X * taps
	for x := range a.cols {
		i, w := yuv.Split(l.At(from+x, 0))
		if w == 256 {
			i, w = i+1, 0
		}
		c := codec.Column{A: int32(min(max(i, 0), q.w-1)), B: int32(min(max(i+1, 0), q.w-1)), W: w}
		a.cols[x] = c
		a.plain = a.plain && w == 0 && int(c.A) == int(a.cols[0].A)+x
	}
	a.quick = [2]bool{}
	if !d.vector || a.plain && q.step == 1 {
		return
	}
	if !q.wide {
		a.quick[0] = a.picks[0].Set(a.cols, q.samples(), q.step, false)
	}
	if words {
		a.quick[1] = a.picks[1].Set(a.cols, q.samples(), q.step, true)
	}
}

// samples returns how many there are in a row from the first to the last one
// that counts.
func (q *plane) samples() int { return (q.w-1)*q.step + 1 }

// worker is one goroutine's memory.
type worker struct {
	d     *drawing
	mem   []uint32
	rows  [3][2]mixed
	sum   [3][]uint32 // of the row, 16 bits after the point
	total []uint64    // for the mean of several rows
	taps  []uint32    // a row with all points of the pixels
	made  []uint16    // a row that an interlaced frame doesn't have
}

// mixed is a row of a plane, scaled across: 8 bits after the point.
type mixed struct {
	y int
	v []uint32
}

// grown returns s with n elements, which can hold anything.
func grown[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func (d *drawing) worker() *worker {
	w := workers.Get().(*worker)
	w.d = d
	n := (d.vis.Dx() + 7) &^ 7 // whole blocks of vector code
	mem := grown(w.mem, 9*n)
	w.mem = mem
	for i := range 3 {
		for j := range 2 {
			w.rows[i][j] = mixed{y: -1, v: mem[:n:n]}
			mem = mem[n:]
		}
		w.sum[i], mem = mem[:n:n], mem[n:]
		if i >= d.f.Format.Planes() && d.f.Format.Planes() != 2 {
			clear(w.sum[i])
		}
	}
	return w
}

// row draws row y of the visible part.
func (w *worker) row(y int) {
	d := w.d
	dst := d.to.Pix[y*d.to.Stride:][:4*d.vis.Dx()]
	y += d.vis.Min.Y
	w.mix(0, d.p.Y, y)
	if d.f.Format.Planes() > 1 {
		w.mix(1, d.p.CY, y)
		w.mix(2, d.p.CY, y)
	}
	if d.conv.Tables != nil {
		w.showTables(dst)
	} else {
		w.show(dst)
	}
}

// mix fills sum[i] for the row y of pixels.
func (w *worker) mix(i int, l yuv.Line, y int) {
	d := w.d
	q := &d.planes[i]
	sum := w.sum[i]
	if d.p.Taps == 1 {
		k, v := yuv.Split(l.At(0, y))
		if v == 256 {
			k, v = k+1, 0
		}
		k0, k1 := min(max(k, 0), q.h-1), min(max(k+1, 0), q.h-1)
		if v == 0 || k0 == k1 {
			if w.straight(i, k0) {
				return
			}
			a := w.across(i, k0)
			w.blend(sum, a, a, 0, false)
			return
		}
		a := w.across(i, k0)
		w.blend(sum, a, w.across(i, k1), v, false)
		return
	}
	// The sums of 8 rows have room in 32 bits if the samples have 8.
	n := uint32(d.p.Taps)
	short := !q.wide
	if short {
		clear(sum)
	} else {
		w.total = grown(w.total, len(sum))
		clear(w.total)
	}
	for t := range d.p.Taps {
		k, v := yuv.Split(l.At(0, d.p.Taps*y+t))
		a, b := w.across(i, min(max(k, 0), q.h-1)), w.across(i, min(max(k+1, 0), q.h-1))
		if short {
			w.blend(sum, a, b, v, true)
			continue
		}
		for x := range w.total {
			w.total[x] += uint64(a[x])*uint64(256-v) + uint64(b[x])*uint64(v)
		}
	}
	if short {
		mean(sum, sum, int(n), 1)
		return
	}
	for x, t := range w.total {
		sum[x] = uint32((t + uint64(n/2)) / uint64(n))
	}
}

// mean sets dst to the rounded means of each n elements that follow one another
// in rows of src, or with each 1 to src/n. The sums are below 1<<31, and n is
// from 2 to 8.
func mean(dst, src []uint32, n, each int) {
	if n == 2 { // what most pictures need that are more than twice too large
		if each == 2 {
			for x := range dst {
				p := src[2*x:][:2]
				dst[x] = (p[0] + p[1] + 1) >> 1
			}
			return
		}
		for x, v := range src[:len(dst)] {
			dst[x] = (v + 1) >> 1
		}
		return
	}
	// t*mul>>shift is t/n for all t below 1<<31: what is added to 1/n by
	// rounding up counts for less than 1/n.
	shift := 31 + bits.Len(uint(n-1))
	mul := (uint64(1)<<shift + uint64(n) - 1) / uint64(n)
	for x := range dst {
		t := uint64(n / 2)
		for _, v := range src[x*each:][:each] {
			t += uint64(v)
		}
		dst[x] = uint32(t * mul >> shift)
	}
}

// straight fills sum[i] with row y of plane i if that needs no scaling, and
// reports whether it did.
func (w *worker) straight(i, y int) bool {
	d := w.d
	q, a := &d.planes[i], d.along(i)
	if !a.plain || q.step != 1 || d.shown != 0 {
		return false
	}
	w.widen(w.sum[i][:len(a.cols)], q.row(y), int(a.cols[0].A), 16)
	return true
}

func (d *drawing) along(i int) *across {
	if i == 0 {
		return &d.luma
	}
	return &d.chroma
}

// samples is a row of a plane, from the first to the last one that counts: b,
// or w if the samples have 16 bits.
type samples struct {
	b []byte
	w []uint16
}

// row returns the samples of row y.
func (q *plane) row(y int) samples {
	if q.wide {
		return samples{w: wide(q.pix[y*q.stride:], q.samples())}
	}
	return samples{b: q.pix[y*q.stride:][:q.samples()]}
}

// widen sets dst to the samples of src beginning with one, shifted left.
func (w *worker) widen(dst []uint32, src samples, from int, shift uint) {
	n := 0
	if src.w != nil {
		s := src.w[from:][:len(dst)]
		if w.d.vector {
			n = codec.WidenWords(dst, s, shift)
		}
		for x, v := range s[n:] {
			dst[n+x] = uint32(v) << shift
		}
		return
	}
	s := src.b[from:][:len(dst)]
	if w.d.vector {
		n = codec.WidenBytes(dst, s, shift)
	}
	for x, v := range s[n:] {
		dst[n+x] = uint32(v) << shift
	}
}

// blend sets sum to a*(256-v) + b*v, or adds that to it.
func (w *worker) blend(sum, a, b []uint32, v uint32, add bool) {
	a, b = a[:len(sum)], b[:len(sum)]
	u := 256 - v
	switch {
	case w.d.vector:
		codec.MixRow(sum, a, b, v, add)
	case add:
		for x := range sum {
			sum[x] += a[x]*u + b[x]*v
		}
	case v == 0:
		for x := range sum {
			sum[x] = a[x] << 8
		}
	default:
		for x := range sum {
			sum[x] = a[x]*u + b[x]*v
		}
	}
}

// across returns row y of plane i, scaled across. The last two are kept.
func (w *worker) across(i, y int) []uint32 {
	rows := &w.rows[i]
	if rows[1].y == y {
		return rows[1].v
	}
	rows[0], rows[1] = rows[1], rows[0]
	r := &rows[1]
	if r.y == y {
		return r.v
	}
	r.y = y
	d := w.d
	q := &d.planes[i]
	if d.shown == 0 || y&1 == d.shown-1 {
		w.scale(r.v, q.row(y), i, 0)
		return r.v
	}
	w.made = grown(w.made, q.samples())
	bits := madeUp(d.f.Format)
	q.fillRow(w.made, y, bits)
	w.scale(r.v, samples{w: w.made}, i, bits)
	return r.v
}

// scale sets dst to a row of plane i, scaled across, with 8 bits after the
// point. The samples have round bits after the point already.
func (w *worker) scale(dst []uint32, src samples, i int, round uint) {
	d := w.d
	a, q := d.along(i), &d.planes[i]
	taps := d.p.Taps
	n := len(a.cols) / taps
	if a.plain && q.step == 1 {
		w.widen(dst[:n], src, int(a.cols[0].A), 8-round)
		return
	}
	k, b := 0, src.b
	if src.w != nil {
		k, b = 1, unsafe.Slice((*byte)(unsafe.Pointer(&src.w[0])), 2*len(src.w))
	}
	switch {
	case a.quick[k] && taps == 1:
		codec.ScaleRow(dst, b, &a.picks[k], round)
		return
	case a.quick[k]:
		w.taps = grown(w.taps, (len(a.cols)+7)&^7)
		codec.ScaleRow(w.taps, b, &a.picks[k], 0)
		mean(dst[:n], w.taps, taps, taps)
	case src.w != nil:
		scaleRow(dst[:n], src.w, a.cols, q.step, taps)
	default:
		scaleRow(dst[:n], src.b, a.cols, q.step, taps)
	}
	if round != 0 {
		for x, v := range dst[:n] {
			dst[x] = (v + 1<<(round-1)) >> round
		}
	}
}

var bigEndian = *(*byte)(unsafe.Pointer(&[1]uint16{1})) == 0

// wide returns the n little-endian samples at the start of b.
func wide(b []byte, n int) []uint16 {
	b = b[:2*n]
	if !bigEndian && uintptr(unsafe.Pointer(&b[0]))&1 == 0 {
		return unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), n)
	}
	s := make([]uint16, n)
	for i := range s {
		s[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return s
}

func scaleRow[T byte | uint16](dst []uint32, src []T, cols []codec.Column, step, taps int) {
	switch {
	case taps == 1 && step == 1:
		cols = cols[:len(dst)]
		for x := range dst {
			c := &cols[x]
			dst[x] = uint32(src[c.A])*(256-c.W) + uint32(src[c.B])*c.W
		}
	case taps == 1:
		cols = cols[:len(dst)]
		for x := range dst {
			c := &cols[x]
			dst[x] = uint32(src[int(c.A)*2])*(256-c.W) + uint32(src[int(c.B)*2])*c.W
		}
	default:
		for x := range dst {
			t := uint32(0)
			for _, c := range cols[x*taps:][:taps] {
				t += uint32(src[int(c.A)*step])*(256-c.W) + uint32(src[int(c.B)*step])*c.W
			}
			dst[x] = (t + uint32(taps)/2) / uint32(taps)
		}
	}
}

func byteOf(v int64) byte { return byte(min(max(v, 0), 255)) }

// show turns the sums into the pixels of a gfx.Surface.
func (w *worker) show(dst []byte) {
	k := &w.d.k
	n, done := len(dst)/4, 0
	luma, cb, cr := w.sum[0], w.sum[1], w.sum[2]
	if w.d.quick {
		done = codec.ShowRow(dst, luma, cb, cr, &w.d.colours)
		if done < n {
			var last [32]byte
			codec.ShowRow(last[:], luma[done:], cb[done:], cr[done:], &w.d.colours)
			copy(dst[4*done:], last[:])
			return
		}
	}
	luma, cb, cr = luma[:n], cb[:n], cr[:n]
	for x := done; x < n; x++ {
		y, u, v := int64(luma[x]), int64(cb[x]), int64(cr[x])
		p := dst[4*x:][:4:4]
		p[2] = byteOf((y*k[0][0] + u*k[0][1] + v*k[0][2] + k[0][3]) >> 40)
		p[1] = byteOf((y*k[1][0] + u*k[1][1] + v*k[1][2] + k[1][3]) >> 40)
		p[0] = byteOf((y*k[2][0] + u*k[2][1] + v*k[2][2] + k[2][3]) >> 40)
		p[3] = 255
	}
}

// showTables is show for colours that go through tables.
func (w *worker) showTables(dst []byte) {
	n, done := len(dst)/4, 0
	luma, cb, cr := w.sum[0], w.sum[1], w.sum[2]
	if w.d.vector {
		done = codec.ToneRow(dst, luma, cb, cr, &w.d.tones)
		if done < n {
			var last [32]byte
			codec.ToneRow(last[:], luma[done:], cb[done:], cr[done:], &w.d.tones)
			copy(dst[4*done:], last[:])
			return
		}
	}
	t, m := w.d.conv.Tables, &w.d.m
	for x := done; x < n; x++ {
		y, u, v := float32(luma[x]), float32(cb[x]), float32(cr[x])
		var c [3]float32
		for i := range c { // see yuv.Tables.Show for why float32 is everywhere
			c[i] = float32(m[i][0]*y) + float32(m[i][1]*u) + float32(m[i][2]*v) + m[i][3]
		}
		p := dst[4*x:][:4]
		p[2], p[1], p[0] = t.Show(c[0], c[1], c[2])
		p[3] = 255
	}
}
