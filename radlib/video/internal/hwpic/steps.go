package hwpic

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
	"git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// Step is a picture to decode, or an event, in this order: the events are for
// after the picture. P is the decoder's own type for pictures.
type Step[P any] struct {
	Pic    *P // or nil
	Events []Event
}

// H264Steps turns what package h264 finds in packets into steps. Its errors are
// that package's. It and the other three number the frames from 1 on.
type H264Steps[P any] struct {
	D *h264.Decoder
}

// Next returns the steps of a packet. Those that come with an error are good.
func (c *H264Steps[P]) Next(p media.Packet, make func(*h264.Picture) *P) ([]Step[P], error) {
	pics, show, err := c.D.Decode(p.Data)
	var steps []Step[P]
	for i := range pics {
		steps = append(steps, Step[P]{Pic: make(&pics[i])})
	}
	return append(steps, h264Events[P](show)...), err
}

// Drain returns what is left at the end of the stream.
func (c *H264Steps[P]) Drain() []Step[P] { return h264Events[P](c.D.Drain()) }

// Reset forgets what came before a jump.
func (c *H264Steps[P]) Reset() { c.D.Reset() }

// H264Frame is the number of the frame that a picture belongs to.
func H264Frame(p *h264.Picture) uint64 { return p.Frame + 1 }

func h264Events[P any](show []h264.Output) []Step[P] {
	if len(show) == 0 {
		return nil
	}
	var s Step[P]
	for _, o := range show {
		s.Events = append(s.Events, Event{Frame: o.Frame + 1, Show: !o.Hidden, Last: true})
	}
	return []Step[P]{s}
}

// H265Steps is [H264Steps] for H.265. make is told the picture's frame number
// and the packet's data.
type H265Steps[P any] struct {
	D      *h265.Decoder
	frames SlotFrames
}

// Next returns the steps of a packet.
func (c *H265Steps[P]) Next(p media.Packet, make func(p *h265.Picture, frame uint64, data []byte) *P) ([]Step[P], error) {
	pics, err := c.D.Decode(p)
	var steps []Step[P]
	for i := range pics {
		v := &pics[i]
		before := c.show(v.Before)
		frame, gone := c.frames.Put(v.Slot)
		steps = append(steps, Step[P]{Events: append(before, gone...)}, Step[P]{Pic: make(v, frame, p.Data), Events: c.show(v.After)})
	}
	return steps, err
}

// Drain returns what is left at the end of the stream.
func (c *H265Steps[P]) Drain() []Step[P] {
	s := Step[P]{Events: c.show(c.D.Drain())}
	c.frames.Clear()
	return []Step[P]{s}
}

// Reset forgets what came before a jump.
func (c *H265Steps[P]) Reset() {
	c.D.Reset()
	c.frames.Clear()
}

func (c *H265Steps[P]) show(out []h265.Output) (e []Event) {
	for _, o := range out {
		e = append(e, Event{Frame: c.frames.In[o.Slot], Show: true})
	}
	return e
}

// VP9Steps is [H265Steps] for VP9. At the end there is never anything left.
type VP9Steps[P any] struct {
	D      vp9.Decoder
	frames SlotFrames
}

// Next returns the steps of a packet. look, if it isn't nil, sees all pictures
// of the packet before make does.
func (c *VP9Steps[P]) Next(p media.Packet, look func([]vp9.Picture), make func(p *vp9.Picture, frame uint64, data []byte) *P) ([]Step[P], error) {
	pics, err := c.D.Decode(p.Data)
	if look != nil {
		look(pics)
	}
	last := -1
	for i := range pics {
		if pics[i].Show {
			last = i
		}
	}
	var steps []Step[P]
	for i := range pics {
		v := &pics[i]
		var pic *P
		if v.Slot >= 0 {
			frame, gone := c.frames.Put(v.Slot)
			steps = append(steps, Step[P]{Events: gone})
			pic = make(v, frame, p.Data)
		}
		steps = append(steps, Step[P]{Pic: pic, Events: c.frames.After(v.ShownSlot, i == last, v.Free, p)})
	}
	return steps, err
}

// Reset forgets what came before a jump.
func (c *VP9Steps[P]) Reset() {
	c.D.Reset()
	c.frames.Clear()
}

// AV1Steps is [VP9Steps] for AV1.
type AV1Steps[P any] struct {
	D      av1hdr.Decoder
	frames SlotFrames
	most   image.Point // the largest size above the announced one
}

// Size returns the size to prepare for. Pictures may be larger than the sequence
// header says: SVT-AV1 rounds each size up to a multiple of 8 when it scales.
func (c *AV1Steps[P]) Size(p *av1hdr.Picture) image.Point {
	s := image.Pt(int(p.Sequence.MaxFrameWidthMinus1)+1, int(p.Sequence.MaxFrameHeightMinus1)+1)
	if p.Width > s.X || p.Height > s.Y {
		// All of it at once, or the decoder has to be made anew for each.
		c.most.X = max(c.most.X, (max(s.X, p.Width)+7)&^7)
		c.most.Y = max(c.most.Y, (max(s.Y, p.Height)+7)&^7)
	}
	return image.Pt(max(s.X, c.most.X), max(s.Y, c.most.Y))
}

// Next returns the steps of a packet.
func (c *AV1Steps[P]) Next(p media.Packet, make func(p *av1hdr.Picture, frame uint64, data []byte) *P) ([]Step[P], error) {
	pics, err := c.D.Decode(p.Data)
	last := -1
	for i := range pics {
		if pics[i].Show {
			last = i // of several layers, the best
		}
	}
	var steps []Step[P]
	for i := range pics {
		v := &pics[i]
		var pic *P
		if v.Slot >= 0 {
			frame, gone := c.frames.Put(v.Slot)
			steps = append(steps, Step[P]{Events: gone})
			pic = make(v, frame, p.Data)
		}
		steps = append(steps, Step[P]{Pic: pic, Events: c.frames.After(v.ShownSlot, i == last, v.Free, p)})
	}
	return steps, err
}

// Reset forgets what came before a jump.
func (c *AV1Steps[P]) Reset() {
	c.D.Reset()
	c.frames.Clear()
}

// Largest finds the size to prepare for in a stream of VP9. Pictures may grow
// without a key frame, and all is lost if the decoder has to be made anew then.
// So it is made at once for the size that the file promises and for that to show
// the picture at, if these make sense.
type Largest struct {
	Track image.Point // the size that the file promises
	Size  image.Point // the largest so far
}

// See takes note of the sizes of pictures.
func (l *Largest) See(pics []vp9.Picture) {
	for i := range pics {
		v := &pics[i]
		size := image.Pt(v.Width, v.Height)
		l.grow(size)
		for _, p := range []image.Point{l.Track, {v.RenderWidth, v.RenderHeight}} {
			if p.X > 0 && p.Y > 0 && p.X <= min(4*size.X, 8192) && p.Y <= min(4*size.Y, 8192) {
				l.grow(p)
			}
		}
	}
}

func (l *Largest) grow(p image.Point) { l.Size = image.Pt(max(l.Size.X, p.X), max(l.Size.Y, p.Y)) }
