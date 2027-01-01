package video

import (
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/image/gfx"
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
	if _, ok := c.(*gfx.Surface); ok { // others may keep it for later
		surfaces.Put(s)
	}
}

var surfaces = sync.Pool{New: func() any { return new(gfx.Surface) }}

// DrawTo fills s with the picture, scaled to its size, as Draw would. It works
// on several CPU cores at once. A frame that Check has an error for isn't drawn.
func (f *Frame) DrawTo(s *gfx.Surface) {
	f.drawTo(s)
}

// drawTo reports whether s was filled. A reused surface can still
// contain the previous picture if the frame could not be loaded.
func (f *Frame) drawTo(s *gfx.Surface) bool {
	if s.W <= 0 || s.H <= 0 || f.Load() != nil || f.Check() != nil {
		return false
	}
	m := gfx.Scale(float64(f.Width)/float64(s.W), float64(f.Height)/float64(s.H))
	p, ok := yuv.NewPlace(m, f.chroma(), image.Rect(0, 0, s.W, s.H))
	if !ok {
		return false
	}
	d := &drawing{f: f, s: s, p: p}
	d.prepare()
	const band = 32 // rows
	bands := (s.H + band - 1) / band
	var next atomic.Int64
	work := func() {
		w := d.worker()
		for {
			i := int(next.Add(1)) - 1
			if i >= bands {
				return
			}
			for y := i * band; y < min((i+1)*band, s.H); y++ {
				w.row(y)
			}
		}
	}
	var wg sync.WaitGroup
	if s.W*s.H > 1<<15 {
		for range min(runtime.GOMAXPROCS(0), bands) - 1 {
			wg.Add(1)
			go func() { defer wg.Done(); work() }()
		}
	}
	work()
	wg.Wait()
	return true
}

// drawing is what the goroutines that draw one frame share.
type drawing struct {
	f              *Frame
	s              *gfx.Surface
	p              yuv.Place
	planes         [3]plane
	luma, chroma   []column
	plainX, plainC bool // each pixel has a sample of its own
	conv           yuv.Conversion
	k              [3][4]int64 // conv.M for sums, see show
	shown          int         // Frame.rows
}

// plane is a plane of samples, of which each step-th one counts.
type plane struct {
	pix    []byte
	stride int
	w, h   int
	step   int
	wide   bool // 16 bits
}

// column is what a point in a pixel is mixed of.
type column struct {
	a, b int32 // samples
	w    uint32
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
	d.luma, d.plainX = d.columns(d.p.X, d.planes[0].w)
	d.chroma, d.plainC = d.columns(d.p.CX, d.planes[1].w)
	d.conv = f.conversion()
	for i, r := range d.conv.M {
		// Sums have 16 bits after the point.
		for j := range 3 {
			d.k[i][j] = int64(math.Round(r[j] * (1 << 24)))
		}
		d.k[i][3] = int64(math.Round((r[3] + 0.5) * (1 << 40)))
	}
}

func (d *drawing) columns(l yuv.Line, size int) ([]column, bool) {
	cs := make([]column, d.s.W*d.p.Taps)
	plain := d.p.Taps == 1
	for x := range cs {
		i, w := yuv.Split(l.At(x, 0))
		if w == 256 {
			i, w = i+1, 0
		}
		cs[x] = column{int32(min(max(i, 0), size-1)), int32(min(max(i+1, 0), size-1)), w}
		plain = plain && w == 0 && int(cs[x].a) == x
	}
	return cs, plain
}

// worker is one goroutine's memory.
type worker struct {
	d    *drawing
	rows [3][2]mixed
	sum  [3][]uint32 // of the row, 16 bits after the point
	made []uint16    // a row that an interlaced frame doesn't have
}

// mixed is a row of a plane, scaled across: 8 bits after the point.
type mixed struct {
	y int
	v []uint32
}

func (d *drawing) worker() *worker {
	w := &worker{d: d}
	n := d.s.W
	mem := make([]uint32, 9*n)
	for i := range 3 {
		for j := range 2 {
			w.rows[i][j] = mixed{y: -1, v: mem[:n:n]}
			mem = mem[n:]
		}
		w.sum[i], mem = mem[:n:n], mem[n:]
	}
	return w
}

func (w *worker) row(y int) {
	d := w.d
	w.mix(0, d.p.Y, y)
	if d.f.Format.Planes() > 1 {
		w.mix(1, d.p.CY, y)
		w.mix(2, d.p.CY, y)
	}
	dst := d.s.Pix[y*d.s.Stride:][:4*d.s.W]
	if d.conv.Tables != nil {
		w.showTables(dst)
	} else {
		w.show(dst)
	}
}

// mix fills sum[i] for the row y of pixels.
func (w *worker) mix(i int, l yuv.Line, y int) {
	d := w.d
	h := d.planes[i].h
	sum := w.sum[i]
	if d.p.Taps == 1 {
		k, v := yuv.Split(l.At(0, y))
		a, b := w.across(i, min(max(k, 0), h-1)), []uint32(nil)
		if v != 0 {
			b = w.across(i, min(max(k+1, 0), h-1))
		}
		blend(sum, a, b, v)
		return
	}
	total := make([]uint64, len(sum))
	n := uint64(d.p.Taps)
	for t := range d.p.Taps {
		k, v := yuv.Split(l.At(0, d.p.Taps*y+t))
		a, b := w.across(i, min(max(k, 0), h-1)), w.across(i, min(max(k+1, 0), h-1))
		for x := range total {
			total[x] += uint64(a[x])*uint64(256-v) + uint64(b[x])*uint64(v)
		}
	}
	for x, t := range total {
		sum[x] = uint32((t + n/2) / n)
	}
}

func blend(sum, a, b []uint32, v uint32) {
	a = a[:len(sum)]
	if v == 0 {
		for x := range sum {
			sum[x] = a[x] << 8
		}
		return
	}
	b = b[:len(sum)]
	u := 256 - v
	for x := range sum {
		sum[x] = a[x]*u + b[x]*v
	}
}

// across returns row y of plane i, scaled across. The last two are kept.
func (w *worker) across(i, y int) []uint32 {
	rows := &w.rows[i]
	if rows[1].y == y {
		return rows[1].v
	}
	if rows[0].y == y {
		rows[0], rows[1] = rows[1], rows[0]
		return rows[1].v
	}
	rows[0], rows[1] = rows[1], rows[0]
	r := &rows[1]
	r.y = y
	d := w.d
	q := &d.planes[i]
	cols, plain := d.luma, d.plainX
	if i > 0 {
		cols, plain = d.chroma, d.plainC
	}
	src := q.pix[y*q.stride:]
	n := q.w*q.step - q.step + 1 // samples from the first to the last
	switch {
	case d.shown != 0 && y&1 != d.shown-1:
		if cap(w.made) < n {
			w.made = make([]uint16, max(n, d.planes[0].w))
		}
		bits := madeUp(d.f.Format)
		q.fillRow(w.made[:n], y, bits)
		scaleRow(r.v, w.made[:n], cols, q.step, d.p.Taps, plain)
		if bits != 0 {
			for x, v := range r.v {
				r.v[x] = (v + 1<<(bits-1)) >> bits
			}
		}
	case q.wide:
		scaleRow(r.v, wide(src, n), cols, q.step, d.p.Taps, plain)
	default:
		scaleRow(r.v, src[:n], cols, q.step, d.p.Taps, plain)
	}
	return r.v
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

func scaleRow[T byte | uint16](dst []uint32, src []T, cols []column, step, taps int, plain bool) {
	switch {
	case plain && step == 1:
		src = src[:len(dst)]
		for x := range dst {
			dst[x] = uint32(src[x]) << 8
		}
	case taps == 1 && step == 1:
		cols = cols[:len(dst)]
		for x := range dst {
			c := &cols[x]
			dst[x] = uint32(src[c.a])*(256-c.w) + uint32(src[c.b])*c.w
		}
	case taps == 1:
		cols = cols[:len(dst)]
		for x := range dst {
			c := &cols[x]
			dst[x] = uint32(src[int(c.a)*2])*(256-c.w) + uint32(src[int(c.b)*2])*c.w
		}
	default:
		for x := range dst {
			t := uint32(0)
			for _, c := range cols[x*taps:][:taps] {
				t += uint32(src[int(c.a)*step])*(256-c.w) + uint32(src[int(c.b)*step])*c.w
			}
			dst[x] = (t + uint32(taps)/2) / uint32(taps)
		}
	}
}

func byteOf(v int64) byte { return byte(min(max(v, 0), 255)) }

// show turns the sums into the pixels of a gfx.Surface.
func (w *worker) show(dst []byte) {
	k := &w.d.k
	n := len(dst) / 4
	luma, cb, cr := w.sum[0][:n], w.sum[1][:n], w.sum[2][:n]
	for x := range luma {
		y, u, v := int64(luma[x]), int64(cb[x]), int64(cr[x])
		p := dst[4*x:][:4:4]
		p[2] = byteOf((y*k[0][0] + u*k[0][1] + v*k[0][2] + k[0][3]) >> 40)
		p[1] = byteOf((y*k[1][0] + u*k[1][1] + v*k[1][2] + k[1][3]) >> 40)
		p[0] = byteOf((y*k[2][0] + u*k[2][1] + v*k[2][2] + k[2][3]) >> 40)
		p[3] = 255
	}
}

func (w *worker) showTables(dst []byte) {
	t := w.d.conv.Tables
	var m [3][4]float32
	for i, r := range w.d.conv.M {
		for j, v := range r {
			m[i][j] = float32(v)
			if j < 3 {
				m[i][j] /= 1 << 16
			}
		}
	}
	for x := range w.sum[0] {
		y, u, v := float32(w.sum[0][x]), float32(w.sum[1][x]), float32(w.sum[2][x])
		p := dst[4*x:][:4]
		p[2], p[1], p[0] = t.Show(m[0][0]*y+m[0][1]*u+m[0][2]*v+m[0][3], m[1][0]*y+m[1][1]*u+m[1][2]*v+m[1][3], m[2][0]*y+m[2][1]*u+m[2][2]*v+m[2][3])
		p[3] = 255
	}
}
