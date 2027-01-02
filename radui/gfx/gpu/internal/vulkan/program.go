//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// A driver can take seconds to make a program that an app has written, and
// may crash over it. The helper makes one call at a time, so all windows would
// wait for that. Programs are therefore made in a second helper, the maker,
// which has the card open as well. What its driver made comes back as the data
// of a pipeline cache, with which the driver in the first helper has the program
// at once. A driver that doesn't take the data finds the program in its cache
// on disk, or makes it again.

// program is a [device.Program].
type program struct {
	device.Making
	d      *Device
	format device.Format

	// Guarded by d.mu.
	pipeline uint64
	queries  uint64 // a pool of two times
	counts   uint64 // a pool of one number: the pixels drawn
	timed    uint64 // the serial of the frame that has written them, or 0
	last     uint64 // serial of the last frame that uses it
	freed    bool
}

func (p *program) Free() {
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	if !p.freed {
		p.freed = true
		p.release()
	}
}

// release has what the program holds destroyed. d.mu is held.
func (p *program) release() {
	d := p.d
	d.dying = append(d.dying, dead{serial: p.last, pipeline: p.pipeline, queries: [2]uint64{p.queries, p.counts}})
	p.pipeline, p.queries, p.counts = 0, 0, 0
	d.programs = slices.DeleteFunc(d.programs, func(o *program) bool { return o == p })
}

// NewProgram implements [device.Device].
func (d *Device) NewProgram(code []byte, f device.Format) (device.Program, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	if d.info.Programs != device.SPIRV || len(code) == 0 || len(code)%4 != 0 || f != device.BGRA8 && f != device.RGBA16F {
		return nil, errors.New("vulkan: a program that can't be made")
	}
	p := &program{d: d, format: f, Making: device.NewMaking()}
	go func() {
		cache, err := d.maker.make(code, f, func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			return !p.freed
		})
		if err == nil {
			err = p.take(code, cache)
		}
		p.Finish(err)
	}()
	return p, nil
}

var errFreed = errors.New("vulkan: the program was freed")

// take makes the pipeline from what the maker's driver said.
func (p *program) take(code, cache []byte) error {
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.freed {
		return errFreed
	}
	if err := d.Err(); err != nil {
		return err
	}
	if err := d.layEffects(); err != nil {
		return d.problem(err)
	}
	pipeline, _, err := d.effectPipeline(code, p.format, cache, false)
	if err != nil {
		return d.problem(err)
	}
	p.pipeline = pipeline
	b := d.p.NewBatch()
	defer b.Free()
	var pools [2]*uint64
	for i, info := range [2]queryPoolCreateInfo{
		{SType: 11, QueryType: 2, QueryCount: 2}, // times
		{SType: 11, QueryType: 0, QueryCount: 1}, // pixels
	} {
		ip, to := chelper.New[queryPoolCreateInfo](b)
		*to = info
		var hp ptr
		hp, pools[i] = chelper.New[uint64](b)
		b.Call(d.dv.CreateQueryPool, d.dev, uint64(ip), 0, uint64(hp)).Check()
	}
	if err := d.run(b, 0); err != nil {
		p.release()
		return d.problem(err)
	}
	p.queries, p.counts = *pools[0], *pools[1]
	d.programs = append(d.programs, p)
	return nil
}

// effectLayout is what the programs of apps find where, as package shade says:
// their numbers in binding 0, and textures with samplers in those from 1 on.
type effectLayout struct {
	layout   uint64
	vertex   uint64
	samplers [2]uint64 // for textures that end at their edges, and that repeat
}

// layEffects makes d.effects the first time.
func (d *Device) layEffects() error {
	if d.effects.layout != 0 {
		return nil
	}
	b := d.p.NewBatch()
	defer b.Free()
	bp, binds := chelper.Slice[descriptorSetLayoutBinding](b, 1+device.MaxTextures)
	for i := range binds {
		binds[i] = descriptorSetLayoutBinding{
			Binding: uint32(i), DescriptorType: descriptorSamplerImage, DescriptorCount: 1, StageFlags: shaderFragment,
		}
	}
	binds[0].DescriptorType = descriptorUniformBuffer
	sp, set := chelper.New[descriptorSetLayoutCreateInfo](b)
	*set = descriptorSetLayoutCreateInfo{SType: 32, Flags: pushDescriptor, BindingCount: uint32(len(binds)), PBindings: bp}
	setP, _ := chelper.New[uint64](b)
	b.Call(d.dv.CreateDescriptorSetLayout, d.dev, uint64(sp), 0, uint64(setP)).Check()
	lp, layout := chelper.New[pipelineLayoutCreateInfo](b)
	*layout = pipelineLayoutCreateInfo{SType: 30, SetLayoutCount: 1, PSetLayouts: setP}
	layP, layH := chelper.New[uint64](b)
	b.Call(d.dv.CreatePipelineLayout, d.dev, uint64(lp), 0, uint64(layP)).Check()
	var samplers [2]*uint64
	for i, mode := range [2]uint32{2, 0} { // to the edge, repeat
		ip, info := chelper.New[samplerCreateInfo](b)
		*info = samplerCreateInfo{SType: 31, MagFilter: 1, MinFilter: 1, AddressModeU: mode, AddressModeV: mode, AddressModeW: mode}
		var hp ptr
		hp, samplers[i] = chelper.New[uint64](b)
		b.Call(d.dv.CreateSampler, d.dev, uint64(ip), 0, uint64(hp)).Check()
	}
	code, err := compiled.ReadFile("shaders/program.vert.spv")
	if err != nil {
		return err
	}
	vertex := d.module(b, code)
	if err := d.run(b, 0); err != nil {
		return err
	}
	d.effects = effectLayout{layout: *layH, vertex: *vertex, samplers: [2]uint64{*samplers[0], *samplers[1]}}
	return nil
}

// module adds the call that makes a shader's module.
func (d *Device) module(b *chelper.Batch, code []byte) *uint64 {
	mp, m := chelper.New[shaderModuleCreateInfo](b)
	*m = shaderModuleCreateInfo{SType: 16, CodeSize: uint64(len(code)), PCode: b.Bytes(code)}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateShaderModule, d.dev, uint64(mp), 0, uint64(hp)).Check()
	return h
}

// maxCache is the most that a driver may say about one program.
const maxCache = 32 << 20

// effectPipeline has the driver make a program, from the data of a cache if
// there are any. If asked it returns such data.
func (d *Device) effectPipeline(code []byte, f device.Format, cache []byte, ask bool) (pipeline uint64, data []byte, err error) {
	b := d.p.NewBatch()
	defer b.Free()
	module := d.module(b, code)
	cp, c := chelper.New[pipelineCacheCreateInfo](b)
	*c = pipelineCacheCreateInfo{SType: 17}
	if len(cache) > 0 {
		c.InitialDataSize, c.PInitialData = uint64(len(cache)), b.Bytes(cache)
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreatePipelineCache, d.dev, uint64(cp), 0, uint64(hp)).Check()
	if err := d.run(b, len(code)+len(cache)); err != nil {
		return 0, nil, err
	}
	pipeline, err = d.makePipeline(b, pipelineParts{
		modules: [2]uint64{d.effects.vertex, *module}, layout: d.effects.layout, cache: *h, blend: device.Replace, format: f,
	})
	if err == nil && ask {
		data, err = d.cacheData(b, *h)
	}
	if d.p.Err() == nil {
		b.Reset()
		b.Call(d.dv.DestroyPipelineCache, d.dev, *h, 0)
		b.Call(d.dv.DestroyShaderModule, d.dev, *module, 0)
		if e := d.run(b, 0); err == nil {
			err = e
		}
	}
	return pipeline, data, err
}

func (d *Device) cacheData(b *chelper.Batch, cache uint64) ([]byte, error) {
	np, n := chelper.New[uint64](b)
	b.Call(d.dv.GetPipelineCacheData, d.dev, cache, uint64(np), 0).Check()
	if err := d.run(b, 0); err != nil {
		return nil, err
	}
	size := *n
	if size == 0 || size > maxCache {
		return nil, nil // it goes without
	}
	mem, err := d.p.Alloc(int(size))
	if err != nil {
		return nil, nil
	}
	defer mem.Free()
	b.Call(d.dv.GetPipelineCacheData, d.dev, cache, uint64(np), uint64(mem.Ptr)).Check()
	if err := d.run(b, int(size)); err != nil {
		return nil, err
	}
	return slices.Clone(mem.Data[:min(*n, size)]), nil
}

// maker makes programs in a helper of its own, one at a time. That is closed
// when no program was wanted for a while.
type maker struct {
	of *Device

	busy   atomic.Pointer[Device] // is making something
	closed atomic.Bool

	mu      sync.Mutex
	d       *Device // or nil
	resting *time.Timer
}

const (
	makerRest = 10 * time.Second
	// A driver that takes longer for a program hangs, or as good as that.
	makingTime = 30 * time.Second
)

// make makes a program when those before it are done, if it is still wanted
// then, and returns the data of its cache. Who tries out one effect after the
// other shouldn't have to wait for all of them.
func (m *maker) make(code []byte, f device.Format, wanted func() bool) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() {
		return nil, errClosed
	}
	if !wanted() {
		return nil, errFreed
	}
	if m.resting != nil {
		m.resting.Stop()
	}
	if m.d == nil || m.d.Err() != nil {
		if m.d != nil {
			m.d.Close()
			m.d = nil
		}
		o := m.of.options
		o.Name, o.id, o.maker = m.of.info.Name, m.of.info.Card, true
		d, err := Open(o)
		if err != nil {
			return nil, fmt.Errorf("the second helper: %w", err)
		}
		d.lim.pipeline = makingTime
		m.d = d
	}
	m.busy.Store(m.d)
	defer m.busy.Store(nil)
	if m.closed.Load() {
		m.d.fail(errClosed)
	}
	pipeline, data, err := m.d.effectPipeline(code, f, nil, true)
	if err == nil {
		m.d.destroy(m.d.batch, dead{pipeline: pipeline})
		err = m.d.run(m.d.batch, 0)
		m.d.batch.Reset()
	}
	if err != nil {
		// Whatever it was, the next program begins with a new driver.
		m.d.Close()
		m.d = nil
		return nil, fmt.Errorf("vulkan: the driver can't make the program: %w", err)
	}
	m.resting = time.AfterFunc(makerRest, m.rest)
	return data, nil
}

func (m *maker) rest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.d != nil {
		m.d.Close()
		m.d = nil
	}
}

// close ends the helper, also in the middle of a program.
func (m *maker) close() {
	m.closed.Store(true)
	if d := m.busy.Load(); d != nil {
		d.fail(errClosed)
	}
	go m.rest() // which waits until it has noticed
}

// known is for device.Run.Check. d.mu is held.
func (d *Device) known(p device.Program, f device.Format) bool {
	x, ok := p.(*program)
	return ok && x.d == d && x.pipeline != 0 && x.queries != 0 && !x.freed && x.format == f
}

// checkRun finds the mistakes in a run.
func (f *frame) checkRun(r *device.Run) error {
	return r.Check(func(t device.Texture) (bool, error) {
		x, err := f.add(t)
		if err != nil {
			return false, err
		}
		return x.target && !x.shared, nil
	}, f.d.known, f.f.Paints.Len())
}

// run draws with a program.
func (r *recorder) run(o *device.Run) {
	d, b, cb := r.d, r.b, r.f.cb
	p, target := o.Program.(*program), o.Target.(*texture)
	for _, t := range o.Textures {
		t := t.(*texture)
		r.want(t, t.sampled())
	}
	if o.Load != device.Keep {
		target.use.layout = layoutUndefined // what it holds isn't needed
	}
	r.want(target, useTarget)
	r.flush()
	if p.last < d.serial+1 {
		p.last = d.serial + 1
	}
	timed := p.timed == 0 && p.Begin(target.size, o.Ration)
	if timed {
		p.timed = d.serial + 1
		r.f.timed = append(r.f.timed, p)
		b.Call(d.dv.CmdResetQueryPool, cb, p.queries, 0, 2)
		b.Call(d.dv.CmdResetQueryPool, cb, p.counts, 0, 1)
		b.Call(d.dv.CmdWriteTimestamp, cb, stageBottom, p.queries, 0)
	}
	r.begin(target, o.Load, [4]float32{})
	b.Call(d.dv.CmdBindPipeline, cb, 0, p.pipeline)
	sp, s := chelper.New[rect2D](b)
	*s = rect2D{Width: uint32(target.size.X), Height: uint32(target.size.Y)}
	b.Call(d.dv.CmdSetScissor, cb, 0, 1, uint64(sp))

	wp, writes := chelper.Slice[writeDescriptorSet](b, 1+len(o.Textures))
	bp, buf := chelper.New[descriptorBufferInfo](b)
	*buf = descriptorBufferInfo{Buffer: r.f.staging.handle, Offset: uint64(r.at[1] + o.Block), Range: uint64(o.Size)}
	writes[0] = writeDescriptorSet{SType: 35, DescriptorCount: 1, DescriptorType: descriptorUniformBuffer, PBufferInfo: bp}
	for i, t := range o.Textures {
		t := t.(*texture)
		ip, img := chelper.New[descriptorImageInfo](b)
		*img = descriptorImageInfo{Sampler: d.effects.samplers[o.Repeat>>i&1], ImageView: t.view, ImageLayout: t.sampled().layout}
		writes[1+i] = writeDescriptorSet{SType: 35, DstBinding: uint32(1 + i), DescriptorCount: 1, DescriptorType: descriptorSamplerImage, PImageInfo: ip}
	}
	b.Call(d.dv.CmdPushDescriptorSetKHR, cb, 0, d.effects.layout, 0, uint64(len(writes)), uint64(wp))
	const precise = 1
	if timed {
		b.Call(d.dv.CmdBeginQuery, cb, p.counts, 0, precise)
	}
	b.Call(d.dv.CmdDraw, cb, 3, 1, 0, 0)
	if timed {
		b.Call(d.dv.CmdEndQuery, cb, p.counts, 0)
	}
	b.Call(d.dv.CmdEndRendering, cb)
	if timed {
		b.Call(d.dv.CmdWriteTimestamp, cb, stageBottom, p.queries, 1)
	}
}

// readTimes reads how long programs took in frames that are done. d.mu is
// held.
func (d *Device) readTimes(done uint64) error {
	b := d.batch
	type asked struct {
		p     *program
		times []uint64
		drawn *uint64
		said  [2]chelper.Result
	}
	var list []asked
	for _, p := range d.programs {
		if p.timed == 0 || p.timed > done {
			continue
		}
		tp, times := chelper.Slice[uint64](b, 2)
		const wide = 1 // VK_QUERY_RESULT_64_BIT
		dp, drawn := chelper.New[uint64](b)
		said := [2]chelper.Result{
			b.Call(d.dv.GetQueryPoolResults, d.dev, p.queries, 0, 2, 16, uint64(tp), 8, wide).Check(),
			b.Call(d.dv.GetQueryPoolResults, d.dev, p.counts, 0, 1, 8, uint64(dp), 8, wide).Check(),
		}
		list = append(list, asked{p, times, drawn, said})
	}
	if err := d.run(b, 0); err != nil {
		return err
	}
	for _, a := range list {
		took := device.Ticks((a.times[1]-a.times[0])&d.timeMask, float64(d.tick))
		if a.said[0].Int32() != 0 || a.said[1].Int32() != 0 { // not ready
			took = 0
		}
		a.p.Timed(took, *a.drawn)
		a.p.timed = 0
	}
	return nil
}
