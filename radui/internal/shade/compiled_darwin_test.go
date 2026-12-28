//go:build arm64

package shade

import (
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

var metalDevice objc.ID

// compiled gives an output to the system's own compiler.
func compiled(t testing.TB, hlsl, metal, src string) {
	t.Helper()
	if err := objc.Load(); err != nil {
		t.Fatal(err)
	}
	defer objc.PoolPop(objc.PoolPush())
	if metalDevice == 0 {
		for _, name := range []string{"CoreGraphics", "Metal"} {
			if err := objc.Framework(name); err != nil {
				t.Fatal(err)
			}
		}
		d, err := objc.CallFunc("MTLCreateSystemDefaultDevice")
		if err != nil {
			t.Fatal(err)
		}
		if metalDevice = objc.ID(d); d == 0 {
			t.Skip("this Mac has no Metal device")
		}
	}
	o := objc.New("MTLCompileOptions")
	defer o.Release()
	o.Send("setLanguageVersion:", 2<<16|4) // as the renderer does
	if o.RespondsTo("setMathMode:") {
		o.Send("setMathMode:", 0)
	} else {
		o.Send("setFastMathEnabled:", false)
	}
	var e objc.ID
	lib := metalDevice.Send("newLibraryWithSource:options:error:", objc.String(metal), o, unsafe.Pointer(&e))
	if lib == 0 {
		t.Errorf("Metal: %s\n%s\n%s", e.Send("localizedDescription").GoString(), src, metal)
		return
	}
	lib.Release()
}
