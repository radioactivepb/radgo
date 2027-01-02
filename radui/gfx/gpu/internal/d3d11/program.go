//go:build windows

package d3d11

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// d3dCompile is part of Windows since 8.1. It turns HLSL into the bytes that
// all drivers take.
var d3dCompile = win32.NewDLL("d3dcompiler_47.dll").Proc("D3DCompile")

// program is a [device.Program].
type program struct {
	device.Making
	d      *Device
	format device.Format

	// Guarded by d.mu.
	pixel  object
	times  [4]object // queries: whether the clock was steady, the beginning, the end, the pixels drawn
	timing bool      // the queries wait for their answers
	freed  bool
}

func (p *program) Free() {
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	if !p.freed {
		p.release()
		p.d.programs = slices.DeleteFunc(p.d.programs, func(o *program) bool { return o == p })
	}
}

// release lets go of what the program holds. Direct3D keeps what a frame uses
// until it is drawn. d.mu is held.
func (p *program) release() {
	p.freed = true
	p.pixel.release()
	for _, q := range p.times {
		q.release()
	}
	p.pixel, p.times = 0, [4]object{}
}

// NewProgram implements [device.Device].
func (d *Device) NewProgram(code []byte, f device.Format) (device.Program, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	if d.info.Programs != device.HLSL || len(code) == 0 || f != device.BGRA8 && f != device.RGBA16F {
		return nil, errors.New("d3d11: a program that can't be made")
	}
	p := &program{d: d, format: f, Making: device.NewMaking()}
	go func() { p.Finish(p.make(code)) }()
	return p, nil
}

// make compiles the program, which can take seconds and holds up nobody.
func (p *program) make(source []byte) error {
	d := p.d
	code, err := compile(source, "ps_5_0")
	if err != nil {
		return err
	}
	d.life.RLock()
	defer d.life.RUnlock()
	if err := d.Err(); err != nil {
		return err
	}
	var pixel object
	if err := d.dev.try("CreatePixelShader", devCreatePixelShader, uintptr(unsafe.Pointer(&code[0])), uintptr(len(code)), 0, uintptr(unsafe.Pointer(&pixel))); err != nil {
		return d.problem(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p.pixel = pixel
	if p.freed {
		p.release()
		return errors.New("d3d11: the program was freed")
	}
	if err := d.layPrograms(); err != nil {
		p.release()
		return d.problem(err)
	}
	const occlusion, timestamp, timestampDisjoint = 1, 2, 3
	for i, kind := range [...]uint32{timestampDisjoint, timestamp, timestamp, occlusion} {
		desc := [2]uint32{kind}
		if err := d.dev.try("CreateQuery", devCreateQuery, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&p.times[i]))); err != nil {
			p.release()
			return d.problem(err)
		}
	}
	d.programs = append(d.programs, p)
	return nil
}

// programParts is what the programs of apps have in common. As package shade
// says, their numbers are in the constant buffer 0.
type programParts struct {
	vertex   object
	block    object
	samplers [2]object // for textures that end at their edges, and that repeat
}

func (s *programParts) release() {
	for _, o := range []object{s.vertex, s.block, s.samplers[0], s.samplers[1]} {
		o.release()
	}
	*s = programParts{}
}

// A triangle that covers the whole target.
const wholeTarget = `float4 main(uint i : SV_VertexID) : SV_Position { return float4(i == 1 ? 3.0 : -1.0, i == 2 ? 3.0 : -1.0, 0.0, 1.0); }`

// layPrograms makes d.parts the first time. d.mu is held.
func (d *Device) layPrograms() (err error) {
	if d.parts.block != 0 {
		return nil
	}
	defer func() {
		if err != nil {
			d.parts.release()
		}
	}()
	code, err := compile([]byte(wholeTarget), "vs_5_0")
	if err != nil {
		return err
	}
	if err := d.dev.try("CreateVertexShader", devCreateVertexShader, uintptr(unsafe.Pointer(&code[0])), uintptr(len(code)), 0, uintptr(unsafe.Pointer(&d.parts.vertex))); err != nil {
		return err
	}
	const linear, wrap, clamp, never = 0x15, 1, 3, 1
	for i, mode := range [2]uint32{clamp, wrap} {
		desc := samplerDesc{Filter: linear, U: mode, V: mode, W: mode, Anisotropy: 1, Compare: never, MaxLOD: math.MaxFloat32}
		if err := d.dev.try("CreateSamplerState", devCreateSamplerState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&d.parts.samplers[i]))); err != nil {
			return err
		}
	}
	d.parts.block, err = d.newBuffer(bufferDesc{Size: device.MaxBlock, Usage: usageDynamic, Bind: bindConstant, CPU: cpuWrite})
	return err
}

// compile compiles the function main.
func compile(source []byte, model string) ([]byte, error) {
	if err := d3dCompile.Find(); err != nil {
		return nil, err
	}
	const enableStrictness, ieeeStrictness = 1 << 11, 1 << 13
	main, target := []byte("main\x00"), append([]byte(model), 0)
	var code, messages object
	r, _, _ := d3dCompile.Call(uintptr(unsafe.Pointer(&source[0])), uintptr(len(source)), 0, 0, 0,
		uintptr(unsafe.Pointer(&main[0])), uintptr(unsafe.Pointer(&target[0])), enableStrictness|ieeeStrictness, 0,
		uintptr(unsafe.Pointer(&code)), uintptr(unsafe.Pointer(&messages)))
	defer code.release()
	defer messages.release()
	if err := check("D3DCompile", r); err != nil {
		if messages != 0 {
			err = fmt.Errorf("%w: %s", err, bytes.TrimRight(blob(messages), "\x00\r\n"))
		}
		return nil, fmt.Errorf("d3d11: %w", err)
	}
	return slices.Clone(blob(code)), nil
}

// blob returns what an ID3DBlob holds, for as long as it isn't released.
func blob(b object) []byte { return memory(b.call(blobPointer), int(b.call(blobSize))) }

// known is for device.Run.Check. d.mu is held.
func (d *Device) known(p device.Program, f device.Format) bool {
	x, ok := p.(*program)
	return ok && x.d == d && x.Made() && x.pixel != 0 && x.format == f
}

func (d *Device) checkRun(f *device.Frame, r *device.Run) error {
	return r.Check(func(t device.Texture) (bool, error) {
		x, err := d.texture(t)
		if err != nil {
			return false, err
		}
		return x.target != 0, nil
	}, d.known, f.Paints.Len())
}

// run draws with a program. What other draws set once per frame is as before
// when it returns.
func (d *Device) run(o *device.Run, words []byte) error {
	p, target, a := o.Program.(*program), o.Target.(*texture), &d.args
	if err := d.write(d.parts.block, words[o.Block:][:o.Size]); err != nil {
		return err
	}
	timed := !p.timing && p.Begin(target.size, o.Ration)
	if timed {
		p.timing = true
		d.ctx.call(ctxBegin, uintptr(p.times[0]))
		d.ctx.call(ctxEnd, uintptr(p.times[1]))
	}
	// A texture can't be bound to be drawn on and to be read at once.
	a.resource = [resources]object{}
	d.ctx.call(ctxPSSetShaderResources, 0, resources, uintptr(unsafe.Pointer(&a.resource)))
	a.target = target.target
	d.ctx.call(ctxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&a.target)), 0)
	switch o.Load {
	case device.Clear:
		a.color = [4]float32{}
		d.ctx.call(ctxClearRenderTargetView, uintptr(target.target), uintptr(unsafe.Pointer(&a.color)))
	case device.Discard:
		d.ctx.call(ctxDiscardView, uintptr(target.target))
	}
	d.ctx.call(ctxOMSetBlendState, 0, 0, 0xffffffff)
	a.view = viewport{W: float32(target.size.X), H: float32(target.size.Y), MaxDepth: 1}
	d.ctx.call(ctxRSSetViewports, 1, uintptr(unsafe.Pointer(&a.view)))
	a.clip = rect{Right: int32(target.size.X), Bottom: int32(target.size.Y)}
	d.ctx.call(ctxRSSetScissorRects, 1, uintptr(unsafe.Pointer(&a.clip)))
	d.ctx.call(ctxIASetInputLayout, 0)
	d.ctx.call(ctxVSSetShader, uintptr(d.parts.vertex), 0, 0)
	d.ctx.call(ctxPSSetShader, uintptr(p.pixel), 0, 0)
	a.buffer = d.parts.block
	d.ctx.call(ctxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)))
	n := uintptr(len(o.Textures))
	if n > 0 {
		for i, t := range o.Textures {
			a.resource[i] = t.(*texture).view
			a.sampler[i] = d.parts.samplers[o.Repeat>>i&1]
		}
		d.ctx.call(ctxPSSetShaderResources, 0, n, uintptr(unsafe.Pointer(&a.resource)))
		d.ctx.call(ctxPSSetSamplers, 0, n, uintptr(unsafe.Pointer(&a.sampler)))
	}
	if timed {
		d.ctx.call(ctxBegin, uintptr(p.times[3]))
	}
	d.ctx.call(ctxDrawInstanced, 3, 1, 0, 0)
	if timed {
		d.ctx.call(ctxEnd, uintptr(p.times[3]))
		d.ctx.call(ctxEnd, uintptr(p.times[2]))
		d.ctx.call(ctxEnd, uintptr(p.times[0]))
	}
	d.ctx.call(ctxIASetInputLayout, uintptr(d.layout))
	d.ctx.call(ctxVSSetShader, uintptr(d.vertex), 0, 0)
	a.buffer = d.sizes
	d.ctx.call(ctxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)))
	return nil
}

// readTimes notes how long programs took whose frames are drawn. d.mu is held.
func (d *Device) readTimes() {
	a := &d.args
	get := func(q object, n uintptr) bool {
		const dontFlush = 1
		return d.ctx.call(ctxGetData, uintptr(q), uintptr(unsafe.Pointer(&a.answer)), n, dontFlush) == 0
	}
	for _, p := range d.programs {
		if !p.timing || !get(p.times[0], 16) {
			continue
		}
		perSecond, unsteady := a.answer[0], uint32(a.answer[1]) != 0
		var at [2]uint64
		ok := !unsteady && perSecond != 0
		for i := range at {
			ok = ok && get(p.times[1+i], 8)
			at[i] = a.answer[0]
		}
		ok = ok && get(p.times[3], 8)
		drawn := a.answer[0]
		took := time.Duration(0)
		if ok && at[1] >= at[0] {
			took = device.Ticks(at[1]-at[0], float64(time.Second)/float64(perSecond))
		}
		p.Timed(took, drawn)
		p.timing = false
	}
}
