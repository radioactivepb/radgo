//go:build amd64 || arm64

package d3d12

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

func pitchOf(row int) int { return (row + pitchAlign - 1) &^ (pitchAlign - 1) }

// uploadSize returns the bytes that an upload takes in a frame's texels.
func uploadSize(u device.Upload) int {
	n := pitchOf(u.Rect.Dx()*u.Texture.Format().Size()) * u.Rect.Dy()
	return (n + offsetAlign - 1) &^ (offsetAlign - 1)
}

// prepare makes everything that recording the frame needs and that can fail.
// Afterwards nothing does, so that what the device knows of the textures'
// states is what the card will find.
func (d *Device) prepare(f *frame) error {
	texels, changes := 0, 0
	for _, u := range f.f.Early {
		texels += uploadSize(u)
	}
	var inner [len(formats)]image.Point // the largest copies inside a texture
	for _, o := range f.f.Ops {
		switch {
		case o.Pass != nil:
			key := pipelineKey{format: o.Pass.Target.Format()}
			for i := range o.Pass.Draws {
				w := &o.Pass.Draws[i]
				if i == 0 || w.Textures != o.Pass.Draws[i-1].Textures {
					changes++
				}
				if i > 0 && w.Shader == key.shader && w.Blend == key.blend {
					continue
				}
				key.shader, key.blend = w.Shader, w.Blend
				if _, err := d.pipeline(key); err != nil {
					return err
				}
			}
		case o.Copy.Dst != nil:
			if o.Copy.Src.(*texture).shared != nil {
				return errors.New("d3d12: a copy from a window's picture")
			}
			if o.Copy.Dst.(*texture).target != 0 {
				changes++
				if _, err := d.pipeline(pipelineKey{copying, device.Replace, o.Copy.Dst.Format()}); err != nil {
					return err
				}
			}
			if o.Copy.Dst == o.Copy.Src {
				p := &inner[o.Copy.Dst.Format()]
				p.X, p.Y = max(p.X, o.Copy.Rect.Dx()), max(p.Y, o.Copy.Rect.Dy())
			}
		default:
			texels += uploadSize(o.Upload)
		}
	}
	for i, need := range inner {
		if err := d.enlarge(device.Format(i), need); err != nil {
			return err
		}
	}
	if texels > len(f.texels.mem) {
		f.texels.release()
		b, err := d.newBuffer(heapUpload, texels+texels/2)
		if err != nil {
			return err
		}
		f.texels = b
	}
	if t := &f.tables; changes > t.size {
		if changes > tablesMost {
			return fmt.Errorf("d3d12: the textures change %d times in a frame, the card takes %d", changes, tablesMost)
		}
		t.heap.release()
		*t = tables{}
		n := min(max(2*changes, 64), tablesMost)
		h, cpu, gpu, err := d.newDescriptors(descriptorsShader, n*resources, shaderVisible)
		if err != nil {
			return err
		}
		*t = tables{h, cpu, gpu, n}
	}
	if f.words == 0 {
		d.mem.Lock()
		at, err := d.views.take()
		d.mem.Unlock()
		if err != nil {
			return err
		}
		f.words = at
	}
	return f.commands.reset(d)
}

// enlarge makes the texture for copies inside one at least as large as need,
// and gives it back when it wasn't needed for a while.
func (d *Device) enlarge(f device.Format, need image.Point) error {
	old := d.scratch[f]
	if need == (image.Point{}) {
		if old != nil && d.last-old.last > often {
			d.bury(old)
			d.scratch[f] = nil
		}
		return nil
	}
	if old != nil {
		if need.X <= old.size.X && need.Y <= old.size.Y {
			return nil
		}
		need = image.Pt(max(need.X, old.size.X), max(need.Y, old.size.Y))
	}
	t, err := d.newTexture(f, need.X, need.Y, false)
	if err != nil {
		return err
	}
	if old != nil {
		d.bury(old)
	}
	d.scratch[f] = t
	return nil
}

// bury frees a texture of the device's own once the card is done with it.
func (d *Device) bury(t *texture) {
	d.graves = append(d.graves, grave{t.last, t.memory})
	d.mem.Lock()
	delete(d.live, t)
	d.mem.Unlock()
}

// record records the frame's operations. It returns the number of the picture
// that Direct3D 11 has to have read before, or 0.
func (d *Device) record(f *frame) (read uint64) {
	l, a, n := f.list, &d.args, d.last+1
	words := &f.streams[paints]
	if words.object == 0 {
		words = &d.zeros
	}
	const isBuffer, components = 1, 0x1688
	a.words = bufferView{Dimension: isBuffer, Mapping: components, N: uint32(len(words.mem) / 4), Stride: 4}
	d.dev.call(devCreateShaderResourceView, uintptr(words.object), uintptr(unsafe.Pointer(&a.words)), f.words)
	a.views[device.Slots] = f.words
	d.barriers = d.barriers[:0]
	a.heaps[0] = f.tables.heap
	if f.tables.heap != 0 {
		l.call(listSetDescriptorHeaps, 1, uintptr(unsafe.Pointer(&a.heaps)))
	}
	l.call(listSetRootSignature, uintptr(d.root))
	l.call(listSetTopology, topologyStrip)
	a.buffer = vertexBufferView{f.streams[instances].address, uint32(f.f.Instances.Len()), device.InstanceSize}
	l.call(listSetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)))

	r := recorder{d: d, f: f, l: l, n: n}
	for _, u := range f.f.Early {
		t := u.Texture.(*texture)
		d.use(l, t, n)
		d.to(l, t, stateCopyTo)
	}
	d.flush(l)
	for _, u := range f.f.Early {
		r.upload(u)
	}
	for i := range f.f.Ops {
		o := &f.f.Ops[i]
		switch {
		case o.Pass != nil:
			r.pass(o.Pass)
		case o.Copy.Dst != nil:
			r.copy(o.Copy)
		default:
			t := o.Upload.Texture.(*texture)
			d.write(l, t, o.Upload.Rect, n)
			d.flush(l)
			r.upload(o.Upload)
		}
	}
	r.settle()
	return r.read
}

// use notes that frame n uses t, and makes it ready if it is new.
func (d *Device) use(l object, t *texture, n uint64) {
	t.last = n
	if !t.fresh {
		return
	}
	t.fresh = false
	if t.b != nil {
		// Another texture may have been there: this is an aliasing barrier.
		b := barrier{Type: 1, Subresource: uint32(t.image), Before: uint32(t.image >> 32)}
		d.barriers = append(d.barriers, b)
	}
	if t.target != 0 {
		// Cards compress targets, and what is left there of something else
		// may be nothing that they can read.
		d.flush(l)
		l.call(listDiscardResource, uintptr(t.image), 0)
	}
}

// to has t change to a state at the next flush.
func (d *Device) to(l object, t *texture, state uint32) {
	if t.state == state {
		return
	}
	d.barriers = append(d.barriers, barrier{Resource: t.image, Subresource: 0xffffffff, Before: t.state, After: state})
	t.state = state
	if state == stateCopyTo {
		t.written = image.Rectangle{}
	}
}

// write makes t ready for a copy to r after everything before.
func (d *Device) write(l object, t *texture, r image.Rectangle, n uint64) {
	d.use(l, t, n)
	if t.state == stateCopyTo && r.Overlaps(t.written) {
		// Copies to one place wait for each other only if something is
		// between them.
		d.to(l, t, stateCopyFrom)
		d.flush(l)
	}
	d.to(l, t, stateCopyTo)
	t.written = t.written.Union(r)
}

// flush records the changes of state that are due.
func (d *Device) flush(l object) {
	if n := len(d.barriers); n > 0 {
		l.call(listBarrier, uintptr(n), uintptr(unsafe.Pointer(&d.barriers[0])))
		d.barriers = d.barriers[:0]
	}
}

// settle leaves a texture that Direct3D 11 uses too in the state for that.
func (d *Device) settle(l object, t *texture) {
	if t.shared != nil {
		d.to(l, t, stateCommon)
	}
	d.flush(l)
}

func footprint(b object, offset int, f device.Format, size image.Point, pitch int) copyLocation {
	return copyLocation{
		Resource: b, Type: 1, Offset: uint64(offset),
		Format: formats[f], Width: uint32(size.X), Height: uint32(size.Y), Depth: 1, RowPitch: uint32(pitch),
	}
}

// copyBox copies r of args.at to a place in args.to.
func (d *Device) copyBox(l object, at image.Point, r image.Rectangle) {
	a := &d.args
	a.from = box{Left: uint32(r.Min.X), Top: uint32(r.Min.Y), Right: uint32(r.Max.X), Bottom: uint32(r.Max.Y), Back: 1}
	l.call(listCopyTextureRegion, uintptr(unsafe.Pointer(&a.to)), uintptr(at.X), uintptr(at.Y), 0, uintptr(unsafe.Pointer(&a.at)), uintptr(unsafe.Pointer(&a.from)))
}

// recorder records one frame.
type recorder struct {
	d      *Device
	f      *frame
	l      object
	n      uint64
	texels int      // used of f.texels
	tables int      // used of f.tables
	shared *texture // the last one that Direct3D 11 uses too, still to be settled
	read   uint64   // what record returns
}

// upload records the copy of an upload to a texture that is ready for it.
func (r *recorder) upload(u device.Upload) {
	t := u.Texture.(*texture)
	row, h := u.Rect.Dx()*t.format.Size(), u.Rect.Dy()
	pitch := pitchOf(row)
	from, to := r.f.f.Texels.Bytes()[u.Offset:][:row*h], r.f.texels.mem[r.texels:][:pitch*h]
	if row == pitch {
		copy(to, from)
	} else {
		for y := range h {
			copy(to[y*pitch:][:row], from[y*row:])
		}
	}
	a := &r.d.args
	a.to = copyLocation{Resource: t.image}
	a.at = footprint(r.f.texels.object, r.texels, t.format, u.Rect.Size(), pitch)
	r.d.copyBox(r.l, u.Rect.Min, image.Rectangle{Max: u.Rect.Size()})
	t.written = t.written.Union(u.Rect)
	r.texels += uploadSize(u)
	r.keep(t)
}

func (r *recorder) copy(c device.Copy) {
	dst, src := c.Dst.(*texture), c.Src.(*texture)
	if dst == src {
		// Direct3D 12 has no state for both.
		s := r.d.scratch[src.format]
		r.move(s, image.Point{}, src, c.Rect)
		src, c.Rect = s, image.Rectangle{Max: c.Rect.Size()}
	}
	r.move(dst, c.At, src, c.Rect)
	r.keep(dst)
}

func (r *recorder) move(dst *texture, at image.Point, src *texture, from image.Rectangle) {
	d := r.d
	if dst.target != 0 {
		// Cards keep a target compressed while it is drawn on, but not when
		// it is copied to, and then all that uses it later takes longer.
		r.draw(dst, at, src, from)
		return
	}
	d.use(r.l, src, r.n)
	d.to(r.l, src, stateCopyFrom)
	d.write(r.l, dst, image.Rectangle{Min: at, Max: at.Add(from.Size())}, r.n)
	d.flush(r.l)
	d.args.to, d.args.at = copyLocation{Resource: dst.image}, copyLocation{Resource: src.image}
	d.copyBox(r.l, at, from)
}

// draw is move for a target.
func (r *recorder) draw(dst *texture, at image.Point, src *texture, from image.Rectangle) {
	d, l, a := r.d, r.l, &r.d.args
	d.use(l, src, r.n)
	d.to(l, src, stateShader)
	d.use(l, dst, r.n)
	d.to(l, dst, stateTarget)
	d.flush(l)
	a.output = dst.target
	l.call(listSetRenderTargets, 1, uintptr(unsafe.Pointer(&a.output)), 0, 0)
	to := image.Rectangle{Min: at, Max: at.Add(from.Size())}
	a.view = viewport{X: float32(to.Min.X), Y: float32(to.Min.Y), W: float32(to.Dx()), H: float32(to.Dy()), MaxDepth: 1}
	l.call(listSetViewports, 1, uintptr(unsafe.Pointer(&a.view)))
	a.clip = rect{int32(to.Min.X), int32(to.Min.Y), int32(to.Max.X), int32(to.Max.Y)}
	l.call(listSetScissorRects, 1, uintptr(unsafe.Pointer(&a.clip)))
	shift := from.Min.Sub(at)
	a.size = [4]float32{float32(shift.X), float32(shift.Y)}
	l.call(listSetConstants, rootSize, uintptr(len(a.size)), uintptr(unsafe.Pointer(&a.size)), 0)
	l.call(listSetPipeline, uintptr(d.pipelines[pipelineKey{copying, device.Replace, dst.format}]))
	r.bind([device.Slots]device.Texture{src})
	l.call(listDrawInstanced, 3, 1, 0, 0)
}

// bind has the shaders see the textures.
func (r *recorder) bind(textures [device.Slots]device.Texture) {
	d, l, a := r.d, r.l, &r.d.args
	for i, t := range textures {
		a.views[i] = d.empty
		if t != nil {
			a.views[i] = t.(*texture).view
		}
	}
	at := uintptr(r.tables) * resources * d.step
	r.tables++
	a.table = r.f.tables.cpu + at
	d.dev.call(devCopyDescriptors, 1, uintptr(unsafe.Pointer(&a.table)), uintptr(unsafe.Pointer(&a.seven)),
		resources, uintptr(unsafe.Pointer(&a.views)), uintptr(unsafe.Pointer(&a.ones)), descriptorsShader)
	l.call(listSetTable, rootTable, uintptr(r.f.tables.gpu)+at)
}

// keep remembers a texture that Direct3D 11 uses too.
func (r *recorder) keep(t *texture) {
	if t.shared == nil || t == r.shared {
		return
	}
	r.settle() // the one before
	r.shared, r.read = t, max(r.read, t.shared.read)
}

func (r *recorder) settle() {
	if r.shared != nil {
		r.d.settle(r.l, r.shared)
		r.shared = nil
	}
}

func (r *recorder) pass(p *device.Pass) {
	d, l, a := r.d, r.l, &r.d.args
	target := p.Target.(*texture)
	d.use(l, target, r.n)
	d.to(l, target, stateTarget)
	var last [device.Slots]device.Texture
	for i := range p.Draws {
		if w := &p.Draws[i]; w.Textures != last {
			for _, x := range w.Textures {
				if x != nil {
					t := x.(*texture)
					d.use(l, t, r.n)
					d.to(l, t, stateShader)
				}
			}
			last = w.Textures
		}
	}
	d.flush(l)
	a.output = target.target
	l.call(listSetRenderTargets, 1, uintptr(unsafe.Pointer(&a.output)), 0, 0)
	switch p.Load {
	case device.Clear:
		a.color = p.Color
		l.call(listClearRenderTarget, target.target, uintptr(unsafe.Pointer(&a.color)), 0, 0)
	case device.Discard:
		l.call(listDiscardResource, uintptr(target.image), 0)
	}
	if len(p.Draws) == 0 {
		return
	}
	a.view = viewport{W: float32(target.size.X), H: float32(target.size.Y), MaxDepth: 1}
	l.call(listSetViewports, 1, uintptr(unsafe.Pointer(&a.view)))
	a.size = [4]float32{float32(target.size.X), float32(target.size.Y)}
	l.call(listSetConstants, rootSize, uintptr(len(a.size)), uintptr(unsafe.Pointer(&a.size)), 0)
	r.draws(p, target)
}

func (r *recorder) draws(p *device.Pass, target *texture) {
	d, l, a := r.d, r.l, &r.d.args
	key := pipelineKey{format: target.format}
	var clip image.Rectangle
	var bound *device.Draw // the last one drawn
	for i := range p.Draws {
		w := &p.Draws[i]
		c := w.Clip.Intersect(image.Rectangle{Max: target.size})
		if c.Empty() || w.Count == 0 {
			continue
		}
		if bound == nil || w.Shader != key.shader || w.Blend != key.blend {
			key.shader, key.blend = w.Shader, w.Blend
			l.call(listSetPipeline, uintptr(d.pipelines[key]))
		}
		if bound == nil || w.Textures != bound.Textures {
			r.bind(w.Textures)
		}
		if bound == nil || c != clip {
			clip = c
			a.clip = rect{int32(c.Min.X), int32(c.Min.Y), int32(c.Max.X), int32(c.Max.Y)}
			l.call(listSetScissorRects, 1, uintptr(unsafe.Pointer(&a.clip)))
		}
		l.call(listDrawInstanced, 4, uintptr(w.Count), 0, uintptr(w.First))
		bound = w
	}
}
