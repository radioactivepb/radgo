package av1

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// pools keeps memory that frames need again and again.
type pools struct {
	mu        sync.Mutex
	frames    []*frameState
	tiles     []*tileState
	rows      []*sbRow
	scratches []*filterScratch
	pictures  []*picture
	outputs   [][]uint16 // of released frames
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

func (d *Decoder) getTile(f *frameState) *tileState {
	t := take(&d.pools, &d.pools.tiles)
	t.frameState = f
	if t.pred == nil {
		t.pred = new(interPredState)
	}
	return t
}

func (d *Decoder) putTile(t *tileState) {
	t.frameState, t.in, t.out, t.sd.data = nil, nil, nil, nil
	give(&d.pools, &d.pools.tiles, t)
}

func (d *Decoder) getRow() *sbRow  { return take(&d.pools, &d.pools.rows) }
func (d *Decoder) putRow(r *sbRow) { give(&d.pools, &d.pools.rows, r) }

func (d *Decoder) getScratch() *filterScratch  { return take(&d.pools, &d.pools.scratches) }
func (d *Decoder) putScratch(s *filterScratch) { give(&d.pools, &d.pools.scratches, s) }

// picture is a set of planes. Planes are padded so that whole superblocks
// fit; w and h give the visible size of each plane.
type picture struct {
	planes   [3]planeBuf
	nplanes  int
	bitDepth int
	subX     int
	subY     int
}

type planeBuf struct {
	pix    []uint16
	stride int
	w, h   int // valid area
}

// newPicture returns a picture of a sequence whose samples are not set.
func (d *Decoder) newPicture(s *SequenceHeader, w, h, padW, padH int) *picture {
	pic := &picture{nplanes: s.numPlanes, bitDepth: s.BitDepth, subX: s.SubsamplingX, subY: s.SubsamplingY}
	for i := 0; i < pic.nplanes; i++ {
		sx, sy := 0, 0
		if i > 0 {
			sx, sy = pic.subX, pic.subY
		}
		pw := (padW + sx) >> sx
		pic.planes[i] = planeBuf{
			stride: pw,
			w:      (w + sx) >> sx,
			h:      (h + sy) >> sy,
		}
	}
	return d.withSamples(pic, padH)
}

// withSamples gives the planes of p memory, from a picture that is not used
// any more if there is one that fits.
func (d *Decoder) withSamples(p *picture, padH int) *picture {
	var size [3]int
	for i := 0; i < p.nplanes; i++ {
		sy := 0
		if i > 0 {
			sy = p.subY
		}
		size[i] = p.planes[i].stride * ((padH + sy) >> sy)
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
	d.pools.mu.Unlock()
	for i := 0; i < p.nplanes; i++ {
		if old != nil {
			p.planes[i].pix = old.planes[i].pix
		} else {
			p.planes[i].pix = make([]uint16, size[i]+codec.ReadMargin)[:size[i]]
		}
	}
	return p
}

// recycle takes back a picture that nothing uses any more.
func (d *Decoder) recycle(p *picture) {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if p != nil && len(d.pools.pictures) < maxPictures {
		d.pools.pictures = append(d.pools.pictures, p)
	}
}

// maxPictures bounds the pictures that are kept for later frames.
const maxPictures = 8

// decoded is a frame that may still be in work: a reference frame of later
// ones, or one to output.
type decoded struct {
	done     chan struct{} // closed when no one works on it any more
	pic      *picture      // with superres only when it is final
	job      *codec.Job
	bands    codec.Progress // that are final, see waitRow
	lastBand int            // what bands is at the end
	err      any            // what decoding failed with
	users    int            // see retain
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

// setRef puts s into reference frame slot i.
func (d *Decoder) setRef(i int, s refSlot) {
	if s.frame != nil {
		d.retain(s.frame)
	}
	old := d.ref[i].frame
	d.ref[i] = s
	if old != nil {
		d.release(old)
	}
}
