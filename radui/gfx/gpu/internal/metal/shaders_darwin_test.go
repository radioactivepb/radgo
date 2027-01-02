//go:build arm64

package metal

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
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
		if name == "" {
			continue
		}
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
	for _, k := range usualPipelines() {
		start := time.Now()
		p, err := newPipeline(dev, fs[k.shader], k)
		if err != nil {
			t.Error(err)
			continue
		}
		t.Logf("%s %v: %v", shaderNames[k.shader], k.blend, time.Since(start))
		p.Release()
	}
}
