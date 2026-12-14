//go:build linux && amd64

package dynlink_test

import (
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

// EGL and GLES 2 constants (Khronos eglext.h, gl2.h).
const (
	eglNone                    = 0x3038
	eglExtensions              = 0x3055
	eglVendor                  = 0x3053
	eglVersion                 = 0x3054
	eglPlatformSurfacelessMesa = 0x31DD
	eglSurfaceType             = 0x3033
	eglPbufferBit              = 0x0001
	eglRenderableType          = 0x3040
	eglOpenGLES2Bit            = 0x0004
	eglRedSize                 = 0x3024
	eglGreenSize               = 0x3023
	eglBlueSize                = 0x3022
	eglAlphaSize               = 0x3021
	eglWidth                   = 0x3057
	eglHeight                  = 0x3056
	eglOpenGLESAPI             = 0x30A0
	eglContextClientVersion    = 0x3098

	glColorBufferBit = 0x4000
	glRGBA           = 0x1908
	glUnsignedByte   = 0x1401
	glFloat          = 0x1406
	glRenderer       = 0x1F01
	glVersion        = 0x1F02
	glArrayBuffer    = 0x8892
	glStaticDraw     = 0x88E4
	glVertexShader   = 0x8B31
	glFragmentShader = 0x8B30
	glCompileStatus  = 0x8B81
	glLinkStatus     = 0x8B82
	glTriangles      = 0x0004
)

// gl looks up functions in libEGL.so.1 and libGLESv2.so.2.
type gl struct {
	t         *testing.T
	egl, gles ffi.Library
}

func (g *gl) egls(name string) uintptr { return g.sym(g.egl, name) }
func (g *gl) fn(name string) uintptr   { return g.sym(g.gles, name) }

func (g *gl) sym(l ffi.Library, name string) uintptr {
	g.t.Helper()
	p, err := l.Sym(name)
	if err != nil {
		g.t.Fatal(err)
	}
	return p
}

// noErr fails the test if glGetError reports an error.
func (g *gl) noErr(what string) {
	g.t.Helper()
	if e := ffi.Call(g.fn("glGetError")); e != 0 {
		g.t.Fatalf("%s: GL error %#x", what, e)
	}
}

// liveSkip returns t.Skip and t.Skipf, or t.Fatal and t.Fatalf when
// RADLIB_FFI_LIVE=require is set (as CI's ffi-live job does), for live
// tests whose library or driver may be missing.
func liveSkip(t *testing.T) (skip func(...any), skipf func(string, ...any)) {
	if os.Getenv("RADLIB_FFI_LIVE") == "require" {
		return t.Fatal, t.Fatalf
	}
	return t.Skip, t.Skipf
}

// TestEGLSurfacelessGLES drives Mesa's EGL on the surfaceless platform
// (no window system, no GPU needed: llvmpipe): it creates a GLES 2
// context on a pbuffer, clears it with glClearColor (four C float
// arguments), draws a triangle coloured with glUniform4f (an int and
// four floats) and reads the pixels back with glReadPixels. It is what
// a GPU renderer such as RadTerm's does at start-up. It skips when
// libEGL, libGLESv2 or the surfaceless platform is missing (Debian and
// Ubuntu: libegl1, libgles2, libegl-mesa0).
//
// With RADLIB_FFI_LIVE=require in the environment (as CI sets it) a
// missing library or platform fails the test instead of skipping it.
func TestEGLSurfacelessGLES(t *testing.T) {
	skip, skipf := liveSkip(t)
	egl, err := ffi.Open("libEGL.so.1", ffi.RTLD_NOW)
	if err != nil {
		skip("no libEGL:", err)
	}
	gles, err := ffi.Open("libGLESv2.so.2", ffi.RTLD_NOW)
	if err != nil {
		skip("no libGLESv2:", err)
	}
	// An EGL context is current on one OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	g := &gl{t: t, egl: egl, gles: gles}

	// Client extensions (EGL_NO_DISPLAY) name the platforms.
	exts := ffi.GoString(ffi.Call(g.egls("eglQueryString"), 0, eglExtensions))
	if !strings.Contains(exts, "EGL_MESA_platform_surfaceless") {
		skipf("no EGL_MESA_platform_surfaceless in client extensions %q", exts)
	}
	getDisplay, err := egl.Sym("eglGetPlatformDisplay") // EGL 1.5
	if err != nil {
		getDisplay = ffi.Call(g.egls("eglGetProcAddress"), uintptr(unsafe.Pointer(&ffi.CString("eglGetPlatformDisplayEXT")[0])))
	}
	if getDisplay == 0 {
		skip("no eglGetPlatformDisplay")
	}
	dpy := ffi.Call(getDisplay, eglPlatformSurfacelessMesa, 0, 0)
	if dpy == 0 {
		skip("eglGetPlatformDisplay(EGL_PLATFORM_SURFACELESS_MESA) gave EGL_NO_DISPLAY")
	}
	var major, minor int32
	if ffi.Call(g.egls("eglInitialize"), dpy, uintptr(unsafe.Pointer(&major)), uintptr(unsafe.Pointer(&minor))) == 0 {
		skipf("eglInitialize failed: EGL error %#x", ffi.Call(g.egls("eglGetError")))
	}
	defer ffi.Call(g.egls("eglTerminate"), dpy)
	t.Logf("EGL %d.%d %q %q", major, minor,
		ffi.GoString(ffi.Call(g.egls("eglQueryString"), dpy, eglVendor)),
		ffi.GoString(ffi.Call(g.egls("eglQueryString"), dpy, eglVersion)))

	if ffi.Call(g.egls("eglBindAPI"), eglOpenGLESAPI) == 0 {
		t.Fatal("eglBindAPI(EGL_OPENGL_ES_API) failed")
	}
	cfgAttrs := []int32{
		eglSurfaceType, eglPbufferBit, eglRenderableType, eglOpenGLES2Bit,
		eglRedSize, 8, eglGreenSize, 8, eglBlueSize, 8, eglAlphaSize, 8, eglNone,
	}
	var cfg uintptr
	var n int32
	if ffi.Call(g.egls("eglChooseConfig"), dpy, uintptr(unsafe.Pointer(&cfgAttrs[0])), uintptr(unsafe.Pointer(&cfg)), 1, uintptr(unsafe.Pointer(&n))) == 0 || n < 1 {
		skipf("no RGBA8 pbuffer GLES2 config (EGL error %#x)", ffi.Call(g.egls("eglGetError")))
	}
	const w, h = 16, 8
	surfAttrs := []int32{eglWidth, w, eglHeight, h, eglNone}
	surf := ffi.Call(g.egls("eglCreatePbufferSurface"), dpy, cfg, uintptr(unsafe.Pointer(&surfAttrs[0])))
	if surf == 0 {
		t.Fatalf("eglCreatePbufferSurface: EGL error %#x", ffi.Call(g.egls("eglGetError")))
	}
	defer ffi.Call(g.egls("eglDestroySurface"), dpy, surf)
	ctxAttrs := []int32{eglContextClientVersion, 2, eglNone}
	ctx := ffi.Call(g.egls("eglCreateContext"), dpy, cfg, 0, uintptr(unsafe.Pointer(&ctxAttrs[0])))
	if ctx == 0 {
		t.Fatalf("eglCreateContext: EGL error %#x", ffi.Call(g.egls("eglGetError")))
	}
	defer ffi.Call(g.egls("eglDestroyContext"), dpy, ctx)
	if ffi.Call(g.egls("eglMakeCurrent"), dpy, surf, surf, ctx) == 0 {
		t.Fatalf("eglMakeCurrent: EGL error %#x", ffi.Call(g.egls("eglGetError")))
	}
	defer ffi.Call(g.egls("eglMakeCurrent"), dpy, 0, 0, 0)
	t.Logf("GL %q on %q", ffi.GoString(ffi.Call(g.fn("glGetString"), glVersion)), ffi.GoString(ffi.Call(g.fn("glGetString"), glRenderer)))

	read := func() []byte {
		px := make([]byte, w*h*4)
		var f ffi.Frame
		f.Int32(0).Int32(0).Int32(w).Int32(h).Uint32(glRGBA).Uint32(glUnsignedByte).Ptr(unsafe.Pointer(&px[0]))
		if err := f.Call(g.fn("glReadPixels")); err != nil {
			t.Fatal(err)
		}
		g.noErr("glReadPixels")
		return px
	}
	near := func(got []byte, want [4]float32) bool {
		for k := range 4 {
			if math.Abs(float64(got[k])-float64(want[k]*255)) > 1 {
				return false
			}
		}
		return true
	}

	// Clear with four C floats.
	bg := [4]float32{0.25, 0.5, 0.75, 1}
	var f ffi.Frame
	f.Float32(bg[0]).Float32(bg[1]).Float32(bg[2]).Float32(bg[3])
	if err := f.Call(g.fn("glClearColor")); err != nil {
		t.Fatal(err)
	}
	ffi.Call(g.fn("glClear"), glColorBufferBit)
	g.noErr("glClear")
	px := read()
	for i := 0; i < len(px); i += 4 {
		if !near(px[i:i+4], bg) {
			t.Fatalf("pixel %d after glClearColor(%v) = %v", i/4, bg, px[i:i+4])
		}
	}

	// Draw the left half with a uniform colour: an int and four floats.
	prog := g.program(`attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float; uniform vec4 color; void main() { gl_FragColor = color; }`)
	defer ffi.Call(g.fn("glDeleteProgram"), prog)
	ffi.Call(g.fn("glUseProgram"), prog)
	name := ffi.CString("color")
	loc := int32(ffi.Call(g.fn("glGetUniformLocation"), prog, uintptr(unsafe.Pointer(&name[0]))))
	if loc < 0 {
		t.Fatal("no uniform color")
	}
	color := [4]float32{1, 0.2, 0.6, 0.8}
	f.Reset()
	f.Int32(loc).Float32(color[0]).Float32(color[1]).Float32(color[2]).Float32(color[3])
	if err := f.Call(g.fn("glUniform4f")); err != nil {
		t.Fatal(err)
	}
	g.noErr("glUniform4f")
	verts := []float32{-1, -1, 0, -1, 0, 1, -1, -1, 0, 1, -1, 1} // two triangles: x in [-1, 0]
	var vbo uint32
	ffi.Call(g.fn("glGenBuffers"), 1, uintptr(unsafe.Pointer(&vbo)))
	defer ffi.Call(g.fn("glDeleteBuffers"), 1, uintptr(unsafe.Pointer(&vbo)))
	ffi.Call(g.fn("glBindBuffer"), glArrayBuffer, uintptr(vbo))
	ffi.Call(g.fn("glBufferData"), glArrayBuffer, uintptr(len(verts)*4), uintptr(unsafe.Pointer(&verts[0])), glStaticDraw)
	attr := ffi.CString("pos")
	pos := ffi.Call(g.fn("glGetAttribLocation"), prog, uintptr(unsafe.Pointer(&attr[0])))
	ffi.Call(g.fn("glEnableVertexAttribArray"), pos)
	ffi.Call(g.fn("glVertexAttribPointer"), pos, 2, glFloat, 0, 0, 0)
	ffi.Call(g.fn("glDrawArrays"), glTriangles, 0, 6)
	g.noErr("glDrawArrays")
	px = read()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := px[(y*w+x)*4:][:4]
			want := bg
			if x < w/2 {
				want = color
			}
			if !near(p, want) {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, p, want)
			}
		}
	}
}

// program compiles and links a GLES 2 program.
func (g *gl) program(vs, fs string) uintptr {
	g.t.Helper()
	prog := ffi.Call(g.fn("glCreateProgram"))
	for _, s := range []struct {
		kind uintptr
		src  string
	}{{glVertexShader, vs}, {glFragmentShader, fs}} {
		sh := ffi.Call(g.fn("glCreateShader"), s.kind)
		src := ffi.CString(s.src)
		srcs := []uintptr{uintptr(unsafe.Pointer(&src[0]))}
		ffi.Call(g.fn("glShaderSource"), sh, 1, uintptr(unsafe.Pointer(&srcs[0])), 0)
		runtime.KeepAlive(src)
		ffi.Call(g.fn("glCompileShader"), sh)
		var ok int32
		ffi.Call(g.fn("glGetShaderiv"), sh, glCompileStatus, uintptr(unsafe.Pointer(&ok)))
		if ok == 0 {
			g.t.Fatalf("shader did not compile: %s", s.src)
		}
		ffi.Call(g.fn("glAttachShader"), prog, sh)
		ffi.Call(g.fn("glDeleteShader"), sh)
	}
	ffi.Call(g.fn("glLinkProgram"), prog)
	var ok int32
	ffi.Call(g.fn("glGetProgramiv"), prog, glLinkStatus, uintptr(unsafe.Pointer(&ok)))
	if ok == 0 {
		g.t.Fatal("program did not link")
	}
	return prog
}
