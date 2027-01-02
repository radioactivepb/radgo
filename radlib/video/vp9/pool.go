package vp9

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// pools keeps memory that frames need again and again.
type pools struct {
	mu       sync.Mutex
	frames   []*frame
	readers  []*tileReader
	builders []*builder
	rows     []*sbRow
	modes    []*modes
	pictures []*picture
	outputs  [][]uint16 // of released frames
}

func take[T any](p *pools, s *[]*T) *T {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(*s)
	if n == 0 {
		return new(T)
	}
	v := (*s)[n-1]
	(*s)[n-1] = nil
	*s = (*s)[:n-1]
	return v
}

func give[T any](p *pools, s *[]*T, v *T) {
	p.mu.Lock()
	*s = append(*s, v)
	p.mu.Unlock()
}

// newModes returns n mode infos that are not set, with one user.
func (d *Decoder) newModes(n int) *modes {
	m := take(&d.pools, &d.pools.modes)
	if cap(m.mis) < n {
		m.mis = make([]modeInfo, n)
	}
	m.mis = m.mis[:n]
	m.users = 1
	return m
}

func (d *Decoder) retainModes(m *modes) {
	d.pools.mu.Lock()
	m.users++
	d.pools.mu.Unlock()
}

func (d *Decoder) releaseModes(m *modes) {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if m.users--; m.users == 0 {
		d.pools.modes = append(d.pools.modes, m)
	}
}

// picture is a set of planes. They are padded so that whole superblocks fit;
// w and h give the visible size of each.
type picture struct {
	planes   [3]plane
	bitDepth int
	subX     int
	subY     int
}

type plane struct {
	pix    []uint16
	stride int
	w, h   int
}

// newPicture returns a picture whose samples are not set, from one that isn't
// used any more if there is one that fits.
func (d *Decoder) newPicture(h *hdr.Header) *picture {
	p := &picture{bitDepth: int(h.Color.BitDepth), subX: int(h.Color.SubsamplingX), subY: int(h.Color.SubsamplingY)}
	var size [3]int
	for i := range p.planes {
		sx, sy := 0, 0
		if i > 0 {
			sx, sy = p.subX, p.subY
		}
		stride := (h.Width + 63) &^ 63 >> sx
		p.planes[i] = plane{stride: stride, w: (h.Width + sx) >> sx, h: (h.Height + sy) >> sy}
		size[i] = stride * ((h.Height + 63) &^ 63 >> sy)
	}
	d.pools.mu.Lock()
	free := d.pools.pictures
	d.pools.pictures = free[:0]
	var old *picture
	for _, f := range free {
		fits := true
		for i := range size {
			fits = fits && len(f.planes[i].pix) == size[i]
		}
		switch {
		case !fits: // of another size: let it go
		case old == nil:
			old = f
		default:
			d.pools.pictures = append(d.pools.pictures, f)
		}
	}
	clear(free[len(d.pools.pictures):])
	d.pools.mu.Unlock()
	for i := range p.planes {
		if old != nil {
			p.planes[i].pix = old.planes[i].pix
		} else {
			p.planes[i].pix = make([]uint16, size[i]+codec.ReadMargin)[:size[i]]
		}
	}
	return p
}

// maxPictures bounds the pictures that are kept for later frames.
const maxPictures = 8

// recycle takes back a picture that nothing uses any more.
func (d *Decoder) recycle(p *picture) {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if p != nil && len(d.pools.pictures) < maxPictures {
		d.pools.pictures = append(d.pools.pictures, p)
	}
}

// decoded is a frame that may still be in work: a reference frame of later
// ones, or one to output.
type decoded struct {
	done  chan struct{} // closed when no one works on it any more
	pic   *picture
	job   *codec.Job
	rows  codec.Progress // the rows of superblocks that are final, see waitRow
	err   any            // what decoding failed with
	users int            // see retain

	width, height int
	color         hdr.ColorConfig
}

// wait waits until the frame is decoded. It returns nil if that failed.
func (f *decoded) wait() *picture {
	<-f.done
	if f.err != nil {
		return nil
	}
	return f.pic
}

// retain keeps the frame's memory until one more release.
func (d *Decoder) retain(f *decoded) {
	d.pools.mu.Lock()
	f.users++
	d.pools.mu.Unlock()
}

func (d *Decoder) release(f *decoded) {
	d.pools.mu.Lock()
	f.users--
	unused := f.users == 0
	d.pools.mu.Unlock()
	if unused {
		d.recycle(f.pic)
	}
}

// setRef puts f into reference slot i.
func (d *Decoder) setRef(i int, f *decoded) {
	if f != nil {
		d.retain(f)
	}
	old := d.refs[i]
	d.refs[i] = f
	if old != nil {
		d.release(old)
	}
}
