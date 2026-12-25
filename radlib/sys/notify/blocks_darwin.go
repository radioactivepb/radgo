package notify

import (
	"errors"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Completion handlers that answer to Go: global block literals (Blocks
// ABI) whose invoke function is one sys/ffi callback. A block is called
// with its own address first, which says which Go function it stands
// for.

type blockDescriptor struct{ reserved, size uintptr }

// completionBlock is the block literal, followed by what only Go reads.
type completionBlock struct {
	isa      uintptr
	flags    int32
	reserved int32
	invoke   uintptr
	desc     *blockDescriptor

	fn func(*ffi.CallbackArgs) // nil once called
}

var blocks struct {
	sync.Mutex
	isa    uintptr
	invoke *ffi.Callback
	// Every block ever made stays in all, since macOS may still look at
	// one after calling it; a called one is used again from free. One
	// that macOS never calls stays out.
	all  map[uintptr]*completionBlock
	free []*completionBlock
}

var completionDesc = &blockDescriptor{size: unsafe.Offsetof(completionBlock{}.fn)}

// newBlock returns a block that runs fn, once, on a goroutine of its own.
func newBlock(fn func(*ffi.CallbackArgs)) (objc.ID, error) {
	blocks.Lock()
	defer blocks.Unlock()
	if blocks.invoke == nil {
		blocks.isa = objc.Func("_NSConcreteGlobalBlock")
		if blocks.isa == 0 {
			return 0, errors.New("notify: no Blocks runtime")
		}
		cb, err := ffi.NewCallback(runBlock)
		if err != nil {
			return 0, err
		}
		blocks.invoke, blocks.all = cb, map[uintptr]*completionBlock{}
	}
	var b *completionBlock
	if n := len(blocks.free); n > 0 {
		b, blocks.free = blocks.free[n-1], blocks.free[:n-1]
	} else {
		const blockIsGlobal = 1 << 28 // macOS neither copies nor frees it
		b = &completionBlock{isa: blocks.isa, flags: blockIsGlobal, invoke: blocks.invoke.Addr(), desc: completionDesc}
		blocks.all[uintptr(unsafe.Pointer(b))] = b
	}
	b.fn = fn
	return objc.ID(unsafe.Pointer(b)), nil
}

func runBlock(a *ffi.CallbackArgs) {
	blocks.Lock()
	var fn func(*ffi.CallbackArgs)
	if b := blocks.all[a.Int(0)]; b != nil && b.fn != nil {
		fn, b.fn = b.fn, nil
		blocks.free = append(blocks.free, b)
	}
	blocks.Unlock()
	if fn != nil {
		fn(a)
	}
}

// readNSError copies an NSError's fields; nil for no error.
func readNSError(e objc.ID) *nsError {
	if e == 0 {
		return nil
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	return &nsError{
		domain: e.Send("domain").GoString(),
		code:   int(e.Send("code")),
		text:   e.Send("localizedDescription").GoString(),
	}
}
