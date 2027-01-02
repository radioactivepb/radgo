//go:build arm64

package metal

import (
	"errors"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// program is a [device.Program].
type program struct {
	device.Making
	d      *Device
	format device.Format

	// Guarded by d.mu.
	pipeline objc.ID
	timed    objc.ID // the MTLCommandBuffer of the run that is being timed, or 0
	serial   uint64  // of the frame that it belongs to
	freed    bool
}

func (p *program) Free() {
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	if !p.freed {
		p.release()
		p.d.programs = slices.DeleteFunc(p.d.programs, func(o *program) bool { return o == p })
	}
}

// release lets go of what the program holds. Command buffers keep what they
// use. d.mu is held.
func (p *program) release() {
	p.freed = true
	pooled(func() {
		p.pipeline.Release()
		p.timed.Release()
	})
	p.pipeline, p.timed = 0, 0
}

// NewProgram implements [device.Device].
func (d *Device) NewProgram(code []byte, f device.Format) (device.Program, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	if len(code) == 0 || f != device.BGRA8 && f != device.RGBA16F {
		return nil, errors.New("metal: a program that can't be made")
	}
	p := &program{d: d, format: f, Making: device.NewMaking()}
	go func() { p.Finish(p.make(string(code))) }()
	return p, nil
}

// make compiles the program, which can take seconds and holds up nobody. The
// compiler is a process of the system's.
func (p *program) make(text string) (err error) {
	d := p.d
	if err := d.layPrograms(); err != nil {
		return err
	}
	var pipeline objc.ID
	pooled(func() {
		var lib objc.ID
		if lib, err = library(d.card, text); err != nil {
			return
		}
		defer lib.Release()
		fs := functions{fragment: lib.Send("newFunctionWithName:", objc.String("effect"))}
		if fs.fragment == 0 {
			err = errors.New("metal: the program has no function named effect")
			return
		}
		defer fs.fragment.Release()
		d.mu.Lock()
		fs.vertex = d.parts.vertex.Retain() // Close may come
		d.mu.Unlock()
		defer fs.vertex.Release()
		pipeline, err = newPipeline(d.card, fs, pipelineKey{blend: device.Replace, format: p.format})
	})
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p.pipeline = pipeline
	if p.freed || d.released {
		p.release()
		return errors.New("metal: the program was freed, or the device closed")
	}
	d.programs = append(d.programs, p)
	return nil
}

// programParts is what the programs of apps have in common.
type programParts struct {
	vertex   objc.ID
	samplers [2]objc.ID // for textures that end at their edges, and that repeat
}

func (s *programParts) release() {
	s.vertex.Release()
	s.samplers[0].Release()
	s.samplers[1].Release()
	*s = programParts{}
}

// A triangle that covers the whole target.
const wholeTarget = `#include <metal_stdlib>
using namespace metal;
vertex float4 whole(uint i [[vertex_id]]) { return float4(i == 1 ? 3.0 : -1.0, i == 2 ? 3.0 : -1.0, 0.0, 1.0); }`

// layPrograms makes d.parts the first time.
func (d *Device) layPrograms() (err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return err
	}
	if d.parts.vertex != 0 {
		return nil
	}
	pooled(func() {
		var lib objc.ID
		if lib, err = library(d.card, wholeTarget); err != nil {
			return
		}
		defer lib.Release()
		d.parts.vertex = lib.Send("newFunctionWithName:", objc.String("whole"))
		const linear, clamp, repeat = 1, 0, 2
		for i, mode := range [2]int{clamp, repeat} {
			o := objc.New("MTLSamplerDescriptor")
			for _, set := range []string{"setMinFilter:", "setMagFilter:"} {
				o.Send(set, linear)
			}
			for _, set := range []string{"setSAddressMode:", "setTAddressMode:"} {
				o.Send(set, mode)
			}
			d.parts.samplers[i] = d.card.Send("newSamplerStateWithDescriptor:", o)
			o.Release()
		}
		if d.parts.vertex == 0 || d.parts.samplers[0] == 0 || d.parts.samplers[1] == 0 {
			d.parts.release()
			err = ErrMemory
		}
	})
	return err
}

// known is for device.Run.Check. d.mu is held.
func (d *Device) known(p device.Program, f device.Format) bool {
	x, ok := p.(*program)
	return ok && x.d == d && x.Made() && x.pipeline != 0 && x.format == f
}

// split commits what is recorded so far and goes on in a new command buffer.
// The card draws them in this order.
func (r *recorder) split() error {
	c, s := &r.d.call, &r.d.sel
	r.endBlit()
	r.before = append(r.before, c.msg(r.buffer, s.Retain))
	c.msg(r.buffer, s.Commit)
	if r.buffer = c.msg(r.d.queue, s.CommandBuffer); r.buffer == 0 {
		return r.d.fail(errors.New("no command buffer"))
	}
	return nil
}

// A queue has room for 64 command buffers that aren't done. The next one is
// waited for without a limit, so timing programs leaves enough for the last
// one of each frame.
const maxBefore = 64 - (maxFlying + extra)

// roomy reports whether the queue has room for two splits. d.mu is held.
func (r *recorder) roomy() bool {
	n := len(r.before) + 2
	for _, f := range r.d.flying {
		n += len(f.ticket.before)
	}
	return n <= maxBefore
}

// run draws with a program. One that is timed gets a command buffer of its
// own, since that is what Metal says the times of.
func (r *recorder) run(o *device.Run) error {
	r.endBlit()
	d, c, s := r.d, &r.d.call, &r.d.sel
	p, target := o.Program.(*program), o.Target.(*texture)
	timed := p.timed == 0 && r.roomy() && p.Begin(target.size)
	if timed {
		if err := r.split(); err != nil {
			return err
		}
	}
	desc := c.msg(objc.Class("MTLRenderPassDescriptor"), s.PassDescriptor)
	a := c.msg(c.msg(desc, s.ColorAttachments), s.At, 0)
	c.msg(a, s.SetTexture, uintptr(target.image))
	c.msg(a, s.SetLoadAction, loadDontCare)
	c.msg(a, s.SetStoreAction, storeStore)
	e := c.msg(r.buffer, s.RenderEncoder, uintptr(desc))
	if e == 0 {
		return d.fail(errors.New("no encoder for a program"))
	}
	c.msg(e, s.SetPipeline, uintptr(p.pipeline))
	c.msg(e, s.SetFragmentBuffer, uintptr(r.f.buffers[paints]), uintptr(o.Block), 0)
	for i, t := range o.Textures {
		c.msg(e, s.SetFragmentTexture, uintptr(t.(*texture).image), uintptr(i))
		c.msg(e, s.SetFragmentSampler, uintptr(d.parts.samplers[o.Repeat>>i&1]), uintptr(i))
	}
	c.msg(e, s.Draw, triangle, 0, 3, 1, 0)
	c.msg(e, s.EndEncoding)
	if timed {
		p.timed, p.serial = c.msg(r.buffer, s.Retain), d.serial+1
		return r.split()
	}
	return nil
}

// readTimes reads how long programs took in the frames that are done, up to
// the given one. Those went well. d.mu is held.
func (d *Device) readTimes(done uint64) {
	for _, p := range d.programs {
		if p.timed == 0 || p.serial > done {
			continue
		}
		pooled(func() {
			took := time.Duration((p.timed.SendFloat("GPUEndTime") - p.timed.SendFloat("GPUStartTime")) * float64(time.Second))
			if took < 0 || took > time.Minute { // nonsense
				took = 0
			}
			p.Timed(took)
			p.timed.Release()
			p.timed = 0
		})
	}
}
