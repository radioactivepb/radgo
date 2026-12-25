//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11/shaders"
)

// Flags of D3DCompile.
const (
	enableStrictness  = 1 << 11
	ieeeStrictness    = 1 << 13
	optimizationLevel = 1 << 15 // level 3
	warningsAreErrors = 1 << 18
)

// Parts that D3DStripShader can leave out. The signatures stay.
const stripReflection, stripDebug, stripTest, stripPrivate = 1, 2, 4, 8

var (
	compiler = syscall.NewLazyDLL("d3dcompiler_47.dll")
	compile  = compiler.NewProc("D3DCompile")
	strip    = compiler.NewProc("D3DStripShader")
)

// blob is an ID3DBlob.
type blob struct {
	methods *struct {
		queryInterface, addRef, release, pointer, size uintptr
	}
}

// bytes returns a copy of what b holds and releases b.
func (b *blob) bytes() []byte {
	if b == nil {
		return nil
	}
	this := uintptr(unsafe.Pointer(b))
	p, _, _ := syscall.SyscallN(b.methods.pointer, this)
	n, _, _ := syscall.SyscallN(b.methods.size, this)
	// p is memory of the DLL's, not of Go's.
	c := append([]byte(nil), unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n)...)
	syscall.SyscallN(b.methods.release, this)
	return c
}

// build compiles one shader.
func build(name, source string) ([]byte, error) {
	profile := "ps_5_0"
	if strings.HasSuffix(name, ".vert") {
		profile = "vs_5_0"
	}
	src := []byte(source)
	file, err := syscall.BytePtrFromString(name + ".hlsl")
	if err != nil {
		return nil, err
	}
	entry, _ := syscall.BytePtrFromString("main")
	target, _ := syscall.BytePtrFromString(profile)
	var code, messages *blob
	hr, _, _ := compile.Call(
		uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)), uintptr(unsafe.Pointer(file)), 0, 0,
		uintptr(unsafe.Pointer(entry)), uintptr(unsafe.Pointer(target)),
		enableStrictness|ieeeStrictness|optimizationLevel|warningsAreErrors, 0,
		uintptr(unsafe.Pointer(&code)), uintptr(unsafe.Pointer(&messages)))
	text := strings.TrimRight(string(messages.bytes()), "\x00\r\n")
	if int32(hr) < 0 {
		code.bytes()
		return nil, fmt.Errorf("D3DCompile: %#x\n%s", uint32(hr), text)
	}
	if text != "" {
		fmt.Fprintln(os.Stderr, text)
	}
	whole := code.bytes()
	var small *blob
	hr, _, _ = strip.Call(uintptr(unsafe.Pointer(&whole[0])), uintptr(len(whole)),
		stripReflection|stripDebug|stripTest|stripPrivate, uintptr(unsafe.Pointer(&small)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("D3DStripShader: %#x", uint32(hr))
	}
	return small.bytes(), nil
}

func run(dir string) error {
	if err := compile.Find(); err != nil {
		return err
	}
	var sums strings.Builder
	for _, name := range shaders.Names {
		source, err := shaders.Assemble(os.DirFS(dir), name)
		if err != nil {
			return err
		}
		start := time.Now()
		code, err := build(name, source)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Printf("%-15s %6d bytes in %v\n", name, len(code), time.Since(start).Round(time.Millisecond))
		if err := os.WriteFile(filepath.Join(dir, name+".dxbc"), code, 0o644); err != nil {
			return err
		}
		sums.WriteString(shaders.Hash(source) + "  " + name + "\n")
	}
	return os.WriteFile(filepath.Join(dir, "sources.sum"), []byte(sums.String()), 0o644)
}

func main() {
	dir := filepath.FromSlash("radui/gfx/gpu/internal/d3d11/shaders")
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := run(dir); err != nil {
		fmt.Fprintln(os.Stderr, "compile:", err)
		os.Exit(1)
	}
}
