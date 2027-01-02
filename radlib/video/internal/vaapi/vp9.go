//go:build linux && (amd64 || arm64)

package vaapi

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
	"git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// vp9Codec tells VA-API what package vp9 finds in a stream.
type vp9Codec struct {
	hwpic.VP9Steps[picture]
	color media.ColorInfo // of the track, for streams that don't say
	guess stream          // from the file
	most  hwpic.Largest
}

func newVP9(t media.Track) codec {
	c := &vp9Codec{color: t.Color, most: hwpic.Largest{Track: image.Pt(t.Width, t.Height)}}
	c.guess = vp9Stream(0, 8, 1, 1, image.Point{})
	// An MP4 file says in its vpcC box what the stream is; else the packets
	// tell.
	if p := t.CodecPrivate; len(p) >= 12 && p[0] == 1 && p[4] <= 3 {
		sub := uint8(0) // 4:4:4, or 4:2:2
		if p[6]>>1&7 <= 1 {
			sub = 1
		}
		c.guess = vp9Stream(p[4], p[6]>>4, sub, sub, image.Pt(t.Width, t.Height))
	}
	return c
}

func vp9Stream(profile, bits, subX, subY uint8, size image.Point) stream {
	v := stream{bits: int(bits), size: size, slots: vp9.NumSlots, grows: true}
	switch {
	case subX != 1 || subY != 1:
	case profile == 0 && bits == 8:
		v.profiles = [3]uint32{profileVP9Profile0}
	case profile == 2 && bits == 10:
		v.profiles = [3]uint32{profileVP9Profile2}
	}
	return v
}

func (c *vp9Codec) stream() (stream, bool) { return c.guess, false }

func (c *vp9Codec) drain() []step {
	c.Reset()
	return nil
}

func (c *vp9Codec) reset() { c.Reset() }

func (c *vp9Codec) next(p media.Packet) ([]step, error) {
	steps, err := c.Next(p, c.most.See, c.picture)
	return steps, wrong(err, vp9.ErrUnsupported)
}

func (c *vp9Codec) picture(p *vp9.Picture, frame uint64, data []byte) *picture {
	k := &p.Header.Color
	v := &picture{
		stream: vp9Stream(p.Header.Profile, k.BitDepth, k.SubsamplingX, k.SubsamplingY, c.most.Size), look: hwpic.VP9(p, c.color), frame: frame,
		slot: p.Slot, write: func(w *writer) { vp9Write(w, p, data[p.Offset:][:p.Size]) },
	}
	for _, slot := range p.RefSlots {
		if slot >= 0 {
			v.refs = append(v.refs, reference{slot: slot})
		}
	}
	return v
}

// vp9Write writes the buffers of a picture.
func vp9Write(w *writer, p *vp9.Picture, data []byte) {
	h := &p.Header
	v := param[decPictureParameterBufferVP9](w, bufferPictureParameter)
	v.FrameWidth, v.FrameHeight = uint16(p.Width), uint16(p.Height)
	for i, r := range p.Refs {
		if v.ReferenceFrames[i] = invalidID; r.Slot >= 0 {
			v.ReferenceFrames[i] = w.surface(r.Slot)
		}
	}
	s := &h.Segmentation
	b := new(bits).flag(h.Color.SubsamplingX != 0, h.Color.SubsamplingY != 0, h.FrameType != vp9.KeyFrame, h.ShowFrame, h.ErrorResilientMode,
		h.IntraOnly, h.AllowHighPrecisionMV).num(uint32(h.InterpolationFilter), 3).flag(h.FrameParallelDecodingMode).num(uint32(h.ResetFrameContext), 2).
		flag(h.RefreshFrameContext).num(uint32(h.FrameContextIdx), 2).flag(s.Enabled, s.TemporalUpdate, s.UpdateMap)
	for i, idx := range h.RefFrameIdx {
		b.num(uint32(idx), 3).flag(h.RefFrameSignBias>>(i+1)&1 != 0)
	}
	v.PicFields = b.flag(h.Lossless).v
	v.FilterLevel, v.SharpnessLevel = h.LoopFilter.Level, h.LoopFilter.Sharpness
	v.Log2TileRows, v.Log2TileColumns = h.TileRowsLog2, h.TileColsLog2
	v.FrameHeaderLengthInBytes, v.FirstPartitionSize = uint8(h.UncompressedSize), uint16(h.CompressedSize)
	v.MbSegmentTreeProbs, v.SegmentPredProbs = s.TreeProbs, s.PredProbs
	v.Profile, v.BitDepth = h.Profile, h.Color.BitDepth

	t := slice[sliceParameterBufferVP9](w, data)
	t.SliceDataSize = uint32(len(data))
	steps, levels := h.Quantizers(), h.Levels()
	for i := range t.SegParam {
		g := &t.SegParam[i]
		if s.Enabled {
			const reference, skip = 2, 3 // the features
			on := s.FeatureEnabled[i]
			g.SegmentFlags = uint16(new(bits).flag(on>>reference&1 != 0).num(uint32(s.FeatureData[i][reference]), 2).flag(on>>skip&1 != 0).v)
		}
		g.FilterLevel = levels[i]
		g.LumaDcQuantScale, g.LumaAcQuantScale = int16(steps[i][0][0]), int16(steps[i][0][1])
		g.ChromaDcQuantScale, g.ChromaAcQuantScale = int16(steps[i][1][0]), int16(steps[i][1][1])
	}
}
