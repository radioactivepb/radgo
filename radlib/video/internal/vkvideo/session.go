//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

const (
	maxSlots = hwpic.MaxSlots // H.264 with 16 references
	// maxFlying is how many frames the card has at once. A decoder with
	// several units, or a copy on another queue, needs more than two to be
	// busy all the time, and each one takes the memory of a frame.
	maxFlying = 4
)

// texture is a layer of an image that holds a picture.
type texture struct {
	image, view uint64
	layer       uint32
	layout      uint32      // that it has after what was submitted so far
	coded       image.Point // the size of the picture in it
}

// session is a video session with its images.
type session struct {
	stream
	caps    capabilities
	handle  uint64
	extent  image.Point // of the images
	slots   []texture
	active  [maxSlots]bool
	outputs []texture         // of the decodes that don't show the slot itself
	next    int               // the output to use next
	fresh   bool              // the card has to be told to reset it
	keep    bool              // its pictures can stay on the card
	queries uint64            // two for each job, or 0
	streams [maxFlying]buffer // the bitstream of each job

	params    uint64
	paramsKey any

	// Where the planes are in pixels.
	stride, chromaAt, size int

	owns []dead // all but the parameters
}

// covers reports whether pictures of v can be decoded with s.
func (s *session) covers(v *stream) bool {
	a, b := s.stream, *v
	if !b.grows && a.size != b.size || a.size.X < b.size.X || a.size.Y < b.size.Y || a.slots < b.slots || a.refs < b.refs {
		return false
	}
	a.size, a.slots, a.refs, a.level = b.size, b.slots, b.refs, b.level
	return a == b
}

// sessionExtent sets only the session ceiling, not the coded picture or
// the images. NVIDIA 620.85.02 advertises 48 x 16 for H.264 but rejects
// the first picture at EndCommandBuffer with INVALID_VIDEO_STD_PARAMETERS
// if either limit is 128 or less. Nine macroblocks per axis works (#799).
func sessionExtent(driver, op uint32, size, limit image.Point) extent2D {
	if driver == driverNVIDIA && op == opH264 {
		size.X = max(size.X, min(144, limit.X))
		size.Y = max(size.Y, min(144, limit.Y))
	}
	return extent2D{uint32(size.X), uint32(size.Y)}
}

// imageExtent includes storage padding, never part of the picture.
func imageExtent(driver uint32, v *stream, granularity image.Point) image.Point {
	round := func(x, to int) int { return (x + to - 1) / to * to }
	extent := image.Pt(round(v.size.X, granularity.X), round(v.size.Y, granularity.Y))
	// RADV 26.3.2 advertises 16-pixel granularity but gives
	// wrong inter frames for 144-wide P010 VP9 images (#801). Pad the
	// allocation to a whole superblock, keeping the coded size intact.
	if driver == driverRADV && v.op == opVP9 && v.bits == 10 {
		extent.X = round(extent.X, 64)
	}
	return extent
}

// newSession makes a session for v in place of the one there is.
func (d *Decoder) newSession(v *stream) error {
	if limit := d.o.MaxPixels; limit > 0 && int64(v.size.X)*int64(v.size.Y) > int64(limit) {
		return fmt.Errorf("%w: %d x %d", ErrTooLarge, v.size.X, v.size.Y)
	}
	d.endSession()
	// A stream may change its size with every picture. The old session goes
	// first then, or the card would have to hold many.
	if err := d.wait(d.jobs); err != nil {
		return err
	}
	caps, err := d.capabilities(d.gpu, v)
	if err != nil {
		return err
	}
	b := d.b
	b.Reset()
	d.bury()
	s := &session{stream: *v, caps: caps, fresh: true}
	defer func() {
		if d.s != s { // it failed
			d.kill(s)
		}
	}()
	round := func(x, to int) int { return (x + to - 1) / to * to }
	s.extent = imageExtent(d.gpu.driver, v, caps.granularity)
	sample := 1
	if v.bits > 8 {
		sample = 2
	}
	// Cards copy fastest to rows at multiples of 256 bytes.
	s.stride = round(s.extent.X*sample, 256)
	s.chromaAt = s.stride * s.extent.Y
	s.size = s.chromaAt + s.stride*((s.extent.Y+1)/2)

	slots := min(max(v.slots, 1), caps.slots)
	cp, c := chelper.New[videoSessionCreateInfo](b)
	xp, x := chelper.New[extensionProperties](b)
	*x = caps.stdVersion
	*c = videoSessionCreateInfo{
		SType: 1000023005, QueueFamilyIndex: uint32(d.gpu.decode), PVideoProfile: v.writeProfile(b, caps.grain),
		PictureFormat: caps.picture.format, MaxCodedExtent: sessionExtent(d.gpu.driver, v.op, v.size, caps.max),
		ReferencePictureFormat: caps.reference.format, MaxDpbSlots: uint32(slots),
		MaxActiveReferencePictures: uint32(min(v.refs, caps.refs)), PStdHeaderVersion: xp,
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateVideoSessionKHR, d.dev, uint64(cp), 0, uint64(hp)).Check()
	if err := d.run(0); err != nil {
		return err
	}
	s.handle = *h
	s.owns = append(s.owns, dead{session: *h})
	if err := d.bindSession(s); err != nil {
		return err
	}

	usage := uint32(usageDecodeDPB)
	if caps.coincide {
		usage |= usageDecodeDst | usageTransferSrc
	}
	if s.slots, err = d.newTextures(s, caps.reference, usage, slots, !caps.separate); err != nil {
		return err
	}
	if !caps.coincide || caps.grain {
		// One for each job, and one so that none is used before it is free.
		if s.outputs, err = d.newTextures(s, caps.picture, usageDecodeDst|usageTransferSrc, maxFlying+1, false); err != nil {
			return err
		}
	}
	if d.gpu.status {
		qp, q := chelper.New[queryPoolCreateInfo](b)
		*q = queryPoolCreateInfo{SType: 11, PNext: v.writeProfile(b, caps.grain), QueryType: queryStatus, QueryCount: 2 * maxFlying}
		hp, h := chelper.New[uint64](b)
		b.Call(d.dv.CreateQueryPool, d.dev, uint64(qp), 0, uint64(hp)).Check()
		if err := d.run(0); err != nil {
			return err
		}
		s.queries = *h
		s.owns = append(s.owns, dead{queries: *h})
	}
	if s.keep, err = d.canKeep(s); err != nil {
		return err
	}
	d.s = s
	return nil
}

// bindSession gives the session its memory.
func (d *Decoder) bindSession(s *session) error {
	const most = 64
	b := d.b
	np, n := chelper.New[uint32](b)
	*n = most
	rp, needs := chelper.Slice[videoSessionMemoryRequirements](b, most)
	for i := range needs {
		needs[i] = videoSessionMemoryRequirements{SType: 1000023003}
	}
	b.Call(d.dv.GetVideoSessionMemoryRequirementsKHR, d.dev, s.handle, uint64(np), uint64(rp)).Check()
	if err := d.run(0); err != nil {
		return err
	}
	count, err := chelper.Count(n, most)
	if err != nil || count == 0 {
		return err
	}
	bp, binds := chelper.Slice[bindVideoSessionMemoryInfo](b, count)
	for i := range binds {
		r := needs[i].MemoryRequirements
		m, err := d.allocate(r, 0, memoryDeviceLocal)
		s.owns = append(s.owns, dead{memory: m})
		if err != nil {
			return err
		}
		binds[i] = bindVideoSessionMemoryInfo{SType: 1000023004, MemoryBindIndex: needs[i].MemoryBindIndex, Memory: m, MemorySize: r.Size}
	}
	b.Call(d.dv.BindVideoSessionMemoryKHR, d.dev, s.handle, uint64(len(binds)), uint64(bp)).Check()
	return d.run(0)
}

// newTextures makes n textures, as layers of one image or each with its own.
func (d *Decoder) newTextures(s *session, f imageFormat, usage uint32, n int, layers bool) ([]texture, error) {
	b := d.b
	each, view := 1, uint32(viewType2D)
	if layers {
		each, view = n, viewType2DArray
	}
	fp, families := chelper.Slice[uint32](b, 2)
	families[0], families[1] = uint32(d.gpu.decode), uint32(d.copier)
	var out []texture
	for len(out) < n {
		cp, c := chelper.New[imageCreateInfo](b)
		*c = imageCreateInfo{
			SType: 14, PNext: s.writeProfileList(b, s.caps.grain), Flags: f.flags, ImageType: imageType2D, Format: f.format,
			Extent: extent3D{uint32(s.extent.X), uint32(s.extent.Y), 1}, MipLevels: 1, ArrayLayers: uint32(each), Samples: 1,
			Tiling: f.tiling, Usage: usage,
		}
		if d.copier != d.gpu.decode && usage&usageTransferSrc != 0 {
			c.SharingMode, c.QueueFamilyIndexCount, c.PQueueFamilyIndices = sharingConcurrent, 2, fp
		}
		ip, img := chelper.New[uint64](b)
		b.Call(d.dv.CreateImage, d.dev, uint64(cp), 0, uint64(ip)).Check()
		rp, r := chelper.New[memoryRequirements](b)
		b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, ip)
		if err := d.run(0); err != nil {
			return nil, err
		}
		m, err := d.allocate(*r, 0, memoryDeviceLocal)
		own := dead{image: *img, memory: m}
		if err == nil {
			b.Call(d.dv.BindImageMemory, d.dev, own.image, m, 0).Check()
			vp, v := chelper.New[imageViewCreateInfo](b)
			*v = imageViewCreateInfo{
				SType: 15, Image: own.image, ViewType: view, Format: f.format,
				SubresourceRange: imageSubresourceRange{AspectMask: aspectColor, LevelCount: 1, LayerCount: uint32(each)},
			}
			hp, h := chelper.New[uint64](b)
			b.Call(d.dv.CreateImageView, d.dev, uint64(vp), 0, uint64(hp)).Check()
			err = d.run(0)
			own.view = *h
		}
		s.owns = append(s.owns, own)
		if err != nil {
			return nil, err
		}
		for i := range each {
			out = append(out, texture{image: own.image, view: own.view, layer: uint32(i)})
		}
	}
	return out, nil
}

// endSession gives up the session. The jobs that are on their way still use
// it.
func (d *Decoder) endSession() {
	if d.s != nil {
		d.kill(d.s)
		d.s = nil
	}
}

func (d *Decoder) kill(s *session) {
	if s.params != 0 {
		d.dying = append(d.dying, dead{params: s.params, job: d.jobs})
	}
	for _, f := range s.streams {
		d.dying = append(d.dying, dead{buffer: f.handle, memory: f.memory, job: d.jobs})
	}
	// What was made last goes first.
	for i := len(s.owns) - 1; i >= 0; i-- {
		x := s.owns[i]
		x.job = d.jobs
		d.dying = append(d.dying, x)
	}
}

// setParams makes the parameter sets of p those of the session.
func (d *Decoder) setParams(p *picture) error {
	s, b := d.s, d.b
	if p.makeParams == nil || s.params != 0 && s.paramsKey == p.params { // VP9 has none
		return nil
	}
	cp, c := chelper.New[videoSessionParametersCreateInfo](b)
	*c = videoSessionParametersCreateInfo{SType: 1000023006, PNext: p.makeParams(b), VideoSession: s.handle}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateVideoSessionParametersKHR, d.dev, uint64(cp), 0, uint64(hp)).Check()
	if err := d.run(0); err != nil {
		var c *chelper.CallError
		if errors.As(err, &c) && c.Result == errorStdParameters {
			return fmt.Errorf("%w: the driver refuses the stream's parameter sets", ErrUnsupported)
		}
		return err
	}
	if s.params != 0 {
		d.dying = append(d.dying, dead{params: s.params, job: d.jobs})
	}
	s.params, s.paramsKey = *h, p.params
	return nil
}
