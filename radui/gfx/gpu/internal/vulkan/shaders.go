//go:build linux && (amd64 || arm64)

package vulkan

import (
	"embed"
	"errors"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

//go:embed shaders/*.spv
var compiled embed.FS

// shaders are the files of the vertex and the fragment shader.
var shaders = [device.NumShaders][2]string{
	device.Paint:     {"paint.vert", "paint.frag"},
	device.Composite: {"paint.vert", "composite.frag"},
	device.PaintLCD:  {"paint.vert", "paint_lcd.frag"},
	device.Effects:   {"paint.vert", "effects.frag"},
	device.Video:     {"paint.vert", "video.frag"},
	device.Encode:    {"paint.vert", "encode.frag"},
}

type pipelineKey struct {
	shader device.Shader
	blend  device.Blend
	format device.Format
}

var formats = [device.NumFormats]uint32{
	device.R8: formatR8, device.BGRA8: formatBGRA8, device.RG8: formatRG8, device.R16: formatR16, device.RG16: formatRG16,
	device.RGBA16F: formatRGBA16F,
}

var factors = [device.NumFactors]uint32{
	device.Zero: 0, device.One: 1, device.SrcAlpha: 6, device.OneMinusSrcAlpha: 7,
	device.DstAlpha: 8, device.OneMinusDstAlpha: 9, device.OneMinusSrc1Color: 16,
}

// pushConstants is the block that all shaders share.
type pushConstants struct {
	Target [2]float32 // size of the target
	Args   [6]uint32
}

const pushSize = 32

// usualPipelines are the pipelines of all that package paint draws. Open
// makes them: it runs in the background, while a frame that waits for a
// pipeline holds up the app, and some drivers take long to make one.
func usualPipelines(dualSource bool, f device.Format) []pipelineKey {
	const none, src, dst = device.Zero, device.SrcAlpha, device.DstAlpha
	const one, noSrc, noDst = device.One, device.OneMinusSrcAlpha, device.OneMinusDstAlpha
	// The blend modes that the card can blend.
	var ks []pipelineKey
	for _, b := range []device.Blend{
		device.Over, device.Replace, {Src: dst, Dst: none}, {Src: noDst, Dst: none}, {Src: dst, Dst: noSrc},
		{Src: noDst, Dst: one}, {Src: none, Dst: src}, {Src: none, Dst: noSrc}, {Src: noDst, Dst: src},
		{Src: noDst, Dst: noSrc}, {Src: one, Dst: one},
	} {
		ks = append(ks, pipelineKey{device.Paint, b, f})
	}
	ks = append(ks, pipelineKey{device.Composite, device.Replace, f}, pipelineKey{device.Video, device.Over, f})
	if f == device.RGBA16F {
		ks = append(ks, pipelineKey{device.Encode, device.Replace, f})
	} else { // the results of effects are never floats
		ks = append(ks, pipelineKey{device.Effects, device.Replace, f})
	}
	if dualSource {
		ks = append(ks, pipelineKey{device.PaintLCD, device.Blend{Src: one, Dst: device.OneMinusSrc1Color}, f})
	}
	return ks
}

// Prepare makes the pipelines that frames need to draw on targets of another
// format than BGRA8. It takes as long as the driver does, but frames can be
// drawn meanwhile.
func (d *Device) Prepare(f device.Format) error {
	for _, k := range usualPipelines(d.info.DualSource, f) {
		if err := d.prepareOne(k); err != nil {
			return err
		}
	}
	return nil
}

func (d *Device) prepareOne(k pipelineKey) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return err
	}
	b := d.p.NewBatch()
	defer b.Free()
	if _, err := d.pipeline(b, k); err != nil {
		return d.problem(err)
	}
	return nil
}

// pipeline returns the pipeline for k. Making one can take the driver
// long, so the usual ones are made by Open.
func (d *Device) pipeline(b *chelper.Batch, k pipelineKey) (uint64, error) {
	if h, ok := d.pipelines[k]; ok {
		return h, nil
	}
	if k.shader >= device.NumShaders || k.blend.Src >= device.NumFactors || k.blend.Dst >= device.NumFactors || int(k.format) >= len(formats) {
		return 0, errors.New("vulkan: no such pipeline")
	}
	h, err := d.makePipeline(b, pipelineParts{modules: d.modules[k.shader], layout: d.layout, blend: k.blend, format: k.format})
	if err == nil {
		d.pipelines[k] = h
	}
	return h, err
}

// pipelineParts is what one pipeline has and another hasn't.
type pipelineParts struct {
	modules [2]uint64 // of the vertex and the fragment shader
	layout  uint64
	cache   uint64 // or 0
	blend   device.Blend
	format  device.Format
}

// makePipeline has the driver make a pipeline.
func (d *Device) makePipeline(b *chelper.Batch, k pipelineParts) (uint64, error) {
	entry := b.String("main")
	stp, stages := chelper.Slice[pipelineShaderStageCreateInfo](b, 2)
	stages[0] = pipelineShaderStageCreateInfo{SType: 18, Stage: shaderVertex, Module: k.modules[0], PName: entry}
	stages[1] = pipelineShaderStageCreateInfo{SType: 18, Stage: shaderFragment, Module: k.modules[1], PName: entry}
	vip, vi := chelper.New[pipelineVertexInputStateCreateInfo](b)
	vi.SType = 19
	iap, ia := chelper.New[pipelineInputAssemblyStateCreateInfo](b)
	*ia = pipelineInputAssemblyStateCreateInfo{SType: 20, Topology: 4} // triangle strip
	vpp, vp := chelper.New[pipelineViewportStateCreateInfo](b)
	*vp = pipelineViewportStateCreateInfo{SType: 22, ViewportCount: 1, ScissorCount: 1}
	rsp, rs := chelper.New[pipelineRasterizationStateCreateInfo](b)
	*rs = pipelineRasterizationStateCreateInfo{SType: 23, LineWidth: 1}
	msp, ms := chelper.New[pipelineMultisampleStateCreateInfo](b)
	*ms = pipelineMultisampleStateCreateInfo{SType: 24, RasterizationSamples: 1}
	atp, at := chelper.New[pipelineColorBlendAttachmentState](b)
	src, dst := factors[k.blend.Src], factors[k.blend.Dst]
	*at = pipelineColorBlendAttachmentState{
		SrcColorBlendFactor: src, DstColorBlendFactor: dst, SrcAlphaBlendFactor: src, DstAlphaBlendFactor: dst, ColorWriteMask: 15,
	}
	if k.blend != device.Replace {
		at.BlendEnable = 1
	}
	cbp, cb := chelper.New[pipelineColorBlendStateCreateInfo](b)
	*cb = pipelineColorBlendStateCreateInfo{SType: 26, AttachmentCount: 1, PAttachments: atp}
	dlp, dl := chelper.Slice[uint32](b, 2)
	dl[0], dl[1] = 0, 1 // viewport, scissor
	dyp, dy := chelper.New[pipelineDynamicStateCreateInfo](b)
	*dy = pipelineDynamicStateCreateInfo{SType: 27, DynamicStateCount: 2, PDynamicStates: dlp}
	fmp, fm := chelper.New[uint32](b)
	*fm = formats[k.format]
	rip, ri := chelper.New[pipelineRenderingCreateInfo](b)
	*ri = pipelineRenderingCreateInfo{SType: 1000044002, ColorAttachmentCount: 1, PColorAttachmentFormats: fmp}
	ip, info := chelper.New[graphicsPipelineCreateInfo](b)
	*info = graphicsPipelineCreateInfo{
		SType: 28, PNext: rip, StageCount: 2, PStages: stp, PVertexInputState: vip, PInputAssemblyState: iap,
		PViewportState: vpp, PRasterizationState: rsp, PMultisampleState: msp, PColorBlendState: cbp, PDynamicState: dyp,
		Layout: k.layout, BasePipelineIndex: -1,
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateGraphicsPipelines, d.dev, k.cache, 1, uint64(ip), 0, uint64(hp)).Check()
	b.Timeout = d.lim.pipeline
	if err := b.Run(); err != nil {
		return 0, err
	}
	return *h, nil
}
