//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"syscall"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// What it takes to share a picture with another program as a dma-buf.
var shareExtensions = []string{
	"VK_KHR_external_memory_fd", "VK_EXT_external_memory_dma_buf",
	"VK_EXT_image_drm_format_modifier", "VK_EXT_queue_family_foreign",
}

// ErrNoShare means that the driver can't make dma-bufs or sync_files.
var ErrNoShare = errors.New("vulkan: the driver can't share pictures with the compositor")

// layout is a way to order pixels in memory that both sides know.
type layout struct {
	modifier   uint64
	planes     int
	maxW, maxH int
}

const (
	maxModifiers = 1024
	maxPlanes    = 4
)

// Shared is a texture that a compositor can show: a dma-buf. A frame can
// only copy to it. When the frame is done the picture is the compositor's,
// until the app knows that it may use it again. The contents stay.
type Shared struct {
	device.Texture
	FD       int // the dma-buf, closed by Free
	Modifier uint64
	Planes   []Plane
}

// Plane says where a part of a shared texture is in its dma-buf.
type Plane struct{ Offset, Stride uint32 }

// Free frees the texture.
func (s *Shared) Free() {
	if s.FD >= 0 {
		syscall.Close(s.FD)
		s.FD = -1
	}
	s.Texture.Free()
}

// SyncFile returns a new descriptor of the sync_file that is signalled
// when the frame is drawn, or -1 if it is drawn already.
func (d *Device) SyncFile(t device.Ticket) (int, error) {
	k := t.(*ticket)
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.done || k.fd < 0 {
		return -1, nil
	}
	fd, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(k.fd), syscall.F_DUPFD_CLOEXEC, 0)
	if e != 0 {
		return -1, fmt.Errorf("vulkan: %w", e)
	}
	return int(fd), nil
}

// ImplicitSync reports whether the driver puts its fences into dma-bufs
// and waits for those of others. NVIDIA's doesn't.
func (d *Device) ImplicitSync() bool {
	return d.driver != nvidiaDriver
}

// Modifiers returns the layouts, as DRM format modifiers, that shared
// textures of the format can have.
func (d *Device) Modifiers(f device.Format) ([]uint64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	layouts, err := d.findLayouts(f)
	if err != nil {
		return nil, err
	}
	var ms []uint64
	for _, l := range layouts {
		ms = append(ms, l.modifier)
	}
	return ms, nil
}

func (d *Device) findLayouts(f device.Format) ([]layout, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	if !d.share || !d.info.Has(f) {
		return nil, ErrNoShare
	}
	if d.layouts[f] != nil {
		return d.layouts[f], nil
	}
	b := d.p.NewBatch()
	defer b.Free()
	ap, all := chelper.Slice[drmFormatModifierPropertiesEXT](b, maxModifiers)
	lp, list := chelper.New[drmFormatModifierPropertiesListEXT](b)
	*list = drmFormatModifierPropertiesListEXT{SType: 1000158000, DrmFormatModifierCount: maxModifiers, PDrmFormatModifierProperties: ap}
	pp, props := chelper.New[formatProperties2](b)
	*props = formatProperties2{SType: 1000059002, PNext: lp}
	b.Call(d.vk.GetPhysicalDeviceFormatProperties2, d.phys, uint64(formats[f]), uint64(pp))
	if err := d.run(b, 0); err != nil {
		return nil, d.problem(err)
	}
	n, err := chelper.Count(&list.DrmFormatModifierCount, maxModifiers)
	if err != nil {
		return nil, d.fail(err)
	}
	mods := slices.Clone(all[:n])
	results := make([]chelper.Result, n)
	limits := make([]*imageFormatProperties2, n)
	external := make([]*externalImageFormatProperties, n)
	b.Reset()
	for i, m := range mods {
		mp, mod := chelper.New[physicalDeviceImageDrmFormatModifierInfoEXT](b)
		*mod = physicalDeviceImageDrmFormatModifierInfoEXT{SType: 1000158002, DrmFormatModifier: m.DrmFormatModifier}
		ep, ext := chelper.New[physicalDeviceExternalImageFormatInfo](b)
		*ext = physicalDeviceExternalImageFormatInfo{SType: 1000071000, PNext: mp, HandleType: dmaBuf}
		ip, info := chelper.New[physicalDeviceImageFormatInfo2](b)
		*info = physicalDeviceImageFormatInfo2{SType: 1000059004, PNext: ep, Format: formats[f], Type: 1, Tiling: tilingModifier, Usage: sharedUsage}
		var op, rp ptr
		op, external[i] = chelper.New[externalImageFormatProperties](b)
		external[i].SType = 1000071001
		rp, limits[i] = chelper.New[imageFormatProperties2](b)
		*limits[i] = imageFormatProperties2{SType: 1000059003, PNext: op}
		results[i] = b.Call(d.vk.GetPhysicalDeviceImageFormatProperties2, d.phys, uint64(ip), uint64(rp))
	}
	if err := d.run(b, 0); err != nil {
		return nil, d.problem(err)
	}
	layouts := []layout{}
	for i, m := range mods {
		const copyTo, export = 0x8000, 2 // VK_FORMAT_FEATURE_TRANSFER_DST_BIT, VK_EXTERNAL_MEMORY_FEATURE_EXPORTABLE_BIT
		planes, max := m.DrmFormatModifierPlaneCount, limits[i].ImageFormatProperties.MaxExtent
		if results[i].Int32() == 0 && m.DrmFormatModifierTilingFeatures&copyTo != 0 && planes >= 1 && planes <= maxPlanes &&
			external[i].ExternalMemoryProperties.ExternalMemoryFeatures&export != 0 {
			layouts = append(layouts, layout{
				m.DrmFormatModifier, int(planes),
				int(min(max[0], math.MaxInt16)), int(min(max[1], math.MaxInt16)),
			})
		}
	}
	d.layouts[f] = layouts
	return layouts, nil
}

const sharedUsage = usageTransferDst | usageTransferSrc

// NewShared makes a shared texture of the format in one of the layouts.
// The driver takes the best of them.
func (d *Device) NewShared(f device.Format, w, h int, modifiers []uint64) (*Shared, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	layouts, err := d.findLayouts(f)
	if err != nil {
		return nil, err
	}
	var can []layout
	for _, l := range layouts {
		if w > 0 && h > 0 && w <= l.maxW && h <= l.maxH && slices.Contains(modifiers, l.modifier) {
			can = append(can, l)
		}
	}
	if len(can) == 0 {
		return nil, fmt.Errorf("vulkan: no common layout for a picture of %d x %d", w, h)
	}
	var s *Shared
	err = d.retry(func() (err error) {
		s, err = d.newShared(f, w, h, can)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (d *Device) newShared(f device.Format, w, h int, can []layout) (*Shared, error) {
	b := d.p.NewBatch()
	defer b.Free()
	mp, mods := chelper.Slice[uint64](b, len(can))
	for i, l := range can {
		mods[i] = l.modifier
	}
	lp, list := chelper.New[imageDrmFormatModifierListCreateInfoEXT](b)
	*list = imageDrmFormatModifierListCreateInfoEXT{SType: 1000158003, DrmFormatModifierCount: uint32(len(can)), PDrmFormatModifiers: mp}
	ep, ext := chelper.New[externalMemoryImageCreateInfo](b)
	*ext = externalMemoryImageCreateInfo{SType: 1000072001, PNext: lp, HandleTypes: dmaBuf}
	ip, info := chelper.New[imageCreateInfo](b)
	*info = imageCreateInfo{
		SType: 14, PNext: ep, ImageType: 1, Format: formats[f], Extent: [3]uint32{uint32(w), uint32(h), 1},
		MipLevels: 1, ArrayLayers: 1, Samples: 1, Tiling: tilingModifier, Usage: sharedUsage,
	}
	hp, handle := chelper.New[uint64](b)
	b.Call(d.dv.CreateImage, d.dev, uint64(ip), 0, uint64(hp)).Check()
	rp, req := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	pp, props := chelper.New[imageDrmFormatModifierPropertiesEXT](b)
	props.SType = 1000158005
	b.Call(d.dv.GetImageDrmFormatModifierPropertiesEXT, d.dev, 0, uint64(pp)).Load(1, hp).Check()
	if err := d.run(b, 0); err != nil {
		if *handle != 0 && usedUp(err) {
			b.Reset()
			d.destroy(b, dead{image: *handle})
			d.run(b, 0)
		}
		return nil, d.problem(err)
	}
	t := &texture{d: d, size: image.Pt(w, h), format: f, shared: true, image: *handle}
	s := &Shared{Texture: t, FD: -1, Modifier: props.DrmFormatModifier}
	err := d.export(b, t, s, *req, can)
	if err != nil {
		if s.FD >= 0 {
			syscall.Close(s.FD)
		}
		if d.Err() == nil {
			b.Reset()
			d.destroy(b, dead{image: t.image, memory: t.memory})
			d.run(b, 0)
		}
		return nil, d.problem(err)
	}
	return s, nil
}

func (d *Device) export(b *chelper.Batch, t *texture, s *Shared, req memoryRequirements, can []layout) error {
	i := slices.IndexFunc(can, func(l layout) bool { return l.modifier == s.Modifier })
	if i < 0 {
		return fmt.Errorf("the driver chose the layout %#x, which nobody offered", s.Modifier)
	}
	xp, export := chelper.New[exportMemoryAllocateInfo](b)
	*export = exportMemoryAllocateInfo{SType: 1000072002, HandleTypes: dmaBuf}
	var err error
	if t.memory, err = d.allocate(b, req, memoryDeviceLocal, 0, t.image, 0, xp); err != nil {
		return err
	}
	b.Call(d.dv.BindImageMemory, d.dev, t.image, t.memory, 0).Check()
	planes := make([]*subresourceLayout, can[i].planes)
	for i := range planes {
		sp, sub := chelper.New[imageSubresource](b)
		sub.AspectMask = 0x80 << i // VK_IMAGE_ASPECT_MEMORY_PLANE_i_BIT_EXT
		var lp ptr
		lp, planes[i] = chelper.New[subresourceLayout](b)
		b.Call(d.dv.GetImageSubresourceLayout, d.dev, t.image, uint64(sp), uint64(lp))
	}
	gp, get := chelper.New[memoryGetFdInfoKHR](b)
	*get = memoryGetFdInfoKHR{SType: 1000074002, Memory: t.memory, HandleType: dmaBuf}
	fp, n := chelper.New[int64](b)
	*n = -1
	b.Call(d.dv.GetMemoryFdKHR, d.dev, uint64(gp), uint64(fp)).Check()
	fd := b.SendFD(fp)
	if err := d.run(b, int(req.Size)); err != nil {
		return err
	}
	if s.FD, err = fd.Take(); err != nil {
		return err
	}
	if s.FD < 0 {
		return errors.New("the driver gave no dma-buf")
	}
	for _, p := range planes {
		if p.Offset > math.MaxUint32 || p.RowPitch > math.MaxUint32 {
			return errors.New("a dma-buf with a strange layout")
		}
		s.Planes = append(s.Planes, Plane{uint32(p.Offset), uint32(p.RowPitch)})
	}
	return nil
}
