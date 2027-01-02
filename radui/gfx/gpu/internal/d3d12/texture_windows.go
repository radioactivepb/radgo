//go:build amd64 || arm64

package d3d12

import (
	"errors"
	"fmt"
	"image"
	"math"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

var formats = [device.NumFormats]uint32{
	device.R8: formatR8, device.BGRA8: formatBGRA8, device.RG8: formatRG8, device.R16: formatR16, device.RG16: formatRG16,
	device.RGBA16F: formatRGBA16F,
}

// texture is a [device.Texture].
type texture struct {
	d      *Device
	size   image.Point
	format device.Format

	// What follows is guarded by d.mu.
	memory
	freed bool
	last  uint64 // number of the last frame that uses it
	state uint32
	// fresh says that nothing was done with it yet: what is in its memory may
	// be from another texture.
	fresh bool
	// written is what copies have written since it is in the state for that.
	written image.Rectangle
	// shared is what Direct3D 11 does with it, or nil.
	shared *shared
}

// memory is what a texture takes.
type memory struct {
	image object
	place
	arena        *arena  // of the place
	view, target uintptr // descriptors; target is 0 if it can't be drawn on
}

func (t *texture) Size() image.Point     { return t.size }
func (t *texture) Format() device.Format { return t.format }

// Free gives the texture's memory back as soon as the card is done with it.
// A window's picture stays, for it can be the same after the window has got
// another size: the chain frees it.
func (t *texture) Free() {
	if t.shared == nil {
		t.free()
	}
}

func (t *texture) free() {
	d := t.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if t.freed || d.released {
		return
	}
	t.freed = true
	if t.shared != nil {
		t.shared.texture.Free()
	}
	d.mem.Lock()
	delete(d.live, t)
	d.mem.Unlock()
	if g := (grave{t.last, t.memory}); d.passed(g.n) {
		g.release(d)
	} else {
		d.graves = append(d.graves, g)
	}
}

// grave is the memory of a texture that is freed once frame n is drawn.
type grave struct {
	n uint64
	memory
}

// release gives the memory back. The card must be done with it.
func (m *memory) release(d *Device) {
	d.mem.Lock()
	defer d.mem.Unlock()
	m.image.release()
	d.views.give(m.view)
	d.outputs.give(m.target)
	if m.b != nil {
		object(m.arena.give(m.place)).release()
	}
	*m = memory{}
}

// NewProgram implements [device.Device]. This renderer has no programs: Info
// says so, and package paint has the processor draw them.
func (d *Device) NewProgram([]byte, device.Format) (device.Program, error) {
	return nil, errors.New("d3d12: programs of apps aren't supported")
}

// NewTexture makes a texture.
func (d *Device) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	t, err := d.newTexture(f, w, h, target)
	if err != nil {
		return nil, err // not a nil *texture
	}
	return t, nil
}

func (d *Device) newTexture(f device.Format, w, h int, target bool) (*texture, error) {
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || int(f) >= len(formats) {
		return nil, fmt.Errorf("d3d12: a texture of %d x %d", w, h)
	}
	t := &texture{d: d, size: image.Pt(w, h), format: f, state: stateCopyTo, fresh: true}
	desc := resourceDesc{Dimension: dimensionTexture2D, Width: uint64(w), Height: uint32(h), Depth: 1, Mips: 1, Format: formats[f], Samples: 1}
	if target {
		desc.Flags, t.state = resourceFlagRenderTarget, stateTarget
	}
	err := d.allocate(&t.memory, &desc, t.state)
	if err == nil {
		err = d.describe(t, target)
	}
	if err != nil {
		t.memory.release(d)
		return nil, d.problem(err)
	}
	d.mem.Lock()
	d.live[t] = struct{}{}
	d.mem.Unlock()
	return t, nil
}

// allocate makes the resource for a texture, in a heap with others if it is
// small.
func (d *Device) allocate(m *memory, desc *resourceDesc, state uint32) error {
	clear := &clearValue{Format: desc.Format} // the colour that most targets start with
	kind, flags := &d.targets, uint32(heapFlagOnlyTargets)
	if desc.Flags&resourceFlagRenderTarget == 0 {
		clear, kind, flags = nil, &d.textures, heapFlagOnlyTextures
	}
	var info allocationInfo
	d.dev.call(devGetAllocationInfo, uintptr(unsafe.Pointer(&info)), 0, 1, uintptr(unsafe.Pointer(desc)))
	if info.Size == math.MaxUint64 {
		return errors.New("Direct3D 12 refuses a texture's description")
	}
	if n := int((info.Size + pageBytes - 1) / pageBytes); n <= placedMost && info.Alignment <= pageBytes {
		d.mem.Lock()
		defer d.mem.Unlock()
		p, ok := kind.take(n)
		if !ok {
			hd := heapDesc{Size: heapPages * pageBytes, Properties: heapProperties{Type: heapDefault}, Flags: flags | d.notZeroed}
			var heap object
			if err := d.dev.try("CreateHeap", devCreateHeap, uintptr(unsafe.Pointer(&hd)), uintptr(unsafe.Pointer(&idHeap)), uintptr(unsafe.Pointer(&heap))); err != nil {
				return err
			}
			kind.add(uintptr(heap))
			p, _ = kind.take(n)
		}
		m.place, m.arena = p, kind
		return d.dev.try("CreatePlacedResource", devCreatePlacedResource, p.b.heap, uintptr(p.at*pageBytes), uintptr(unsafe.Pointer(desc)), uintptr(state),
			uintptr(unsafe.Pointer(clear)), uintptr(unsafe.Pointer(&idResource)), uintptr(unsafe.Pointer(&m.image)))
	}
	hp := heapProperties{Type: heapDefault}
	return d.dev.try("CreateCommittedResource", devCreateCommittedResource, uintptr(unsafe.Pointer(&hp)), uintptr(d.notZeroed), uintptr(unsafe.Pointer(desc)), uintptr(state),
		uintptr(unsafe.Pointer(clear)), uintptr(unsafe.Pointer(&idResource)), uintptr(unsafe.Pointer(&m.image)))
}

// describe makes the texture's descriptors.
func (d *Device) describe(t *texture, target bool) error {
	d.mem.Lock()
	defer d.mem.Unlock()
	var err error
	if t.view, err = d.views.take(); err != nil {
		return err
	}
	d.view(t.image, t.format, t.view)
	if target {
		if t.target, err = d.outputs.take(); err != nil {
			return err
		}
		d.dev.call(devCreateRenderTargetView, uintptr(t.image), 0, t.target)
	}
	return nil
}

// view writes the descriptor for reading a texture, or none, to at.
func (d *Device) view(image object, f device.Format, at uintptr) {
	const texture2D, components = 4, 0x1688 // red, green, blue and alpha as they are
	desc := resourceView{Format: formats[f], Dimension: texture2D, Mapping: components, Mips: 1}
	d.dev.call(devCreateShaderResourceView, uintptr(image), uintptr(unsafe.Pointer(&desc)), at)
}

// descriptors are descriptors that only the app sees. d.mem is held during
// calls.
type descriptors struct {
	d     *Device
	kind  uint32
	heaps []object
	free  []uintptr
}

func (s *descriptors) take() (uintptr, error) {
	if len(s.free) == 0 {
		const n = 256
		h, start, _, err := s.d.newDescriptors(s.kind, n, 0)
		if err != nil {
			return 0, err
		}
		s.heaps = append(s.heaps, h)
		step := s.d.dev.call(devDescriptorIncrement, uintptr(s.kind))
		for i := range uintptr(n) {
			s.free = append(s.free, start+(n-1-i)*step)
		}
	}
	at := s.free[len(s.free)-1]
	s.free = s.free[:len(s.free)-1]
	return at, nil
}

func (s *descriptors) give(at uintptr) {
	if at != 0 {
		s.free = append(s.free, at)
	}
}

func (s *descriptors) release() {
	for _, h := range s.heaps {
		h.release()
	}
	s.heaps, s.free = nil, nil
}

// newDescriptors makes a heap of n descriptors. It returns where they start
// for the app and, if they are visible to shaders, for the card.
func (d *Device) newDescriptors(kind uint32, n int, flags uint32) (h object, cpu uintptr, gpu uint64, err error) {
	desc := descriptorHeapDesc{Type: kind, N: uint32(n), Flags: flags}
	err = d.dev.try("CreateDescriptorHeap", devCreateDescriptorHeap, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&idDescriptorHeap)), uintptr(unsafe.Pointer(&h)))
	if err != nil {
		return 0, 0, 0, err
	}
	h.call(heapCPUStart, uintptr(unsafe.Pointer(&cpu)))
	if flags&shaderVisible != 0 {
		h.call(heapGPUStart, uintptr(unsafe.Pointer(&gpu)))
	}
	return h, cpu, gpu, nil
}

// buffer is memory that both the app and the card can use.
type buffer struct {
	object
	mem     []byte
	address uint64 // for the card
}

func (b *buffer) release() {
	b.object.release()
	*b = buffer{}
}

// newBuffer makes a buffer in memory of a kind: heapUpload, which the app
// should only write to, or heapReadback.
func (d *Device) newBuffer(kind uint32, n int) (buffer, error) {
	n = (n + pageBytes - 1) &^ (pageBytes - 1)
	hp := heapProperties{Type: kind}
	desc := resourceDesc{Dimension: dimensionBuffer, Width: uint64(n), Height: 1, Depth: 1, Mips: 1, Samples: 1, Layout: layoutRowMajor}
	state := uintptr(stateGenericRead)
	if kind == heapReadback {
		state = stateCopyTo
	}
	var b buffer
	err := d.dev.try("CreateCommittedResource", devCreateCommittedResource, uintptr(unsafe.Pointer(&hp)), uintptr(d.notZeroed), uintptr(unsafe.Pointer(&desc)), state,
		0, uintptr(unsafe.Pointer(&idResource)), uintptr(unsafe.Pointer(&b.object)))
	if err != nil {
		return buffer{}, err
	}
	var at uintptr
	if err := b.try("Map", resourceMap, 0, 0, uintptr(unsafe.Pointer(&at))); err != nil {
		b.release()
		return buffer{}, err
	}
	b.mem = unsafe.Slice(win32.FromLParam[byte](at), n)
	b.address = uint64(b.call(resourceAddress))
	return b, nil
}

// Read copies a part of a texture.
func (d *Device) Read(x device.Texture, r image.Rectangle, pix []byte, stride int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return err
	}
	t, err := d.texture(x)
	if err != nil {
		return err
	}
	row := r.Dx() * t.format.Size()
	if r.Empty() || !r.In(image.Rectangle{Max: t.size}) || stride < row || len(pix) < row || (len(pix)-row)/stride < r.Dy()-1 {
		return fmt.Errorf("d3d12: a read of %v into %d bytes with a stride of %d", r, len(pix), stride)
	}
	pitch := pitchOf(row)
	b, err := d.newBuffer(heapReadback, pitch*r.Dy())
	if err != nil {
		return d.problem(err)
	}
	c := &d.reader
	if err := c.reset(d); err != nil {
		b.release()
		return d.problem(err)
	}
	n := d.last + 1
	d.use(c.list, t, n)
	d.to(c.list, t, stateCopyFrom)
	d.flush(c.list)
	a := &d.args
	a.to = footprint(b.object, 0, t.format, r.Size(), pitch)
	a.at = copyLocation{Resource: t.image}
	d.copyBox(c.list, image.Point{}, r)
	d.settle(c.list, t)
	var read uint64
	if t.shared != nil {
		read = t.shared.read
	}
	if err := d.execute(c.list, read); err != nil {
		return err // what the card may still use stays
	}
	// Whatever the limit is: a card that hangs is taken away by Windows.
	if !d.idle(n, d.lim.frame) {
		return d.fail(fmt.Errorf("the card didn't draw in %v", d.lim.frame))
	}
	defer b.release()
	if err := d.removed(); err != nil {
		return err
	}
	for y := range r.Dy() {
		copy(pix[y*stride:][:row], b.mem[y*pitch:])
	}
	d.report()
	return nil
}

// texture returns the device's part of a texture that a frame uses.
func (d *Device) texture(t device.Texture) (*texture, error) {
	if x, ok := t.(*texture); ok && x.d == d && !x.freed {
		return x, nil
	}
	return nil, errors.New("d3d12: a texture that is missing, freed or another device's")
}
