//go:build arm64

package metal

import (
	"embed"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

//go:embed shaders/*.metal
var sources embed.FS

// shaderNames are the names of the files, and of the functions in them.
var shaderNames = [device.NumShaders]string{
	device.Paint: "paint", device.Composite: "composite", device.PaintLCD: "paint_lcd", device.Effects: "effects",
	device.Video: "video", device.Encode: "encode",
}

// functions are the two functions of a shader.
type functions struct{ vertex, fragment objc.ID }

func (f *functions) release() {
	f.vertex.Release()
	f.fragment.Release()
	*f = functions{}
}

// library compiles a text. The caller releases what it returns.
func library(dev objc.ID, text string) (objc.ID, error) {
	o := objc.New("MTLCompileOptions")
	defer o.Release()
	const version24 = 2<<16 | 4 // of macOS 12
	o.Send("setLanguageVersion:", version24)
	// Everything rounds as written: gradients test for numbers that are
	// none, and look right only if equal steps come out equal.
	if o.RespondsTo("setMathMode:") { // from macOS 15 on
		const safe, precise = 0, 1
		o.Send("setMathMode:", safe)
		o.Send("setMathFloatingPointFunctions:", precise)
	} else {
		o.Send("setFastMathEnabled:", false)
	}
	return fallible(dev, "newLibraryWithSource:options:error:", objc.String(text), o)
}

// compile compiles a shader: common.metal followed by its own file.
func compile(dev objc.ID, name string) (functions, error) {
	common, err := sources.ReadFile("shaders/common.metal")
	if err != nil {
		return functions{}, err
	}
	own, err := sources.ReadFile("shaders/" + name + ".metal")
	if err != nil {
		return functions{}, err
	}
	var fs functions
	pooled(func() {
		var lib objc.ID
		if lib, err = library(dev, string(common)+string(own)); err != nil {
			return
		}
		defer lib.Release()
		fs.vertex = lib.Send("newFunctionWithName:", objc.String("corners"))
		fs.fragment = lib.Send("newFunctionWithName:", objc.String(name))
		if fs.vertex == 0 || fs.fragment == 0 {
			fs.release()
			err = errors.New("a function is missing")
		}
	})
	if err != nil {
		return functions{}, fmt.Errorf("compiling %s.metal: %w", name, err)
	}
	return fs, nil
}

type pipelineKey struct {
	shader device.Shader
	blend  device.Blend
	format device.Format
}

var formats = [device.NumFormats]int{
	device.R8: pixelR8Unorm, device.BGRA8: pixelBGRA8Unorm, device.RG8: pixelRG8Unorm, device.R16: pixelR16Unorm, device.RG16: pixelRG16Unorm,
	device.RGBA16F: pixelRGBA16F,
}

// factors are Metal's numbers of the blend factors, for the colours and for
// alpha.
var factors = [device.NumFactors][2]int{
	device.Zero: {0, 0}, device.One: {1, 1}, device.SrcAlpha: {4, 4}, device.OneMinusSrcAlpha: {5, 5},
	device.DstAlpha: {8, 8}, device.OneMinusDstAlpha: {9, 9}, device.OneMinusSrc1Color: {16, 18},
}

// newPipeline returns a new pipeline for k.
func newPipeline(dev objc.ID, fs functions, k pipelineKey) (p objc.ID, err error) {
	pooled(func() {
		o := objc.New("MTLRenderPipelineDescriptor")
		defer o.Release()
		o.Send("setVertexFunction:", fs.vertex)
		o.Send("setFragmentFunction:", fs.fragment)
		a := o.Send("colorAttachments").Send("objectAtIndexedSubscript:", 0)
		a.Send("setPixelFormat:", formats[k.format])
		if k.blend != device.Replace {
			src, dst := factors[k.blend.Src], factors[k.blend.Dst]
			a.Send("setBlendingEnabled:", true)
			a.Send("setSourceRGBBlendFactor:", src[0])
			a.Send("setDestinationRGBBlendFactor:", dst[0])
			a.Send("setSourceAlphaBlendFactor:", src[1])
			a.Send("setDestinationAlphaBlendFactor:", dst[1])
		}
		p, err = fallible(dev, "newRenderPipelineStateWithDescriptor:error:", o)
	})
	if err != nil {
		return 0, fmt.Errorf("a pipeline of %s: %w", shaderNames[k.shader], err)
	}
	return p, nil
}

// usualPipelines are the pipelines of all that package paint draws on targets
// of a format. Open makes those for BGRA8: it runs in the background, while a
// frame that waits for a pipeline holds up the app. [Device.PrepareOne] makes the
// others.
func usualPipelines(f device.Format) []pipelineKey {
	const none, src, dst = device.Zero, device.SrcAlpha, device.DstAlpha
	const one, noSrc, noDst = device.One, device.OneMinusSrcAlpha, device.OneMinusDstAlpha
	var ks []pipelineKey
	for _, b := range []device.Blend{
		device.Over, device.Replace, {Src: dst, Dst: none}, {Src: noDst, Dst: none}, {Src: dst, Dst: noSrc},
		{Src: noDst, Dst: one}, {Src: none, Dst: src}, {Src: none, Dst: noSrc}, {Src: noDst, Dst: src},
		{Src: noDst, Dst: noSrc}, {Src: one, Dst: one},
	} {
		ks = append(ks, pipelineKey{device.Paint, b, f})
	}
	if f == device.RGBA16F {
		ks = append(ks, pipelineKey{device.Encode, device.Replace, f})
	}
	return append(ks, pipelineKey{device.Composite, device.Replace, f}, pipelineKey{device.Effects, device.Replace, f},
		pipelineKey{device.Video, device.Over, f},
		pipelineKey{device.PaintLCD, device.Blend{Src: one, Dst: device.OneMinusSrc1Color}, f})
}

// PrepareOne makes the nth of the pipelines for targets of a format, and
// reports whether there are more.
func (d *Device) PrepareOne(f device.Format, n int) (more bool, err error) {
	ks := usualPipelines(f)
	if n < 0 || n >= len(ks) || !d.info.Has(f) {
		return false, errors.New("metal: no such pipeline")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return false, err
	}
	_, err = d.pipeline(ks[n])
	return n+1 < len(ks), err
}

// Prepare makes all of them. Frames can be drawn meanwhile.
func (d *Device) Prepare(f device.Format) error {
	for n, more := 0, true; more; n++ {
		var err error
		if more, err = d.PrepareOne(f, n); err != nil {
			return err
		}
	}
	return nil
}
