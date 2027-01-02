//go:build arm64

package metal

import (
	"errors"
	"reflect"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Values of Metal's enumerations.
const (
	pixelR8Unorm    = 10
	pixelR16Unorm   = 20
	pixelRG8Unorm   = 30
	pixelRG16Unorm  = 60
	pixelBGRA8Unorm = 80
	pixelRGBA16F    = 115

	usageShaderRead   = 1
	usageRenderTarget = 4

	storagePrivate = 2 // for textures; buffers have the shared one, 0

	loadDontCare = 0
	loadLoad     = 1
	loadClear    = 2
	storeStore   = 1

	triangle      = 3
	triangleStrip = 4

	countVisible = 2 // pixels that were drawn

	statusScheduled = 3 // of a command buffer
	statusCompleted = 4
	statusError     = 5
)

// The names of the messages that are sent for each frame, looked up once.
type selectors struct {
	CommandBuffer      objc.SEL `sel:"commandBuffer"`
	BlitEncoder        objc.SEL `sel:"blitCommandEncoder"`
	RenderEncoder      objc.SEL `sel:"renderCommandEncoderWithDescriptor:"`
	EndEncoding        objc.SEL `sel:"endEncoding"`
	Commit             objc.SEL `sel:"commit"`
	EncodeSignal       objc.SEL `sel:"encodeSignalEvent:value:"`
	Retain             objc.SEL `sel:"retain"`
	Release            objc.SEL `sel:"release"`
	PassDescriptor     objc.SEL `sel:"renderPassDescriptor"`
	ColorAttachments   objc.SEL `sel:"colorAttachments"`
	At                 objc.SEL `sel:"objectAtIndexedSubscript:"`
	SetTexture         objc.SEL `sel:"setTexture:"`
	SetLoadAction      objc.SEL `sel:"setLoadAction:"`
	SetStoreAction     objc.SEL `sel:"setStoreAction:"`
	SetClearColor      objc.SEL `sel:"setClearColor:"`
	SetVisible         objc.SEL `sel:"setVisibilityResultBuffer:"`
	VisibleMode        objc.SEL `sel:"setVisibilityResultMode:offset:"`
	SetPipeline        objc.SEL `sel:"setRenderPipelineState:"`
	SetVertexBuffer    objc.SEL `sel:"setVertexBuffer:offset:atIndex:"`
	SetVertexBytes     objc.SEL `sel:"setVertexBytes:length:atIndex:"`
	SetFragmentBuffer  objc.SEL `sel:"setFragmentBuffer:offset:atIndex:"`
	SetFragmentBytes   objc.SEL `sel:"setFragmentBytes:length:atIndex:"`
	SetFragmentTexture objc.SEL `sel:"setFragmentTexture:atIndex:"`
	SetFragmentSampler objc.SEL `sel:"setFragmentSamplerState:atIndex:"`
	SetScissor         objc.SEL `sel:"setScissorRect:"`
	Draw               objc.SEL `sel:"drawPrimitives:vertexStart:vertexCount:instanceCount:baseInstance:"`
	CopyToTexture      objc.SEL `sel:"copyFromBuffer:sourceOffset:sourceBytesPerRow:sourceBytesPerImage:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:"`
	CopyTexture        objc.SEL `sel:"copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toTexture:destinationSlice:destinationLevel:destinationOrigin:"`
	CopyToBuffer       objc.SEL `sel:"copyFromTexture:sourceSlice:sourceLevel:sourceOrigin:sourceSize:toBuffer:destinationOffset:destinationBytesPerRow:destinationBytesPerImage:"`
}

func (s *selectors) load() {
	v := reflect.ValueOf(s).Elem()
	for i := range v.NumField() {
		v.Field(i).SetUint(uint64(objc.Sel(v.Type().Field(i).Tag.Get("sel"))))
	}
}

// caller sends messages without making garbage: a frame takes hundreds. It
// is for one goroutine at a time.
type caller struct {
	f       ffi.Frame
	msgSend uintptr
}

// to begins a message. Its arguments are added to what it returns, and send
// sends it. Structs of more than 16 bytes go by their address, unless they
// are up to four doubles: that is how arm64 passes them.
func (c *caller) to(id objc.ID, s objc.SEL) *ffi.Frame {
	c.f.Reset()
	return c.f.Int(uintptr(id)).Int(uintptr(s))
}

func (c *caller) send() objc.ID {
	if err := c.f.Call(c.msgSend); err != nil {
		panic(err) // too many arguments, which is a mistake in this package
	}
	return objc.ID(c.f.R0)
}

// msg sends a message whose arguments are whole numbers and objects.
func (c *caller) msg(id objc.ID, s objc.SEL, args ...uintptr) objc.ID {
	f := c.to(id, s)
	for _, a := range args {
		f.Int(a)
	}
	return c.send()
}

// size is an MTLSize or an MTLOrigin, and area an MTLScissorRect.
type (
	size [3]uint
	area [4]uint
)

// fallible sends a message that ends with an NSError's address.
func fallible(id objc.ID, sel string, args ...any) (objc.ID, error) {
	e := new(objc.ID)
	r := id.Send(sel, append(args, unsafe.Pointer(e))...)
	if r != 0 {
		return r, nil // *e may hold warnings
	}
	return 0, nsError(*e, "Metal returned nothing")
}

func nsError(e objc.ID, otherwise string) error {
	if e == 0 {
		return errors.New(otherwise)
	}
	return errors.New(e.Send("localizedDescription").GoString())
}

// pooled calls f with an autorelease pool: most of Metal's methods leave
// objects in one.
func pooled(f func()) {
	defer objc.PoolPop(objc.PoolPush())
	f()
}
