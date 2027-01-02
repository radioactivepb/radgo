//go:build arm64

package metal

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// The system's compiler takes the shaders, and makes a pipeline of each with
// every blend that is used.
func TestShaders(t *testing.T) {
	dev, err := systemDevice()
	if err != nil {
		missing(t, err)
	}
	defer dev.Release()
	pooled(func() {
		t.Logf("%s, macOS %s", dev.Send("name").GoString(),
			objc.Class("NSProcessInfo").Send("processInfo").Send("operatingSystemVersionString").GoString())
	})
	fs := make([]functions, len(shaderNames))
	for i, name := range shaderNames {
		start := time.Now()
		if fs[i], err = compile(dev, name); err != nil {
			t.Error(err)
			continue
		}
		t.Logf("%s.metal compiled in %v", name, time.Since(start))
		defer fs[i].release()
	}
	if t.Failed() {
		return
	}
	for _, k := range append(usualPipelines(device.BGRA8), usualPipelines(device.RGBA16F)...) {
		start := time.Now()
		p, err := newPipeline(dev, fs[k.shader], k)
		if err != nil {
			t.Error(err)
			continue
		}
		t.Logf("%s %v %v: %v", shaderNames[k.shader], k.blend, k.format, time.Since(start))
		p.Release()
	}
}
