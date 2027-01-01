package decode

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
)

// mostNoted is how many pictures are remembered until their frames come: more
// than a decoder holds.
const mostNoted = 256

// fieldGap is the longest time between the two fields of one frame. Broadcasts
// have 20 ms or less.
const fieldGap = 100 * time.Millisecond

// fields looks after interlaced H.265, which the system's decoders don't. Where
// each picture is one field, they give out frames of half the height: two of
// those are woven into one frame here. Where a frame holds two fields, they
// don't all say so.
type fields struct {
	backend
	scan      *h265.Scanner
	timescale int64
	noted     []notedScan // of the packets whose frames may still come
	scans     []h265.Scan // of one packet, kept for its memory
	maxPixels int         // of a woven frame, if more than 0

	held *video.Frame // a first field that waits for the second
	what h265.Scan    // of held
	// first is the field that begins a frame of this stream, as far as the
	// last place where decoding can begin showed it.
	first h265.Field

	pool *wovenPool
}

type notedScan struct {
	time time.Duration
	scan h265.Scan
}

// newFields wraps the decoder of an H.265 track. s is nil where the track's
// CodecPrivate is not to be read; then b is returned as it is.
func newFields(b backend, s *h265.Scanner, timescale int64, maxPixels int) backend {
	if s == nil {
		return b
	}
	return &fields{backend: b, scan: s, timescale: timescale, maxPixels: maxPixels, pool: &wovenPool{}}
}

// newFieldScanner returns the scanner for a track, or nil.
func newFieldScanner(t media.Track) *h265.Scanner {
	if t.Codec != media.CodecH265 {
		return nil
	}
	s, err := h265.NewScanner(t.CodecPrivate)
	if err != nil {
		return nil // the decoder may still like it
	}
	return s
}

func (d *fields) decode(p media.Packet) ([]*video.Frame, error) {
	d.note(p)
	frames, err := d.backend.decode(p)
	frames, werr := d.join(frames)
	if err == nil {
		err = werr
	}
	return frames, err
}

// note reads what a packet says of its pictures.
func (d *fields) note(p media.Packet) {
	d.scans = d.scan.Scan(d.scans[:0], p.Data)
	for _, s := range d.scans {
		if s.Begins {
			d.first = s.Field
		}
		if p.Discard || !s.Interlaced && s.Field == h265.Frame {
			continue
		}
		if len(d.noted) == mostNoted {
			d.noted = slices.Delete(d.noted, 0, 1)
		}
		d.noted = append(d.noted, notedScan{timeOf(p.PTS, d.timescale), s})
	}
}

func (d *fields) drain() ([]*video.Frame, error) {
	frames, err := d.backend.drain()
	out, werr := d.join(frames)
	if err == nil {
		err = werr
	}
	out, werr = d.alone(out)
	if err == nil {
		err = werr
	}
	d.clear()
	return out, err
}

func (d *fields) reset() error {
	d.clear()
	return d.backend.reset()
}

func (d *fields) close() {
	d.clear()
	d.backend.close()
}

func (d *fields) clear() {
	if d.held != nil {
		d.held.Release()
		d.held = nil
	}
	d.noted = d.noted[:0]
	d.first = h265.Frame
	d.scan.Reset()
}

// join takes the decoder's frames, which are in the order shown, and returns
// those to show.
func (d *fields) join(frames []*video.Frame) ([]*video.Frame, error) {
	if d.held == nil && len(d.noted) == 0 {
		return frames, nil
	}
	var out []*video.Frame
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	for _, f := range frames {
		i := slices.IndexFunc(d.noted, func(n notedScan) bool { return n.time == f.Time })
		var s h265.Scan
		if i >= 0 {
			s = d.noted[i].scan
			d.noted = slices.Delete(d.noted, i, i+1)
		}
		// A decoder that puts the fields together itself gives frames of
		// twice the height.
		whole := s.Field != h265.Frame && f.Height >= s.Height+s.Height/2
		if s.Field == h265.Frame || whole {
			var err error
			out, err = d.alone(out)
			keep(err)
			if s.Interlaced || whole {
				f.Interlaced = true
				f.TopFirst = s.TopFirst || s.Field == h265.TopField
			}
			out = append(out, f)
			continue
		}
		if d.held != nil && d.pairs(s, f) {
			w, err := d.weave(d.held, f, d.what.Field == h265.TopField)
			if err == nil {
				d.held.Release()
				f.Release()
				d.held = nil
				out = append(out, w)
				continue
			}
			keep(err)
		}
		var err error
		out, err = d.alone(out)
		keep(err)
		d.held, d.what = f, s
		// Its other half is before it, and that never came.
		if s.Mate < 0 {
			out, err = d.alone(out)
			keep(err)
		}
	}
	return out, first
}

// pairs reports whether f is the other field of the one that is held.
func (d *fields) pairs(s h265.Scan, f *video.Frame) bool {
	h := d.held
	switch {
	case s.Field == d.what.Field || s.Mate > 0 || d.what.Mate < 0:
		return false
	case d.what.Mate == 0 && s.Mate == 0 && d.first != h265.Frame && d.what.Field != d.first:
		return false // f begins the next frame
	case f.Format != h.Format || f.Width != h.Width || f.Height != h.Height:
		return false
	}
	gap := f.Time - h.Time
	return gap >= 0 && gap <= fieldGap
}

// alone appends the field that is held, if one is, with each of its rows twice:
// its other half is lost.
func (d *fields) alone(out []*video.Frame) ([]*video.Frame, error) {
	f := d.held
	if f == nil {
		return out, nil
	}
	d.held = nil
	defer f.Release()
	w, err := d.weave(f, f, true)
	if err != nil {
		return out, err
	}
	return append(out, w), nil
}

// weave makes the frame of two fields, a being the earlier; they are the same
// one for a field that is alone. aTop says that a has the even rows. The fields
// stay the caller's.
func (d *fields) weave(a, b *video.Frame, aTop bool) (*video.Frame, error) {
	for _, f := range []*video.Frame{a, b} {
		err := f.Load()
		if err == nil {
			err = f.Check()
		}
		if err != nil {
			return nil, fmt.Errorf("%w: a field: %w", ErrData, err)
		}
	}
	if d.maxPixels > 0 && a.Width > 0 && 2*a.Height > d.maxPixels/a.Width {
		return nil, fmt.Errorf("%w: %d x %d", ErrTooLarge, a.Width, 2*a.Height)
	}
	top, bottom := a, b
	if !aTop {
		top, bottom = b, a
	}
	w := &video.Frame{
		Width: a.Width, Height: 2 * a.Height, Format: a.Format, Color: a.Color, Chroma: a.Chroma,
		Time: a.Time, Duration: a.Duration, Key: a.Key || b.Key,
	}
	w.RenderWidth, w.RenderHeight = wovenRender(a)
	if a != b {
		w.Interlaced, w.TopFirst = true, aTop
		switch {
		case a.Duration > 0 && b.Duration > 0:
			w.Duration = b.Time + b.Duration - a.Time
		default:
			w.Duration = 2 * (b.Time - a.Time)
		}
	}
	size := 0
	for i := range w.Format.Planes() {
		n, rows := w.Format.PlaneSize(i, w.Width, w.Height)
		size += n * rows
	}
	mem := d.pool.get(size)
	pool := d.pool
	w.OnRelease = func(*video.Frame) { pool.put(mem) }
	at := 0
	for i := range w.Format.Planes() {
		n, rows := w.Format.PlaneSize(i, w.Width, w.Height)
		_, have := a.Format.PlaneSize(i, a.Width, a.Height)
		plane := mem[at : at+n*rows : at+n*rows]
		at += n * rows
		w.Planes[i], w.Stride[i] = plane, n
		for y := range rows {
			from := top
			if y&1 != 0 {
				from = bottom
			}
			row := from.Stride[i] * min(y/2, have-1)
			copy(plane[y*n:][:n], from.Planes[i][row:])
		}
	}
	return w, nil
}

// wovenRender returns the size to show the frame of two fields at, from that of
// one field. A stream or file says how wide a sample is for the frame, as a
// rule, and some for the field, whose samples are twice as tall. Which it is
// shows in the number: no video has samples of a frame that are narrower than
// three quarters of their height.
func wovenRender(f *video.Frame) (w, h int) {
	if f.RenderWidth <= 0 || f.RenderHeight <= 0 {
		return 0, 0
	}
	sample := float64(f.RenderWidth) * float64(f.Height) / (float64(f.RenderHeight) * float64(f.Width))
	if sample < 0.75 {
		sample *= 2
	}
	v := math.Round(float64(f.Width) * sample)
	if !(v >= 1 && v <= 1<<20) || int(v) == f.Width {
		return 0, 0
	}
	return int(v), 2 * f.Height
}

// wovenPool keeps the memory of woven frames that were released.
type wovenPool struct {
	mu   sync.Mutex
	free [][]byte
}

func (p *wovenPool) get(size int) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, m := range p.free {
		if cap(m) >= size && cap(m)/2 <= size {
			p.free = slices.Delete(p.free, i, i+1)
			return m[:size]
		}
	}
	return make([]byte, size)
}

func (p *wovenPool) put(m []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.free) < 8 {
		p.free = append(p.free, m)
	}
}
