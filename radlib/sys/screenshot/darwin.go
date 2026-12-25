//go:build darwin && !ios

package screenshot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

const (
	kCGWindowListOptionOnScreenOnly    = 1
	kCGWindowListOptionIncludingWindow = 8
	kCGWindowImageDefault              = 0
	kCGWindowImageBoundsIgnoreFraming  = 1
	kCGImageAlphaPremultipliedLast     = 1
	kCGBitmapByteOrder32Big            = 4 << 12
	kCFNumberSInt64Type                = 4
)

var (
	cgOnce sync.Once
	cgErr  error
)

// loadCG opens CoreGraphics once.
func loadCG() error {
	cgOnce.Do(func() {
		cgErr = objc.Framework("CoreGraphics")
		if cgErr != nil {
			cgErr = fmt.Errorf("%w: %w", ErrUnavailable, cgErr)
		}
	})
	return cgErr
}

// cfunc calls a C function and returns its integer result.
func cfunc(name string, args ...any) uintptr {
	r, err := objc.CallFunc(name, args...)
	if err != nil {
		return 0
	}
	return r
}

func cbool(name string, args ...any) bool { return cfunc(name, args...)&0xff != 0 }

// forceScreencapture makes Screen, Area and Window use screencapture(1)
// as when CGWindowListCreateImage is missing; tests set it.
var forceScreencapture = false

func haveCGCapture() bool {
	return !forceScreencapture && objc.Func("CGWindowListCreateImage") != 0
}

func hasPermission() bool {
	if loadCG() != nil {
		return false
	}
	if objc.Func("CGPreflightScreenCaptureAccess") == 0 {
		return true // before macOS 10.15 there was no permission
	}
	return cbool("CGPreflightScreenCaptureAccess")
}

func requestPermission() bool {
	if loadCG() != nil {
		return false
	}
	if objc.Func("CGRequestScreenCaptureAccess") == 0 {
		return true
	}
	return cbool("CGRequestScreenCaptureAccess")
}

// cgRect converts r, in points, to a CGRect.
func cgRect(r image.Rectangle) objc.Rect {
	var c objc.Rect
	c.Origin.X, c.Origin.Y = float64(r.Min.X), float64(r.Min.Y)
	c.Size.W, c.Size.H = float64(r.Dx()), float64(r.Dy())
	return c
}

// rectOf rounds a CGRect outwards to whole points.
func rectOf(c objc.Rect) image.Rectangle {
	return image.Rect(int(math.Floor(c.Origin.X)), int(math.Floor(c.Origin.Y)),
		int(math.Ceil(c.Origin.X+c.Size.W)), int(math.Ceil(c.Origin.Y+c.Size.H)))
}

// displayBounds returns CGDisplayBounds(id): four float registers on
// arm64, memory through a hidden result pointer on amd64.
func displayBounds(id uint32) objc.Rect {
	fn := objc.Func("CGDisplayBounds")
	if fn == 0 {
		return objc.Rect{}
	}
	var r objc.Rect
	f := new(ffi.Frame)
	if runtime.GOARCH == "arm64" {
		f.Int(uintptr(id))
		if f.Call(fn) != nil {
			return objc.Rect{}
		}
		r.Origin.X, r.Origin.Y, r.Size.W, r.Size.H = f.F[0], f.F[1], f.F[2], f.F[3]
		return r
	}
	f.Ptr(unsafe.Pointer(&r)).Int(uintptr(id))
	if f.Call(fn) != nil {
		return objc.Rect{}
	}
	return r
}

// displays returns the active display IDs.
func displays() ([]uint32, error) {
	var n uint32
	if e := cfunc("CGGetActiveDisplayList", uint32(0), uintptr(0), unsafe.Pointer(&n)); int32(e) != 0 || n == 0 {
		return nil, fmt.Errorf("%w: CGGetActiveDisplayList: error %d, %d displays", ErrUnavailable, int32(e), n)
	}
	ids := make([]uint32, n)
	if e := cfunc("CGGetActiveDisplayList", n, unsafe.Pointer(&ids[0]), unsafe.Pointer(&n)); int32(e) != 0 {
		return nil, fmt.Errorf("%w: CGGetActiveDisplayList: error %d", ErrUnavailable, int32(e))
	}
	return ids[:min(int(n), len(ids))], nil
}

func monitors(ctx context.Context) ([]Monitor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := loadCG(); err != nil {
		return nil, err
	}
	ids, err := displays()
	if err != nil {
		return nil, err
	}
	mainID := uint32(cfunc("CGMainDisplayID"))
	ms := make([]Monitor, 0, len(ids))
	for _, id := range ids {
		ms = append(ms, Monitor{
			Name:    strconv.FormatUint(uint64(id), 10),
			Bounds:  rectOf(displayBounds(id)),
			Scale:   displayScale(id),
			Primary: id == mainID,
		})
	}
	return ms, nil
}

// displayScale returns a display's pixels per point. Pixel width and
// width both come from the mode, so a rotated display gives the same.
func displayScale(id uint32) float64 {
	mode := cfunc("CGDisplayCopyDisplayMode", id)
	if mode == 0 {
		return 1
	}
	defer cfunc("CGDisplayModeRelease", mode)
	px, pt := cfunc("CGDisplayModeGetPixelWidth", mode), cfunc("CGDisplayModeGetWidth", mode)
	if px == 0 || pt == 0 {
		return 1
	}
	return float64(px) / float64(pt)
}

// checkEstimate refuses, before anything is captured, an area of r
// points that would exceed maxPx pixels at the largest display scale.
func checkEstimate(r image.Rectangle, maxPx int) error {
	ids, err := displays()
	if err != nil {
		return err
	}
	scale := 1.0
	for _, id := range ids {
		scale = max(scale, displayScale(id))
	}
	w := int(math.Ceil(float64(r.Dx()) * scale))
	h := int(math.Ceil(float64(r.Dy()) * scale))
	return checkSize(w, h, maxPx)
}

// desktop returns the union of the displays' bounds.
func desktop() (image.Rectangle, error) {
	ids, err := displays()
	if err != nil {
		return image.Rectangle{}, err
	}
	var u image.Rectangle
	for _, id := range ids {
		u = u.Union(rectOf(displayBounds(id)))
	}
	return u, nil
}

func screen(ctx context.Context, o *Options) (*Shot, error) {
	if err := loadCG(); err != nil {
		return nil, err
	}
	d, err := desktop()
	if err != nil {
		return nil, err
	}
	return cgArea(ctx, d, o)
}

func area(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	if err := loadCG(); err != nil {
		return nil, err
	}
	d, err := desktop()
	if err != nil {
		return nil, err
	}
	return cgArea(ctx, r.Intersect(d), o)
}

func cgArea(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	if r.Empty() {
		return nil, ErrNoArea
	}
	// Without the permission macOS still returns an image, showing only
	// the wallpaper and this program's windows: refuse instead.
	if !hasPermission() {
		return nil, ErrPermission
	}
	if err := checkEstimate(r, o.maxPixels()); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var img *image.RGBA
	err := errNoImage
	if haveCGCapture() {
		img, err = cgCapture(cgRect(r), kCGWindowListOptionOnScreenOnly, 0, kCGWindowImageDefault, o)
	}
	// A missing symbol, or one that returns no image any more: use
	// screencapture(1).
	if errors.Is(err, errNoImage) {
		img, err = screencapture(ctx, o, fmt.Sprintf("-R%d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy()))
	}
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img, Bounds: r, Scale: float64(img.Rect.Dx()) / float64(r.Dx())}, nil
}

// cgCapture runs CGWindowListCreateImage and draws the result into an
// sRGB RGBA image.
func cgCapture(r objc.Rect, list, win, opts uint32, o *Options) (*image.RGBA, error) {
	cg := cfunc("CGWindowListCreateImage", r, list, win, opts)
	if cg == 0 {
		return nil, errNoImage
	}
	defer cfunc("CGImageRelease", cg)
	return drawRGBA(cg, o.maxPixels())
}

var errNoImage = errors.New("screenshot: CGWindowListCreateImage returned no image")

// drawRGBA draws a CGImage into a new RGBA image of its size, converting
// its colours to sRGB.
func drawRGBA(cg uintptr, maxPx int) (*image.RGBA, error) {
	w, h := int(cfunc("CGImageGetWidth", cg)), int(cfunc("CGImageGetHeight", cg))
	img, err := newRGBA(w, h, maxPx)
	if err != nil {
		return nil, err
	}
	cs := cfunc("CGColorSpaceCreateWithName", objc.Global("kCGColorSpaceSRGB"))
	if cs == 0 {
		return nil, errors.New("screenshot: no sRGB colour space")
	}
	defer cfunc("CGColorSpaceRelease", cs)
	var pin runtime.Pinner
	pin.Pin(&img.Pix[0])
	defer pin.Unpin()
	bc := cfunc("CGBitmapContextCreate", unsafe.Pointer(&img.Pix[0]), uintptr(w), uintptr(h), uintptr(8),
		uintptr(img.Stride), cs, uint32(kCGImageAlphaPremultipliedLast|kCGBitmapByteOrder32Big))
	if bc == 0 {
		return nil, errors.New("screenshot: CGBitmapContextCreate failed")
	}
	var full objc.Rect
	full.Size.W, full.Size.H = float64(w), float64(h)
	cfunc("CGContextDrawImage", bc, full, cg)
	cfunc("CGContextRelease", bc)
	runtime.KeepAlive(img)
	return opaque(img), nil
}

// windowInfo returns a window's owner PID, whether it is on screen, and
// its bounds in points, from CGWindowListCopyWindowInfo (readable
// without the permission). ok is false if there is no such window.
func windowInfo(id uint32) (pid int64, onScreen bool, bounds image.Rectangle, ok bool) {
	arr := cfunc("CGWindowListCopyWindowInfo", uint32(kCGWindowListOptionIncludingWindow), id)
	if arr == 0 {
		return 0, false, image.Rectangle{}, false
	}
	defer cfunc("CFRelease", arr)
	if cfunc("CFArrayGetCount", arr) == 0 {
		return 0, false, image.Rectangle{}, false
	}
	d := cfunc("CFArrayGetValueAtIndex", arr, uintptr(0))
	if n := cfunc("CFDictionaryGetValue", d, objc.Global("kCGWindowOwnerPID")); n != 0 {
		cfunc("CFNumberGetValue", n, uintptr(kCFNumberSInt64Type), unsafe.Pointer(&pid))
	}
	if b := cfunc("CFDictionaryGetValue", d, objc.Global("kCGWindowIsOnscreen")); b != 0 {
		onScreen = cbool("CFBooleanGetValue", b)
	}
	if bd := cfunc("CFDictionaryGetValue", d, objc.Global("kCGWindowBounds")); bd != 0 {
		var r objc.Rect
		if cbool("CGRectMakeWithDictionaryRepresentation", bd, unsafe.Pointer(&r)) {
			bounds = rectOf(r)
		}
	}
	return pid, onScreen, bounds, true
}

func window(ctx context.Context, id uintptr, o *Options) (*Shot, error) {
	if err := loadCG(); err != nil {
		return nil, err
	}
	if id == 0 || uint64(id) > math.MaxUint32 {
		return nil, ErrNoWindow
	}
	wid := uint32(id)
	pid, onScreen, bounds, ok := windowInfo(wid)
	if !ok || !onScreen {
		return nil, ErrNoWindow
	}
	// A window of this program needs no permission, but only when this
	// process captures it: screencapture(1) is another process.
	own := pid == int64(os.Getpid()) && haveCGCapture()
	if !own && !hasPermission() {
		return nil, ErrPermission
	}
	if !bounds.Empty() {
		if err := checkEstimate(bounds, o.maxPixels()); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var img *image.RGBA
	err := errNoImage
	if haveCGCapture() {
		null := objc.Rect{Origin: objc.Point{X: math.Inf(1), Y: math.Inf(1)}}
		img, err = cgCapture(null, kCGWindowListOptionIncludingWindow, wid, kCGWindowImageBoundsIgnoreFraming, o)
	}
	if errors.Is(err, errNoImage) {
		// The window may have closed meanwhile.
		if _, onScreen, _, ok := windowInfo(wid); !ok || !onScreen {
			return nil, ErrNoWindow
		}
		if !hasPermission() {
			return nil, ErrPermission
		}
		img, err = screencapture(ctx, o, "-o", "-l"+strconv.FormatUint(uint64(wid), 10))
	}
	if err != nil {
		return nil, err
	}
	shot := &Shot{Image: img, Bounds: bounds}
	if bounds.Dx() > 0 {
		shot.Scale = float64(img.Rect.Dx()) / float64(bounds.Dx())
	}
	return shot, nil
}

func pick(ctx context.Context, o *Options) (*Shot, error) {
	// Without the permission the picked image would show only the
	// wallpaper and this program's windows.
	if !hasPermission() {
		return nil, ErrPermission
	}
	img, err := screencapture(ctx, o, "-i")
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img}, nil
}

// screencapturePath is the tool; tests change it.
var screencapturePath = "/usr/sbin/screencapture"

// screencapture runs screencapture(1) with args into a fresh temporary
// folder, decodes the PNG it wrote and removes the folder. No file
// means the user cancelled (-i) or macOS refused.
func screencapture(ctx context.Context, o *Options, args ...string) (*image.RGBA, error) {
	dir, err := os.MkdirTemp("", "radlib-screenshot-")
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "shot.png")
	cmd := exec.CommandContext(ctx, screencapturePath, append(append([]string{"-x", "-t", "png"}, args...), out)...)
	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(out); err != nil {
		var exit *exec.ExitError
		switch {
		case args[0] == "-i" && (runErr == nil || errors.As(runErr, &exit)): // Esc, whatever the exit status
			return nil, ErrCancelled
		case runErr != nil:
			return nil, fmt.Errorf("screenshot: screencapture: %w", runErr)
		}
		return nil, ErrPermission
	}
	data, err := readImage(ctx, out)
	if err != nil {
		return nil, err
	}
	return decodeSRGB(data, o.maxPixels())
}

// decodeSRGB decodes a PNG screencapture(1) wrote. Its pixels are in the
// display's colour space (Display P3 on recent Macs), which a profile in
// the file names and image/png ignores, so ImageIO reads it and it is
// drawn into sRGB, as CoreGraphics' own captures are.
func decodeSRGB(data []byte, maxPx int) (*image.RGBA, error) {
	if _, err := checkFile(data, maxPx); err != nil {
		return nil, err
	}
	if err := loadCG(); err != nil {
		return nil, err
	}
	if err := objc.Framework("ImageIO"); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	cfData := cfunc("CFDataCreate", uintptr(0), unsafe.Pointer(&data[0]), len(data))
	if cfData == 0 {
		return nil, errors.New("screenshot: CFDataCreate failed")
	}
	defer cfunc("CFRelease", cfData)
	src := cfunc("CGImageSourceCreateWithData", cfData, uintptr(0))
	if src == 0 {
		return nil, errors.New("screenshot: image file: ImageIO cannot read it")
	}
	defer cfunc("CFRelease", src)
	cg := cfunc("CGImageSourceCreateImageAtIndex", src, uintptr(0), uintptr(0))
	if cg == 0 {
		return nil, errors.New("screenshot: image file: ImageIO cannot read it")
	}
	defer cfunc("CGImageRelease", cg)
	return drawRGBA(cg, maxPx)
}
