package av1

import "sync"

// pools keeps memory that frames need again and again.
type pools struct {
	mu        sync.Mutex
	tiles     []*tileState
	rows      []*sbRow
	scratches []*filterScratch
	pictures  []*picture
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

func (d *Decoder) getTile() *tileState {
	t := take(&d.pools, &d.pools.tiles)
	t.frameState = d.cur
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
	refs     int // reference frame slots that hold it
}

type planeBuf struct {
	pix    []uint16
	stride int
	w, h   int // valid area
}

// newPicture returns a picture for the current sequence whose samples are
// not set.
func (d *Decoder) newPicture(w, h, padW, padH int) *picture {
	s := d.seq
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

func (d *Decoder) newPictureLike(p *picture) *picture {
	c := *p
	c.refs = 0
	return d.withSamples(&c, len(p.planes[0].pix)/p.planes[0].stride)
}

// readMargin is the number of samples that follow each plane in memory, as
// vector code may read past the last one that it needs.
const readMargin = 16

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
	free := d.pools.pictures
	d.pools.pictures = nil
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
	for i := 0; i < p.nplanes; i++ {
		if old != nil {
			p.planes[i].pix = old.planes[i].pix
		} else {
			p.planes[i].pix = make([]uint16, size[i]+readMargin)[:size[i]]
		}
	}
	return p
}

// recycle takes back a picture that no reference slot holds.
func (d *Decoder) recycle(p *picture) {
	if p != nil && p.refs == 0 && len(d.pools.pictures) < 4 {
		d.pools.pictures = append(d.pools.pictures, p)
	}
}

// setRef puts s into reference frame slot i.
func (d *Decoder) setRef(i int, s refSlot) {
	if s.frame != nil {
		s.frame.refs++
	}
	old := d.ref[i].frame
	d.ref[i] = s
	if old != nil {
		old.refs--
		d.recycle(old)
	}
}
