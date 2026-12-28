//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
)

// capabilities is what a driver can do for a stream.
type capabilities struct {
	offsetAlign, sizeAlign int         // of a picture in the bitstream buffer
	granularity            image.Point // to which images are rounded up
	min, max               image.Point
	slots, refs            int
	separate               bool // each slot can have an image of its own
	coincide, distinct     bool
	grain                  bool // the driver adds AV1's film grain
	stdVersion             extensionProperties

	picture, reference imageFormat // for the output and for the slots
}

// imageFormat is how images have to be made.
type imageFormat struct {
	format, flags, tiling uint32
}

// profile writes the video profile of a stream.
func (s *stream) writeProfile(b *chelper.Batch, grain bool) ptr {
	p, v := chelper.New[videoProfileInfo](b)
	*v = videoProfileInfo{
		SType: 1000023000, VideoCodecOperation: s.op, ChromaSubsampling: s.chroma,
		LumaBitDepth: depthFlag(s.bits),
	}
	if s.chroma != chroma400 {
		v.ChromaBitDepth = v.LumaBitDepth
	}
	// Mesa takes the usage as a hint to spend more power, so only the truth
	// goes here: the default.
	switch s.op {
	case opH264:
		np, n := chelper.New[videoDecodeH264ProfileInfo](b)
		*n = videoDecodeH264ProfileInfo{SType: 1000040003, StdProfileIdc: s.profile}
		if s.interlaced {
			n.PictureLayout = layoutInterleaved
		}
		v.PNext = np
	case opH265:
		np, n := chelper.New[videoDecodeH265ProfileInfo](b)
		*n = videoDecodeH265ProfileInfo{SType: 1000187003, StdProfileIdc: s.profile}
		v.PNext = np
	case opAV1:
		np, n := chelper.New[videoDecodeAV1ProfileInfo](b)
		*n = videoDecodeAV1ProfileInfo{SType: 1000512003, StdProfile: s.profile}
		if grain {
			n.FilmGrainSupport = 1
		}
		v.PNext = np
	case opVP9:
		np, n := chelper.New[videoDecodeVP9ProfileInfo](b)
		*n = videoDecodeVP9ProfileInfo{SType: 1000514003, StdProfile: s.profile}
		v.PNext = np
	}
	return p
}

func (s *stream) writeProfileList(b *chelper.Batch, grain bool) ptr {
	p, v := chelper.New[videoProfileListInfo](b)
	*v = videoProfileListInfo{SType: 1000023013, ProfileCount: 1, PProfiles: s.writeProfile(b, grain)}
	return p
}

func depthFlag(bits uint32) uint32 { return 1 << (bits - 8) }

func (s *stream) String() string {
	chroma := map[uint32]string{chroma400: "monochrome", chroma420: "4:2:0", chroma422: "4:2:2", chroma444: "4:4:4"}[s.chroma]
	t := fmt.Sprintf("%s profile %d, %s with %d bits", codecName(s.op), s.profile, chroma, s.bits)
	if s.interlaced {
		t += ", interlaced"
	}
	return t
}

// capabilities asks the driver about s. An error that wraps ErrUnsupported is
// about the stream, any other about the driver.
func (d *Decoder) capabilities(g *gpu, s *stream) (capabilities, error) {
	var none capabilities
	unsupported := func(format string, args ...any) (capabilities, error) {
		return none, fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
	}
	if s.chroma != chroma420 && s.chroma != chroma400 || s.bits != 8 && s.bits != 10 {
		return unsupported("%v", s) // video.Frame has no layout for what drivers give out
	}
	c, err := d.query(g, s, s.grain)
	if err != nil && s.grain && errors.Is(err, ErrUnsupported) {
		c, err = d.query(g, s, false) // the picture without its grain is better than none
	}
	if err != nil {
		return none, err
	}
	switch {
	case s.size.X > c.max.X || s.size.Y > c.max.Y:
		return unsupported("%d x %d, the driver decodes up to %d x %d", s.size.X, s.size.Y, c.max.X, c.max.Y)
	case s.size.X < c.min.X || s.size.Y < c.min.Y:
		return unsupported("%d x %d, the driver decodes from %d x %d", s.size.X, s.size.Y, c.min.X, c.min.Y)
	case !c.coincide && !c.distinct:
		return none, errors.New("the driver says of no way how it decodes")
	}
	return c, nil
}

func (d *Decoder) query(g *gpu, s *stream, grain bool) (capabilities, error) {
	var none capabilities
	b := d.b
	b.Reset()
	cp, caps := chelper.New[videoCapabilities](b)
	dp, decode := chelper.New[videoDecodeCapabilities](b)
	*caps = videoCapabilities{SType: 1000023001, PNext: dp}
	*decode = videoDecodeCapabilities{SType: 1000024001}
	switch s.op {
	case opH264:
		p, v := chelper.New[videoDecodeH264Capabilities](b)
		*v, decode.PNext = videoDecodeH264Capabilities{SType: 1000040000}, p
	case opH265:
		p, v := chelper.New[videoDecodeH265Capabilities](b)
		*v, decode.PNext = videoDecodeH265Capabilities{SType: 1000187000}, p
	case opAV1:
		p, v := chelper.New[videoDecodeAV1Capabilities](b)
		*v, decode.PNext = videoDecodeAV1Capabilities{SType: 1000512000}, p
	case opVP9:
		p, v := chelper.New[videoDecodeVP9Capabilities](b)
		*v, decode.PNext = videoDecodeVP9Capabilities{SType: 1000514001}, p
	}
	b.Call(d.vk.GetPhysicalDeviceVideoCapabilitiesKHR, g.phys, uint64(s.writeProfile(b, grain)), uint64(cp)).Check()
	if err := d.run(0); err != nil {
		return none, d.refused(err, s)
	}
	c := capabilities{
		offsetAlign: int(min(max(caps.MinBitstreamBufferOffsetAlignment, 1), 1<<20)),
		sizeAlign:   int(min(max(caps.MinBitstreamBufferSizeAlignment, 1), 1<<20)),
		granularity: point(caps.PictureAccessGranularity), min: point(caps.MinCodedExtent), max: point(caps.MaxCodedExtent),
		slots: int(min(caps.MaxDpbSlots, maxSlots)), refs: int(min(caps.MaxActiveReferencePictures, 2*maxSlots)),
		separate: caps.Flags&capSeparateImages != 0,
		coincide: decode.Flags&capCoincide != 0, distinct: decode.Flags&capDistinct != 0,
		grain: grain, stdVersion: caps.StdHeaderVersion,
	}
	c.granularity = image.Pt(max(c.granularity.X, 2), max(c.granularity.Y, 2)) // chroma is half as large
	// Which images there are depends on how the driver decodes. With both
	// ways, the pictures that are referred to are shown themselves: that
	// takes less of the card's memory and time. Film grain, and a copy on
	// another queue, which would hold up the next picture, need the other.
	if c.distinct && (!c.coincide || grain || d.o.Distinct || d.copies(g) != g.decode) {
		c.coincide = false
	} else {
		c.distinct = false
	}
	usage := uint32(usageDecodeDPB)
	if c.coincide {
		usage |= usageDecodeDst | usageTransferSrc
	}
	var err error
	if c.reference, err = d.imageFormat(g, s, grain, usage); err != nil {
		return none, err
	}
	c.picture = c.reference
	if !c.coincide || grain {
		if c.picture, err = d.imageFormat(g, s, grain, usageDecodeDst|usageTransferSrc); err != nil {
			return none, err
		}
	}
	return c, nil
}

// copies returns the queue family that copies the pictures out.
func (d *Decoder) copies(g *gpu) int {
	if g.copies && (!d.o.CopyQueue || g.copier < 0) {
		return g.decode
	}
	return g.copier
}

func point(e extent2D) image.Point {
	return image.Pt(int(min(e.Width, 1<<16)), int(min(e.Height, 1<<16)))
}

// refused turns what a driver answers to a question about a profile into an
// error about the stream.
func (d *Decoder) refused(err error, s *stream) error {
	var c *chelper.CallError
	if errors.As(err, &c) {
		switch c.Result {
		case errorLayout, errorOperation, errorFormat, errorCodec:
			return fmt.Errorf("%w: the card doesn't decode %v", ErrUnsupported, s)
		}
	}
	return err
}

// imageFormat returns the format for images of a usage, one that video.Frame
// has too.
func (d *Decoder) imageFormat(g *gpu, s *stream, grain bool, usage uint32) (imageFormat, error) {
	const most = 32
	b := d.b
	b.Reset()
	ip, info := chelper.New[physicalDeviceVideoFormatInfo](b)
	*info = physicalDeviceVideoFormatInfo{SType: 1000023014, PNext: s.writeProfileList(b, grain), ImageUsage: usage}
	np, n := chelper.New[uint32](b)
	*n = most
	fp, formats := chelper.Slice[videoFormatProperties](b, most)
	for i := range formats {
		formats[i] = videoFormatProperties{SType: 1000023015}
	}
	b.Call(d.vk.GetPhysicalDeviceVideoFormatPropertiesKHR, g.phys, uint64(ip), uint64(np), uint64(fp)).Check()
	if err := d.run(0); err != nil {
		return imageFormat{}, d.refused(err, s)
	}
	count, err := chelper.Count(n, most)
	if err != nil {
		return imageFormat{}, err
	}
	want := uint32(formatNV12)
	if s.bits == 10 {
		want = formatP010
	}
	for i := range count {
		f := formats[i]
		if f.Format == want && f.ImageUsageFlags&usage == usage && f.ImageType == imageType2D {
			return imageFormat{f.Format, f.ImageCreateFlags, f.ImageTiling}, nil
		}
	}
	return imageFormat{}, fmt.Errorf("%w: the driver has no fitting image format for %v", ErrUnsupported, s)
}
