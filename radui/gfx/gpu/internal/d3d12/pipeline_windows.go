//go:build amd64 || arm64

package d3d12

import (
	"runtime"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11/shaders"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// copying is a shader of the device's own, for copies to targets.
const copying = device.NumShaders

var pixelShaders = [copying + 1]string{
	device.Paint: "paint.frag", device.Composite: "composite.frag", device.PaintLCD: "paint_lcd.frag", device.Effects: "effects.frag",
	device.Video: "video.frag",
	copying:      "copy.frag",
}

type pipelineKey struct {
	shader device.Shader
	blend  device.Blend
	format device.Format
}

// usualPipelines are the pipelines of all that package paint draws. Open
// makes them: it runs in the background, while a frame that waits for a
// pipeline holds up the app, and some drivers take long to make one.
func usualPipelines() []pipelineKey {
	const none, src, dst = device.Zero, device.SrcAlpha, device.DstAlpha
	const one, noSrc, noDst = device.One, device.OneMinusSrcAlpha, device.OneMinusDstAlpha
	// The blend modes that the card can blend. Targets are all BGRA8.
	var ks []pipelineKey
	for _, b := range []device.Blend{
		device.Over, device.Replace, {Src: dst, Dst: none}, {Src: noDst, Dst: none}, {Src: dst, Dst: noSrc},
		{Src: noDst, Dst: one}, {Src: none, Dst: src}, {Src: none, Dst: noSrc}, {Src: noDst, Dst: src},
		{Src: noDst, Dst: noSrc}, {Src: one, Dst: one},
	} {
		ks = append(ks, pipelineKey{device.Paint, b, device.BGRA8})
	}
	return append(ks,
		pipelineKey{device.Composite, device.Replace, device.BGRA8}, pipelineKey{device.Effects, device.Replace, device.BGRA8},
		pipelineKey{device.Video, device.Over, device.BGRA8},
		pipelineKey{device.PaintLCD, device.Blend{Src: one, Dst: device.OneMinusSrc1Color}, device.BGRA8},
		pipelineKey{copying, device.Replace, device.BGRA8})
}

// The parameters of all pipelines, in the order of the root signature.
const (
	rootSize  = iota // the target's size, for the vertex shader; or for copy.vert the way to the source
	rootTable        // the resources
)

// resources is how many of the pixel shader's slots are used: the textures
// and the words. The words are in the table too, though a buffer could do
// without a descriptor: only with one does the card check that a shader stays
// inside. The compiler has them read ahead of an if at any place at all.
const resources = device.Slots + 1

func (d *Device) newPipelines() error {
	if err := d.newRoot(); err != nil {
		return err
	}
	for _, k := range usualPipelines() {
		if _, err := d.pipeline(k); err != nil {
			return err
		}
	}
	return nil
}

func (d *Device) newRoot() error {
	const table, constants = 0, 1 // kinds of parameters
	const vertex, pixel = 1, 5    // who sees them
	ranges := &descriptorRange{N: resources}
	params := &[...]rootParameter{
		rootSize:  {Type: constants, C: 4, Visibility: vertex},
		rootTable: {Type: table, A: 1, C: uintptr(unsafe.Pointer(ranges)), Visibility: pixel},
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(ranges)
	pin.Pin(params)
	const inputLayout, noOtherShaders = 1, 0x4 | 0x8 | 0x10
	desc := rootSignatureDesc{N: uint32(len(params)), Parameters: uintptr(unsafe.Pointer(params)), Flags: inputLayout | noOtherShaders}
	var blob, message object
	const version1 = 1
	r, _, _ := serializeRootSignature.Call(uintptr(unsafe.Pointer(&desc)), version1, uintptr(unsafe.Pointer(&blob)), uintptr(unsafe.Pointer(&message)))
	message.release()
	if err := check("D3D12SerializeRootSignature", r); err != nil {
		return err
	}
	defer blob.release()
	return d.dev.try("CreateRootSignature", devCreateRootSignature, 0, blob.call(blobPointer), blob.call(blobSize),
		uintptr(unsafe.Pointer(&idRootSignature)), uintptr(unsafe.Pointer(&d.root)))
}

// The factors for colours, and for the alpha, where Direct3D doesn't take
// those of a colour.
var factors = [device.NumFactors][2]uint32{
	device.Zero: {1, 1}, device.One: {2, 2}, device.SrcAlpha: {5, 5}, device.OneMinusSrcAlpha: {6, 6},
	device.DstAlpha: {7, 7}, device.OneMinusDstAlpha: {8, 8}, device.OneMinusSrc1Color: {17, 19},
}

var instanceName = [...]byte{'I', 'N', 'S', 'T', 'A', 'N', 'C', 'E', 0}

// pipeline returns the pipeline for k, and makes it the first time.
func (d *Device) pipeline(k pipelineKey) (object, error) {
	if x, ok := d.pipelines[k]; ok {
		return x, nil
	}
	vertex, words := "paint.vert", device.InstanceSize/4
	if k.shader == copying {
		vertex, words = "copy.vert", 0 // a frame of copies has no instances
	}
	vs, err := shaders.Compiled(vertex)
	if err != nil {
		return 0, err
	}
	ps, err := shaders.Compiled(pixelShaders[k.shader])
	if err != nil {
		return 0, err
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&vs[0])
	pin.Pin(&ps[0])
	pin.Pin(&instanceName)
	// The six words of a device.Instance.
	elements := new([device.InstanceSize / 4]inputElement)
	for i := range elements {
		elements[i] = inputElement{
			Name: uintptr(unsafe.Pointer(&instanceName)), Index: uint32(i), Format: formatR32UInt, Offset: uint32(4 * i), Class: 1, N: 1,
		}
	}
	pin.Pin(elements)
	desc := &pipelineDesc{
		Root:       d.root,
		VS:         bytecode{uintptr(unsafe.Pointer(&vs[0])), uintptr(len(vs))},
		PS:         bytecode{uintptr(unsafe.Pointer(&ps[0])), uintptr(len(ps))},
		SampleMask: 0xffffffff,
		Input:      uintptr(unsafe.Pointer(elements)),
		NInput:     uint32(words),
		Topology:   topologyTriangles,
		NTargets:   1,
		Samples:    1,
	}
	desc.TargetFormats[0] = formats[k.format]
	const solid, noCulling, always, keep, add, noLogic, all = 3, 1, 8, 1, 1, 4, 15
	desc.Raster.Fill, desc.Raster.Cull, desc.Raster.DepthClip = solid, noCulling, 1
	desc.Depth.Func = always
	desc.Depth.Front = [4]uint32{keep, keep, keep, always}
	desc.Depth.Back = desc.Depth.Front
	src, dst := factors[k.blend.Src], factors[k.blend.Dst]
	for i := range desc.Blend {
		desc.Blend[i] = targetBlend{Src: 2, Dst: 1, Op: add, SrcAlpha: 2, DstAlpha: 1, OpAlpha: add, LogicOp: noLogic, Mask: all}
	}
	if k.blend != device.Replace {
		desc.Blend[0] = targetBlend{Enable: 1, Src: src[0], Dst: dst[0], Op: add, SrcAlpha: src[1], DstAlpha: dst[1], OpAlpha: add, LogicOp: noLogic, Mask: all}
	}
	var x object
	err = d.dev.try("CreateGraphicsPipelineState", devCreateGraphicsPipelineState, uintptr(unsafe.Pointer(desc)), uintptr(unsafe.Pointer(&idPipeline)), uintptr(unsafe.Pointer(&x)))
	if err != nil {
		return 0, err
	}
	d.pipelines[k] = x
	return x, nil
}
