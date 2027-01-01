package decode

// The Direct3D 11 side of the Media Foundation decoder: the device that the
// decoder draws its pictures with, and reading them back.

import (
	"errors"
	"fmt"
	"unsafe"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radlib/video"
)

var (
	d3d11DLL          = win32.NewDLL("d3d11.dll")
	procCreateDevice  = d3d11DLL.Proc("D3D11CreateDevice")
	iidMultithread    = wincom.MustGUID("9b7e4e00-342c-4106-a19f-4f2704f689f0")
	iidVideoDevice    = wincom.MustGUID("10ec4d5b-975a-4689-b9e4-d0aac30fe333")
	profileH264       = wincom.MustGUID("1b81be68-a0c7-11d3-b984-00c04f2e73c5")
	profileHEVC       = wincom.MustGUID("5b11d51b-2f4c-4452-bcc3-09f2a1160cc0")
	profileHEVC10     = wincom.MustGUID("107af0e0-ef1a-4d19-aba8-67a163073d13")
	profileVP9        = wincom.MustGUID("463707f8-a1d0-4585-876d-83aa6d60b89e")
	profileVP910      = wincom.MustGUID("a4c749ef-6ecf-48aa-8448-50a7a1165ff7")
	profileAV1        = wincom.MustGUID("b8be4ccb-cf53-46ba-8d59-d6b8a6da5d2a")
	errNoVideoSupport = errors.New("no Direct3D 11 device with video support")
)

const (
	driverHardware     = 1 // D3D_DRIVER_TYPE_HARDWARE
	createBGRA         = 0x20
	createVideoSupport = 0x800
	formatNV12         = 103
	formatP010         = 104
	usageStaging       = 3
	cpuAccessRead      = 0x20000
	mapReadAccess      = 1
	mapDoNotWait       = 0x100000

	videoDeviceCheckFormat = 13
	videoDeviceConfigCount = 14
	multithreadProtect     = 5
	texture2DGetDesc       = 10
)

// textureDesc is D3D11_TEXTURE2D_DESC.
type textureDesc struct {
	width, height, mips, array, format, samples, quality, usage, bind, cpu, misc uint32
}

// mappedResource is D3D11_MAPPED_SUBRESOURCE.
type mappedResource struct {
	data            uintptr
	rowPitch, depth uint32
}

// mfCard is a Direct3D 11 device for video and the manager that hands it to a
// decoder. A nil one stands for none.
type mfCard struct {
	dev, ctx, manager uintptr
	id                [32]byte // as in vidframe.Shared
}

// mfOpenCard opens the card with the vidframe.Shared.Card on, or the one that
// Windows takes if on is nil.
func mfOpenCard(on *[32]byte) (*mfCard, error) {
	if err := procCreateDevice.Find(); err != nil {
		return nil, err
	}
	if err := procMFCreateDXGIManager.Find(); err != nil {
		return nil, err
	}
	levels := &[...]uint32{0xb100, 0xb000, 0xa100, 0xa000, 0x9300} // 11.1 down to 9.3
	out := new([2]uintptr)
	var r, adapter uintptr
	driver := uintptr(driverHardware)
	if on != nil {
		var err error
		if adapter, err = mfAdapter(*on); err != nil {
			return nil, err
		}
		defer wincom.Release(adapter)
		driver = 0 // D3D_DRIVER_TYPE_UNKNOWN: the adapter says it
	}
	for first := 0; first < 2; first++ { // a system without 11.1 refuses the list with it
		r, _, _ = procCreateDevice.Call(adapter, driver, 0, createBGRA|createVideoSupport,
			uintptr(unsafe.Pointer(&levels[first])), uintptr(len(levels)-first), 7,
			uintptr(unsafe.Pointer(&out[0])), 0, uintptr(unsafe.Pointer(&out[1])))
		if uint32(r) != 0x80070057 { // E_INVALIDARG
			break
		}
	}
	if err := mfResult("D3D11CreateDevice", r); err != nil || out[0] == 0 || out[1] == 0 {
		return nil, fmt.Errorf("%w: %w", errNoVideoSupport, err)
	}
	c := &mfCard{dev: out[0], ctx: out[1]}
	c.identify()
	// The decoder uses the device from threads of its own.
	protect, err := wincom.QueryInterface(c.dev, &iidMultithread)
	if err != nil {
		c.close()
		return nil, fmt.Errorf("ID3D10Multithread: %w", err)
	}
	wincom.Call(protect, multithreadProtect, 1)
	wincom.Release(protect)
	token := new(uint32)
	manager := new(uintptr)
	r, _, _ = procMFCreateDXGIManager.Call(uintptr(unsafe.Pointer(token)), uintptr(unsafe.Pointer(manager)))
	err = mfResult("MFCreateDXGIDeviceManager", r)
	if err == nil {
		c.manager = *manager
		err = mfCheck("ResetDevice", wincom.Call(c.manager, managerResetDevice, c.dev, uintptr(*token)))
	}
	if err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *mfCard) close() {
	if c == nil {
		return
	}
	wincom.Release(c.manager)
	wincom.Release(c.ctx)
	wincom.Release(c.dev)
	*c = mfCard{}
}

// decodes reports whether the card's video unit decodes this.
func (c *mfCard) decodes(codec string, bits, w, h int) bool {
	if c == nil {
		return false
	}
	if vidframe.AnyCard {
		return true
	}
	var profile *wincom.GUID
	format := uint32(formatNV12)
	if bits == 10 {
		format = formatP010
	}
	switch {
	case codec == media.CodecH264 && bits == 8:
		profile = &profileH264
	case codec == media.CodecH265 && bits == 8:
		profile = &profileHEVC
	case codec == media.CodecH265:
		profile = &profileHEVC10
	case codec == media.CodecVP9 && bits == 8:
		profile = &profileVP9
	case codec == media.CodecVP9:
		profile = &profileVP910
	case codec == media.CodecAV1:
		profile = &profileAV1
	default:
		return false
	}
	dev, err := wincom.QueryInterface(c.dev, &iidVideoDevice)
	if err != nil {
		return false
	}
	defer wincom.Release(dev)
	ok := new(int32)
	if wincom.Call(dev, videoDeviceCheckFormat, guidArg(profile), uintptr(format), uintptr(unsafe.Pointer(ok))) < 0 || *ok == 0 {
		return false
	}
	if w <= 0 || h <= 0 {
		w, h = 1920, 1080
	}
	desc := &struct {
		profile   wincom.GUID
		w, h, out uint32
	}{*profile, uint32(w), uint32(h), format}
	n := new(uint32)
	return wincom.Call(dev, videoDeviceConfigCount, uintptr(unsafe.Pointer(desc)), uintptr(unsafe.Pointer(n))) >= 0 && *n > 0
}

// removed returns why the device is gone, or nil.
func (c *mfCard) removed() error {
	if c == nil || c.dev == 0 {
		return nil
	}
	return mfCheck("the graphics card is gone", wincom.Call(c.dev, slotDeviceRemovedReason))
}

// mfStage is a texture that the processor can read, and what is on its way
// into it, or into kept instead.
type mfStage struct {
	kept   *mfOnCard
	tex    uintptr
	desc   textureDesc
	layout mfLayout
	packet mfPacket
}

// mfRing reads pictures back through a few textures in turn, so that the
// card has time for the copy of one while it decodes the next.
type mfRing struct {
	slots   [3]mfStage
	head, n int
}

// mfTexture describes a decoder's texture, if it has pictures as l says.
func mfTexture(src uintptr, l *mfLayout) (*textureDesc, error) {
	desc := new(textureDesc)
	wincom.Call(src, texture2DGetDesc, uintptr(unsafe.Pointer(desc)))
	format := uint32(formatNV12)
	if l.format == video.P010 {
		format = formatP010
	}
	if desc.format != format || desc.width > 2*mfMaxSize || desc.height > 2*mfMaxSize || int(desc.width) < l.x+l.w || int(desc.height) < l.y+l.h {
		return nil, fmt.Errorf("%w: the decoder's texture is %d x %d of format %d, for %v of %d x %d",
			ErrData, desc.width, desc.height, desc.format, l.format, l.w, l.h)
	}
	return desc, nil
}

// copy starts the copy of a slice of the texture src, which desc describes,
// into kept if that isn't nil. There has to be a free slot, see full.
func (r *mfRing) copy(c *mfCard, src uintptr, slice uint32, desc *textureDesc, kept *mfOnCard, l mfLayout, p mfPacket) error {
	s := &r.slots[(r.head+r.n)%len(r.slots)]
	if kept != nil {
		wincom.Call(c.ctx, slotContextCopySubresource, kept.tex, 0, 0, 0, 0, src, uintptr(slice), 0)
		wincom.Call(c.ctx, slotContextEnd, kept.query)
		wincom.Call(c.ctx, slotContextFlush)
		s.layout, s.packet, s.kept = l, p, kept
		r.n++
		return nil
	}
	if s.tex == 0 || s.desc.width != desc.width || s.desc.height != desc.height || s.desc.format != desc.format {
		wincom.Release(s.tex)
		s.tex = 0
		want := &textureDesc{width: desc.width, height: desc.height, mips: 1, array: 1, format: desc.format,
			samples: 1, usage: usageStaging, cpu: cpuAccessRead}
		out := new(uintptr)
		if err := mfCheck("CreateTexture2D", wincom.Call(c.dev, slotDeviceCreateTexture2D, uintptr(unsafe.Pointer(want)), 0,
			uintptr(unsafe.Pointer(out)))); err != nil {
			return err
		}
		s.tex, s.desc = *out, *want
	}
	wincom.Call(c.ctx, slotContextCopySubresource, s.tex, 0, 0, 0, 0, src, uintptr(slice), 0)
	wincom.Call(c.ctx, slotContextFlush) // so that the card begins at once
	s.layout, s.packet = l, p
	r.n++
	return nil
}

func (r *mfRing) full() bool { return r.n == len(r.slots) }

// read gives the oldest picture to deliver: its samples, or where it was kept.
// Without wait it says false if the card isn't done with it.
func (r *mfRing) read(c *mfCard, wait bool, deliver func(mfLayout, mfPacket, *mfPlanes, *mfOnCard)) (done bool, err error) {
	if r.n == 0 {
		return false, nil
	}
	s := &r.slots[r.head]
	if s.kept != nil {
		if done, err := s.kept.done(c, wait); !done {
			return false, err
		}
		l, p, kept := s.layout, s.packet, s.kept
		s.kept = nil
		r.head, r.n = (r.head+1)%len(r.slots), r.n-1
		deliver(l, p, nil, kept)
		return true, nil
	}
	m := new(mappedResource)
	flags := uintptr(mapDoNotWait)
	if wait {
		flags = 0
	}
	hr := wincom.Call(c.ctx, slotContextMap, s.tex, 0, mapReadAccess, flags, uintptr(unsafe.Pointer(m)))
	if uint32(hr) == dxgiStillDrawing && !wait {
		return false, nil
	}
	l, p := s.layout, s.packet
	r.head, r.n = (r.head+1)%len(r.slots), r.n-1
	if err := mfCheck("Map", hr); err != nil {
		return true, err
	}
	defer wincom.Call(c.ctx, slotContextUnmap, s.tex, 0)
	rows := int(s.desc.height)
	n := int64(m.rowPitch) * int64(rows+(rows+1)/2)
	if m.data == 0 || m.rowPitch > 16*mfMaxSize || n != int64(int(n)) {
		return true, fmt.Errorf("%w: a texture was mapped with rows of %d bytes", ErrData, m.rowPitch)
	}
	planes, err := l.planes(unsafe.Slice(win32.FromLParam[byte](m.data), int(n)), int(m.rowPitch), rows)
	if err != nil {
		return true, err
	}
	deliver(l, p, &planes, nil)
	return true, nil
}

// drop forgets what is on its way, and returns the textures that it was to be
// kept in.
func (r *mfRing) drop() (kept []*mfOnCard) {
	for i := range r.slots {
		if k := r.slots[i].kept; k != nil {
			kept = append(kept, k)
			r.slots[i].kept = nil
		}
	}
	r.head, r.n = 0, 0
	return kept
}

func (r *mfRing) close() {
	for _, k := range r.drop() {
		k.release()
	}
	for i := range r.slots {
		wincom.Release(r.slots[i].tex)
		r.slots[i] = mfStage{}
	}
}
