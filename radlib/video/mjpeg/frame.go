package mjpeg

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/mpegdct"
)

// Push reads a packet's headers. The rest is the work of a goroutine for each
// frame: images don't need one another.

// shape is how the memory of a frame is laid out.
type shape struct {
	stride, rows [3]int
}

type picture struct {
	shape  shape
	planes [3][]byte
}

// job is a packet in work. Its memory is used again for later ones.
type job struct {
	d      *Decoder
	data   []byte // of the packet
	images [2]jpegImage
	fields int  // images of a frame, of which the second may be missing
	lost   bool // it is missing because it is damaged
	specs  []spec
	frame  *Frame
	pic    *picture
	done   bool
	err    error

	worker worker
	tables []*huffman // built of specs, or of those of an earlier packet
	plain  []byte
}

// worker is what decoding a scan needs at hand.
type worker struct {
	dct           mpegdct.Block
	scan          *scan
	to            [3]target // by component
	dc, ac        [3]*huffman
	alone         bool // the scan has one component
	units, across int
}

// table returns the table of j.specs[i], nil if that is none.
func (j *job) table(i int) *huffman {
	for len(j.tables) <= i {
		j.tables = append(j.tables, new(huffman))
	}
	h := j.tables[i]
	if h.good && h.spec == j.specs[i] || h.build(&j.specs[i]) {
		return h
	}
	return nil
}

func (d *Decoder) push(data []byte, tag int64) error {
	if len(data) == 0 {
		return invalid("empty packet")
	}
	j := d.newJob()
	j.data = append(j.data[:0], data...)
	if err := d.parse(j); err != nil {
		d.mu.Lock()
		d.free = append(d.free, j)
		d.mu.Unlock()
		return err
	}
	j.frame = j.describe()
	j.frame.Tag = tag
	d.outputs = append(d.outputs, j)
	threads := d.threads(j.frame.Width, j.frame.Height*j.images[0].cost())
	d.mu.Lock()
	d.keep = threads + min(threads, 4) // those in work, and a few that are shown
	d.mu.Unlock()
	if threads == 1 {
		j.pic = d.newPicture(j.shape())
		j.decode()
		j.done = true
		return nil
	}
	d.mu.Lock()
	for d.running >= threads || len(d.outputs) > 2*threads && !d.outputs[0].done {
		d.changed.Wait()
	}
	d.running++
	d.mu.Unlock()
	j.pic = d.newPicture(j.shape())
	go j.run()
	return nil
}

func (j *job) run() {
	j.decode()
	d := j.d
	d.mu.Lock()
	j.done = true
	d.running--
	d.changed.Broadcast()
	d.mu.Unlock()
}

// describe returns the frame that the packet's headers promise.
func (j *job) describe() *Frame {
	m := &j.images[0]
	f := &Frame{Width: m.width, Height: m.height * j.fields, Gray: len(m.comps) == 1, RGB: m.rgb(), Color: media.ColorInfo{BitDepth: 8}}
	f.Color.FullRange = !m.limited || f.RGB
	if f.RGB {
		f.Color.Transfer = 13 // sRGB
		f.Color.Primaries = 1
	} else {
		f.Color.Matrix = 5
	}
	if !f.Gray {
		f.SubsamplingX, f.SubsamplingY = min(int(m.comps[0].h/m.comps[1].h), 2)-1, int(m.comps[0].v/m.comps[1].v)-1
	}
	f.RenderWidth, f.RenderHeight = f.Width, f.Height
	// Some write the dots for an inch of a paper here.
	if x, y := m.aspectX, m.aspectY; j.fields == 1 && x > 0 && y > 0 && x != y && max(x, y) <= 4*min(x, y) {
		if x > y {
			f.RenderWidth = (f.Width*x + y/2) / y
		} else {
			f.RenderHeight = (f.Height*y + x/2) / x
		}
	}
	if j.fields == 2 && j.images[1].scans != nil {
		f.Interlaced = true
		f.TopFirst = j.d.FieldOrder != 6 && j.d.FieldOrder != 9
		if j.d.FieldOrder == 0 {
			f.TopFirst = !j.bottom(0)
		}
	}
	return f
}

// bottom reports whether image i is the field of the lower rows.
func (j *job) bottom(i int) bool {
	a, b := j.images[0].polarity, j.images[1].polarity
	switch {
	case a == 2 && b != 2:
		return i == 0
	case a == 1 && b != 1, a == 0 && b == 2:
		return i == 1
	case a == 0 && b == 1:
		return i == 0
	}
	first := j.d.FieldOrder == 6 || j.d.FieldOrder == 14
	return first == (i == 0)
}

// shape returns the memory the frame needs: whole units of the scan.
func (j *job) shape() (s shape) {
	m := &j.images[0]
	for i, c := range m.comps {
		s.stride[i] = 8 * m.across * int(c.h) * m.widen(i)
		s.rows[i] = 8 * m.down * int(c.v) * j.fields
	}
	return s
}

// cost is how many times the memory of a picture decoding it takes: image/jpeg
// keeps four bytes for each coefficient of a progressive one.
func (m *jpegImage) cost() int {
	if m.progressive {
		return 5
	}
	return 1
}

// widen returns 2 if the samples of a plane are to be doubled.
func (m *jpegImage) widen(i int) int {
	if m.comps[0].h/m.comps[i].h == 4 {
		return 2
	}
	return 1
}

// plane returns which plane a component is.
func (m *jpegImage) plane(i int) int {
	if m.rgb() {
		return [3]int{2, 0, 1}[i]
	}
	return i
}

func (j *job) decode() {
	defer func() {
		if r := recover(); r != nil {
			j.err = fmt.Errorf("mjpeg: internal error: %v", r)
		}
	}()
	j.err = nil
	first := &j.images[0]
	if first.progressive {
		j.err = j.decodeProgressive()
		return
	}
	for i := range j.fields {
		m := &j.images[i]
		if m.scans == nil {
			continue
		}
		to := &j.worker.to
		for c := range m.comps {
			p := m.plane(c)
			comp := m.comps[c]
			t := target{pix: j.pic.planes[p], stride: j.pic.shape.stride[p], h: int(comp.h), v: int(comp.v)}
			t.columns = divUp(divUp(m.width*t.h, int(m.comps[0].h)), 8)
			t.rows = divUp(divUp(m.height*t.v, int(m.comps[0].v)), 8)
			if j.fields == 2 {
				if j.bottom(i) {
					t.pix = t.pix[t.stride:]
				}
				t.stride *= 2
			}
			to[c] = t
		}
		for k := range m.scans {
			if !j.decodeScan(m, &m.scans[k]) {
				j.frame.Damaged = true
			}
		}
		for c := range m.comps {
			if !m.comps[c].scanned {
				j.frame.Damaged = true
				t := to[c]
				for y := range m.down * 8 * t.v {
					line := t.pix[y*t.stride:][:m.across*8*t.h]
					for x := range line {
						line[x] = 0x80
					}
				}
			}
		}
	}
	if j.fields == 2 && j.images[1].scans == nil {
		j.frame.Damaged = j.frame.Damaged || j.lost
		from, to := 0, 1
		if j.bottom(0) {
			from, to = 1, 0
		}
		for i := range first.comps {
			p, n := j.pic.planes[i], j.pic.shape.stride[i]
			for y := 0; y < j.pic.shape.rows[i]; y += 2 {
				copy(p[(y+to)*n:][:n], p[(y+from)*n:][:n])
			}
		}
	}
	for i := range first.comps {
		if first.widen(i) == 2 {
			n := j.pic.shape.stride[i]
			for p := j.pic.planes[i]; len(p) >= n; p = p[n:] {
				for x := n/2 - 1; x >= 0; x-- {
					p[2*x], p[2*x+1] = p[x], p[x]
				}
			}
		}
	}
}

// decodeProgressive leaves the image to the standard library.
func (j *job) decodeProgressive() error {
	m := &j.images[0]
	img, err := jpeg.Decode(bytes.NewReader(m.data))
	if err != nil {
		var bad jpeg.UnsupportedError
		if errors.As(err, &bad) {
			return unsupported("%v", err)
		}
		return invalid("%v", err)
	}
	out := j.pic
	// put copies rows of plane i, and doubles their samples if need be.
	put := func(i int, pix []byte, stride int) {
		wide := m.widen(i)
		n := out.shape.stride[i]
		for y := 0; y*n < len(out.planes[i]) && y*stride < len(pix); y++ {
			line, from := out.planes[i][y*n:][:n], pix[y*stride:]
			if wide == 1 {
				copy(line, from)
				continue
			}
			for x := 0; 2*x+1 < n && x < len(from); x++ {
				line[2*x], line[2*x+1] = from[x], from[x]
			}
		}
	}
	switch img := img.(type) {
	case *image.Gray:
		put(0, img.Pix, img.Stride)
	case *image.YCbCr:
		put(0, img.Y, img.YStride)
		put(1, img.Cb, img.CStride)
		put(2, img.Cr, img.CStride)
	case *image.RGBA:
		if !m.rgb() {
			return unsupported("RGB with subsampling")
		}
		for y := range m.height {
			for x := range m.width {
				c := img.At(x, y).(color.RGBA)
				at := y*out.shape.stride[0] + x
				out.planes[0][at], out.planes[1][at], out.planes[2][at] = c.G, c.B, c.R
			}
		}
	default:
		return unsupported("image of type %T", img)
	}
	return nil
}

func (d *Decoder) newJob() *job {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.changed.L == nil {
		d.changed.L = &d.mu
	}
	if n := len(d.free); n > 0 {
		j := d.free[n-1]
		d.free = d.free[:n-1]
		return j
	}
	return &job{d: d}
}

func (d *Decoder) newPicture(s shape) *picture {
	d.mu.Lock()
	for n := len(d.frames); n > 0; n-- {
		p := d.frames[n-1]
		d.frames[n-1] = nil
		d.frames = d.frames[:n-1]
		if p.shape == s {
			d.mu.Unlock()
			return p
		}
	}
	d.mu.Unlock()
	p := &picture{shape: s}
	for i := range p.planes {
		p.planes[i] = make([]byte, s.stride[i]*s.rows[i])
	}
	return p
}

func (d *Decoder) putPicture(p *picture) {
	d.mu.Lock()
	if len(d.frames) < d.keep {
		d.frames = append(d.frames, p)
	}
	d.mu.Unlock()
}

// ready returns the frames that are ready, up to the first that isn't, or all.
func (d *Decoder) ready(all bool) ([]*Frame, error) {
	var out []*Frame
	for len(d.outputs) > 0 {
		j := d.outputs[0]
		d.mu.Lock()
		for all && !j.done {
			d.changed.Wait()
		}
		done := j.done
		d.mu.Unlock()
		if !done || j.err != nil && len(out) > 0 {
			break // the error comes with the next call
		}
		copy(d.outputs, d.outputs[1:])
		d.outputs[len(d.outputs)-1] = nil
		d.outputs = d.outputs[:len(d.outputs)-1]
		f, pic, err := j.frame, j.pic, j.err
		d.mu.Lock()
		j.done, j.frame, j.pic = false, nil, nil
		d.free = append(d.free, j)
		d.mu.Unlock()
		if err != nil {
			d.putPicture(pic)
			return nil, err
		}
		for i := range f.Planes {
			n := pic.shape.stride[i]
			if n == 0 {
				break
			}
			w, h := f.Width, f.Height
			if i > 0 {
				w, h = (w+f.SubsamplingX)>>f.SubsamplingX, (h+f.SubsamplingY)>>f.SubsamplingY
			}
			to := (h-1)*n + w
			f.Planes[i], f.Strides[i] = pic.planes[i][:to:to], n
		}
		f.decoder, f.picture = d, pic
		out = append(out, f)
	}
	return out, nil
}

// Release gives the memory of the frame back to the decoder, for a later
// frame. The frame must not be used any more. Without it the garbage
// collector takes the memory. It may be called from any goroutine.
func (f *Frame) Release() {
	d, p := f.decoder, f.picture
	f.decoder, f.picture, f.Planes = nil, nil, [3][]byte{}
	if d != nil {
		d.putPicture(p)
	}
}
