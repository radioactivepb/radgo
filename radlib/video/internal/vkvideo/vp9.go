//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// vp9Codec tells Vulkan what package vp9 finds in a stream.
type vp9Codec struct {
	d      vp9.Decoder
	color  media.ColorInfo // of the track, for streams that don't say
	track  image.Point     // the size that the file promises
	most   image.Point     // the largest size so far
	frames slotFrames
}

// vp9Probe recognizes the 4:2:0 profiles in an MP4 vpcC FullBox.
// When the record is absent or ambiguous, wait for the bitstream.
func vp9Probe(t media.Track) *stream {
	p := t.CodecPrivate
	if len(p) < 12 || p[0] != 1 || (p[6]>>1)&7 > 1 || t.Width <= 0 || t.Height <= 0 {
		return nil
	}
	profile, bits := uint32(p[4]), uint32(p[6]>>4)
	if !(profile == 0 && bits == 8 || profile == 2 && bits == 10) {
		return nil
	}
	return &stream{op: opVP9, profile: profile, bits: bits, chroma: chroma420, size: image.Pt(t.Width, t.Height)}
}

func newVP9(t media.Track) codec {
	return &vp9Codec{color: t.Color, track: image.Pt(t.Width, t.Height)}
}

func (c *vp9Codec) stream() (stream, bool) { return stream{}, false }

func (c *vp9Codec) drain() []step {
	c.reset()
	return nil
}

func (c *vp9Codec) reset() {
	c.d.Reset()
	c.frames.clear()
}

func (c *vp9Codec) next(p media.Packet) ([]step, error) {
	pics, err := c.d.Decode(p.Data)
	last := -1
	for i := range pics {
		v := &pics[i]
		if v.Show {
			last = i
		}
		// Pictures may grow without a key frame, and all is lost if the
		// session has to be made anew then. So it is made at once for the
		// size that the file promises and for that to show the picture at,
		// if these make sense.
		size := image.Pt(v.Width, v.Height)
		c.grow(size)
		for _, p := range []image.Point{c.track, {v.RenderWidth, v.RenderHeight}} {
			if p.X > 0 && p.Y > 0 && p.X <= min(4*size.X, 8192) && p.Y <= min(4*size.Y, 8192) {
				c.grow(p)
			}
		}
	}
	var steps []step
	for i := range pics {
		v := &pics[i]
		var pic *picture
		if v.Slot >= 0 {
			frame, gone := c.frames.put(v.Slot)
			steps = append(steps, step{events: gone})
			pic = c.picture(v, frame, p.Data)
		}
		steps = append(steps, step{pic: pic, events: c.frames.after(v.ShownSlot, i == last, v.Free, p)})
	}
	return steps, wrong(err, vp9.ErrUnsupported)
}

func (c *vp9Codec) grow(p image.Point) { c.most = image.Pt(max(c.most.X, p.X), max(c.most.Y, p.Y)) }

func (c *vp9Codec) picture(p *vp9.Picture, frame uint64, data []byte) *picture {
	h := &p.Header
	v := &picture{
		stream: stream{
			op: opVP9, profile: uint32(h.Profile), chroma: chromaFlag(false, h.Color.SubsamplingX, h.Color.SubsamplingY), bits: uint32(h.Color.BitDepth),
			size: c.most, slots: vp9.NumSlots, refs: len(p.RefSlots), grows: true,
		},
		coded: image.Pt(p.Width, p.Height), look: c.look(p), frame: frame, slot: p.Slot, ref: h.RefreshFrameFlags != 0,
		data: [][]byte{data[p.Offset:][:p.Size]},
	}
	v.info = func(b *chelper.Batch, _ []uint32, _ func(int) bool) ptr {
		sp, s := chelper.New[stdDecodeVP9PictureInfo](b)
		*s = vp9PictureInfo(b, h)
		ip, i := chelper.New[videoDecodeVP9PictureInfo](b)
		*i = videoDecodeVP9PictureInfo{
			SType: 1000514002, PStdPictureInfo: sp,
			CompressedHeaderOffset: uint32(p.CompressedHeaderOffset - p.Offset), TilesOffset: uint32(p.TilesOffset - p.Offset),
		}
		for k, slot := range p.RefSlots {
			i.ReferenceNameSlotIndices[k] = int32(slot)
		}
		return ip
	}
	v.setup = func(*chelper.Batch) ptr { return 0 } // VP9 has nothing to say there
	v.refs = namedSlots(p.RefSlots[:], func(int) func(*chelper.Batch) ptr { return v.setup })
	return v
}

func (c *vp9Codec) look(p *vp9.Picture) *look {
	l := &look{crop: image.Rect(0, 0, p.Width, p.Height), color: c.color}
	if p.RenderWidth != p.Width || p.RenderHeight != p.Height {
		l.render = image.Pt(p.RenderWidth, p.RenderHeight)
	}
	k := &p.Header.Color
	l.color.FullRange = k.ColorRange
	// The file knows more than the stream, if it says something.
	if l.color.Matrix == 0 || l.color.Matrix == 2 {
		if m := [8]int{0, 6, 1, 6, 7, 9, 0, 0}[k.ColorSpace&7]; m != 0 {
			l.color.Matrix = m
		}
	}
	return l
}

func vp9PictureInfo(b *chelper.Batch, h *vp9.Header) stdDecodeVP9PictureInfo {
	v := stdDecodeVP9PictureInfo{
		Flags: flags(h.ErrorResilientMode, h.IntraOnly, h.AllowHighPrecisionMV, h.RefreshFrameContext, h.FrameParallelDecodingMode,
			h.Segmentation.Enabled, h.ShowFrame, h.UsePrevFrameMVs),
		Profile: uint32(h.Profile), FrameType: uint32(h.FrameType), FrameContextIdx: h.FrameContextIdx, ResetFrameContext: h.ResetFrameContext,
		RefreshFrameFlags: h.RefreshFrameFlags, RefFrameSignBiasMask: h.RefFrameSignBias, InterpolationFilter: uint32(h.InterpolationFilter),
		BaseQIdx: h.Quantization.BaseQIdx, DeltaQYDc: h.Quantization.DeltaQYDc, DeltaQUvDc: h.Quantization.DeltaQUVDc, DeltaQUvAc: h.Quantization.DeltaQUVAc,
		TileColsLog2: h.TileColsLog2, TileRowsLog2: h.TileRowsLog2,
	}
	cp, c := chelper.New[stdVP9ColorConfig](b)
	*c = stdVP9ColorConfig{
		Flags: flags(h.Color.ColorRange), BitDepth: h.Color.BitDepth, SubsamplingX: h.Color.SubsamplingX, SubsamplingY: h.Color.SubsamplingY,
		ColorSpace: uint32(h.Color.ColorSpace),
	}
	lp, l := chelper.New[stdVP9LoopFilter](b)
	*l = stdVP9LoopFilter{
		Flags: flags(h.LoopFilter.DeltaEnabled, h.LoopFilter.DeltaUpdate), LoopFilterLevel: h.LoopFilter.Level, LoopFilterSharpness: h.LoopFilter.Sharpness,
		UpdateRefDelta: h.LoopFilter.UpdateRefDelta, LoopFilterRefDeltas: h.LoopFilter.RefDeltas, UpdateModeDelta: h.LoopFilter.UpdateModeDelta,
		LoopFilterModeDeltas: h.LoopFilter.ModeDeltas,
	}
	sp, s := chelper.New[stdVP9Segmentation](b)
	*s = stdVP9Segmentation{
		Flags:                 flags(h.Segmentation.UpdateMap, h.Segmentation.TemporalUpdate, h.Segmentation.UpdateData, h.Segmentation.AbsOrDeltaUpdate),
		SegmentationTreeProbs: h.Segmentation.TreeProbs, SegmentationPredProb: h.Segmentation.PredProbs, FeatureEnabled: h.Segmentation.FeatureEnabled,
		FeatureData: h.Segmentation.FeatureData,
	}
	v.PColorConfig, v.PLoopFilter, v.PSegmentation = cp, lp, sp
	return v
}
