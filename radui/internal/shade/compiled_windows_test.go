package shade

import (
	"syscall"
	"testing"
	"unsafe"
)

var d3dCompile = syscall.NewLazyDLL("d3dcompiler_47.dll").NewProc("D3DCompile")

// blob is an ID3DBlob.
type blob struct{ methods *[5]uintptr }

func (b *blob) bytes() string {
	at, _, _ := syscall.SyscallN(b.methods[3], uintptr(unsafe.Pointer(b)))
	n, _, _ := syscall.SyscallN(b.methods[4], uintptr(unsafe.Pointer(b)))
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&at)), n))
}

func (b *blob) release() {
	if b != nil {
		syscall.SyscallN(b.methods[2], uintptr(unsafe.Pointer(b)))
	}
}

// compiled gives an output to the system's own compiler.
func compiled(t testing.TB, hlsl, metal, src string) {
	t.Helper()
	if err := d3dCompile.Find(); err != nil {
		t.Skip(err)
	}
	text := []byte(hlsl)
	main, model := []byte("main\x00"), []byte("ps_5_0\x00")
	var code, errs *blob
	// The flags are ENABLE_STRICTNESS and IEEE_STRICTNESS.
	hr, _, _ := d3dCompile.Call(uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), 0, 0, 0,
		uintptr(unsafe.Pointer(&main[0])), uintptr(unsafe.Pointer(&model[0])), 1<<11|1<<13, 0,
		uintptr(unsafe.Pointer(&code)), uintptr(unsafe.Pointer(&errs)))
	defer code.release()
	defer errs.release()
	if int32(hr) < 0 {
		said := ""
		if errs != nil {
			said = errs.bytes()
		}
		t.Errorf("D3DCompile: %#x\n%s\n%s\n%s", uint32(hr), said, src, hlsl)
	}
}
