//go:build windows

package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"sort"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows is the Windows.Media.Ocr engine, built into Windows 10 and
// 11. Calls are serialized; it is safe for concurrent use.
type Windows struct {
	o      Options
	lang   string
	sem    chan struct{}
	maxDim int
}

var (
	iidOcrEngineStatics      = wincom.MustGUID("{5bffa85a-3384-3540-9940-699120d428a8}")
	iidSoftwareBitmapStatics = wincom.MustGUID("{df0385db-672f-4a9d-806e-c2442f343e86}")
	iidCryptoBufferStatics   = wincom.MustGUID("{320b7e22-3cb0-4cdf-8663-1d28910065eb}")
	iidAsyncInfo             = wincom.MustGUID("{00000036-0000-0000-c000-000000000046}")
	iidClosable              = wincom.MustGUID("{30d5a829-7fa4-4026-83bb-d75bae4ea99e}")
)

// Vtable slots. Every WinRT interface starts with IUnknown (0-2) and
// IInspectable (3-5).
const (
	slotOcrStaticsMaxImageDimension = 6
	slotOcrStaticsTryCreateFromLang = 9
	slotOcrStaticsTryCreateFromUser = 10
	slotOcrEngineRecognizeAsync     = 6
	slotOcrResultLines              = 6
	slotOcrLineWords                = 6
	slotOcrWordBoundingRect         = 6
	slotOcrWordText                 = 7

	slotBitmapStaticsCreateCopyFromBuffer = 9
	slotCryptoCreateFromByteArray         = 9

	slotAsyncInfoStatus     = 7
	slotAsyncInfoErrorCode  = 8
	slotAsyncInfoCancel     = 9
	slotAsyncOpGetResults   = 8
	slotVectorViewGetAt     = 6
	slotVectorViewSize      = 7
	slotClosableClose       = 6
	pixelFormatGray8        = 62
	asyncStarted, asyncDone = 0, 1
)

// winErr turns the HRESULT of wincom.Call into an error. Out-parameters
// go to wincom.Call as uintptr(unsafe.Pointer(&x)) in its argument list
// itself, never through a variable: see wincom.Call, and
// TestWinRTOutParamsOnHeap, which checks this (#74).
func winErr(hr win32.HRESULT) error {
	if hr < 0 {
		return fmt.Errorf("ocr: winrt call failed: HRESULT 0x%08x", uint32(hr))
	}
	return nil
}

func factory(class string, iid *wincom.GUID) (uintptr, error) {
	f, err := wincom.ActivationFactory(class, iid)
	if err != nil {
		var hr win32.HRESULT // stays 0 when no factory came back
		errors.As(err, &hr)
		return 0, fmt.Errorf("%w: %s: 0x%08x", ErrUnsupported, class, uint32(hr))
	}
	return f, nil
}

func initThread() error {
	hr, err := wincom.RoInitialize()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	// S_OK, S_FALSE (already initialized) and RPC_E_CHANGED_MODE (the
	// thread is STA; WinRT still works) are all fine.
	if int32(hr) < 0 && uint32(hr) != 0x80010106 {
		return fmt.Errorf("ocr: RoInitialize: 0x%08x", uint32(hr))
	}
	return nil
}

// NewWindows checks that Windows.Media.Ocr is present and has a
// language to read, and returns the engine. It returns an error
// wrapping ErrUnsupported when it is not.
func NewWindows(opt *Options) (*Windows, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o.MaxPixels = maxPixels(o.MaxPixels)
	e := &Windows{o: o, lang: o.Language, sem: make(chan struct{}, 1)}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initThread(); err != nil {
		return nil, err
	}
	eng, statics, err := e.engine()
	if err != nil {
		return nil, err
	}
	var dim uint32
	if winErr(wincom.Call(statics, slotOcrStaticsMaxImageDimension, uintptr(unsafe.Pointer(&dim)))) == nil && dim > 0 {
		e.maxDim = int(dim)
	} else {
		e.maxDim = 2600
	}
	wincom.Release(eng)
	wincom.Release(statics)
	return e, nil
}

func (e *Windows) engine() (eng, statics uintptr, err error) {
	statics, err = factory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
	if err != nil {
		return 0, 0, err
	}
	if e.lang == "" {
		err = winErr(wincom.Call(statics, slotOcrStaticsTryCreateFromUser, uintptr(unsafe.Pointer(&eng))))
	} else {
		var lang uintptr
		lang, err = newLanguage(e.lang)
		if err == nil {
			err = winErr(wincom.Call(statics, slotOcrStaticsTryCreateFromLang, lang, uintptr(unsafe.Pointer(&eng))))
			wincom.Release(lang)
		}
	}
	if err == nil && eng == 0 {
		err = fmt.Errorf("%w: no OCR language installed", ErrUnsupported)
	}
	if err != nil {
		wincom.Release(statics)
		return 0, 0, err
	}
	return eng, statics, nil
}

var iidLanguageFactory = wincom.MustGUID("{9b0252ac-0c27-44f8-b792-9793fb66c63e}")

// newLanguage makes a Windows.Globalization.Language.
func newLanguage(tag string) (uintptr, error) {
	f, err := factory("Windows.Globalization.Language", &iidLanguageFactory)
	if err != nil {
		return 0, err
	}
	defer wincom.Release(f)
	h, err := wincom.NewHString(tag)
	if err != nil {
		return 0, err
	}
	defer h.Free()
	var lang uintptr
	if err := winErr(wincom.Call(f, 6, uintptr(h), uintptr(unsafe.Pointer(&lang)))); err != nil { // CreateLanguage
		return 0, err
	}
	return lang, nil
}

// Recognize reads the text in img. Images larger than the engine's
// maximum dimension are read in overlapping tiles.
func (e *Windows) Recognize(ctx context.Context, img image.Image) ([]Line, error) {
	b, err := checkImage(img, e.o.MaxPixels)
	if err != nil {
		return nil, err
	}
	if b.Empty() {
		return nil, nil
	}
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("ocr: %w", ctx.Err())
	}
	defer func() { <-e.sem }()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initThread(); err != nil {
		return nil, err
	}
	eng, statics, err := e.engine()
	if err != nil {
		return nil, err
	}
	defer wincom.Release(statics)
	defer wincom.Release(eng)

	gray := toGray(img)
	tile := e.maxDim
	ov := min(tile/8, 300)
	var out []Line
	for ty := 0; ty < b.Dy(); ty += tile - ov {
		for tx := 0; tx < b.Dx(); tx += tile - ov {
			r := image.Rect(tx, ty, min(tx+tile, b.Dx()), min(ty+tile, b.Dy()))
			lines, err := e.recognizeTile(ctx, eng, gray, r)
			if err != nil {
				return nil, err
			}
			for _, l := range lines {
				// keep a line from the tile where it is not cut by the
				// tile edge: its centre must lie in the tile's own part
				c := l.Bounds.Min.Add(l.Bounds.Max).Div(2)
				own := image.Rect(r.Min.X+ov/2, r.Min.Y+ov/2, r.Max.X-ov/2, r.Max.Y-ov/2)
				if r.Min.X == 0 {
					own.Min.X = 0
				}
				if r.Min.Y == 0 {
					own.Min.Y = 0
				}
				if r.Max.X == b.Dx() {
					own.Max.X = b.Dx()
				}
				if r.Max.Y == b.Dy() {
					own.Max.Y = b.Dy()
				}
				if !c.In(own) {
					continue
				}
				l.Bounds = l.Bounds.Add(b.Min)
				for i := range l.Words {
					l.Words[i].Bounds = l.Words[i].Bounds.Add(b.Min)
				}
				out = append(out, l)
			}
			if r.Max.X == b.Dx() {
				break
			}
		}
		if ty+tile >= b.Dy() {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bounds.Min.Y < out[j].Bounds.Min.Y })
	return out, nil
}

func toGray(img image.Image) *image.Gray {
	if g, ok := img.(*image.Gray); ok && g.Rect.Min == (image.Point{}) && g.Stride == g.Rect.Dx() {
		return g
	}
	b := img.Bounds()
	g := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, gg, bb, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r += 0xffff - a
			gg += 0xffff - a
			bb += 0xffff - a
			g.Pix[y*g.Stride+x] = uint8((19595*r + 38470*gg + 7471*bb + 1<<15) >> 24)
		}
	}
	return g
}

type rect struct{ X, Y, W, H float32 }

func (e *Windows) recognizeTile(ctx context.Context, eng uintptr, g *image.Gray, r image.Rectangle) ([]Line, error) {
	w, h := r.Dx(), r.Dy()
	pix := make([]byte, w*h)
	for y := 0; y < h; y++ {
		copy(pix[y*w:(y+1)*w], g.Pix[(r.Min.Y+y)*g.Stride+r.Min.X:])
	}
	crypto, err := factory("Windows.Security.Cryptography.CryptographicBuffer", &iidCryptoBufferStatics)
	if err != nil {
		return nil, err
	}
	defer wincom.Release(crypto)
	var buf uintptr
	if err := winErr(wincom.Call(crypto, slotCryptoCreateFromByteArray, uintptr(len(pix)), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&buf)))); err != nil {
		return nil, err
	}
	runtime.KeepAlive(pix)
	defer wincom.Release(buf)
	bs, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapStatics)
	if err != nil {
		return nil, err
	}
	defer wincom.Release(bs)
	var bmp uintptr
	if err := winErr(wincom.Call(bs, slotBitmapStaticsCreateCopyFromBuffer, buf, pixelFormatGray8, uintptr(w), uintptr(h), uintptr(unsafe.Pointer(&bmp)))); err != nil {
		return nil, err
	}
	defer func() {
		if cl, err := wincom.QueryInterface(bmp, &iidClosable); err == nil {
			wincom.Call(cl, slotClosableClose)
			wincom.Release(cl)
		}
		wincom.Release(bmp)
	}()
	var op uintptr
	if err := winErr(wincom.Call(eng, slotOcrEngineRecognizeAsync, bmp, uintptr(unsafe.Pointer(&op)))); err != nil {
		return nil, err
	}
	defer wincom.Release(op)
	info, err := wincom.QueryInterface(op, &iidAsyncInfo)
	if err != nil {
		var hr win32.HRESULT
		errors.As(err, &hr)
		return nil, winErr(hr)
	}
	defer wincom.Release(info)
	for wait := time.Millisecond; ; wait = min(wait*2, 20*time.Millisecond) {
		var st int32
		if err := winErr(wincom.Call(info, slotAsyncInfoStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
			return nil, err
		}
		if st == asyncDone {
			break
		}
		if st != asyncStarted {
			var code int32
			wincom.Call(info, slotAsyncInfoErrorCode, uintptr(unsafe.Pointer(&code)))
			return nil, fmt.Errorf("ocr: recognition failed: status %d, HRESULT 0x%08x", st, uint32(code))
		}
		if ctx.Err() != nil {
			wincom.Call(info, slotAsyncInfoCancel)
			return nil, fmt.Errorf("ocr: %w", ctx.Err())
		}
		time.Sleep(wait)
	}
	var res uintptr
	if err := winErr(wincom.Call(op, slotAsyncOpGetResults, uintptr(unsafe.Pointer(&res)))); err != nil {
		return nil, err
	}
	defer wincom.Release(res)
	var lines uintptr
	if err := winErr(wincom.Call(res, slotOcrResultLines, uintptr(unsafe.Pointer(&lines)))); err != nil {
		return nil, err
	}
	defer wincom.Release(lines)
	var n uint32
	if err := winErr(wincom.Call(lines, slotVectorViewSize, uintptr(unsafe.Pointer(&n)))); err != nil {
		return nil, err
	}
	var out []Line
	for i := uint32(0); i < n; i++ {
		var ln uintptr
		if err := winErr(wincom.Call(lines, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&ln)))); err != nil {
			return nil, err
		}
		l, err := readLine(ln, r.Min)
		wincom.Release(ln)
		if err != nil {
			return nil, err
		}
		if len(l.Words) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

func readLine(ln uintptr, off image.Point) (Line, error) {
	var l Line
	var words uintptr
	if err := winErr(wincom.Call(ln, slotOcrLineWords, uintptr(unsafe.Pointer(&words)))); err != nil {
		return l, err
	}
	defer wincom.Release(words)
	var n uint32
	if err := winErr(wincom.Call(words, slotVectorViewSize, uintptr(unsafe.Pointer(&n)))); err != nil {
		return l, err
	}
	for i := uint32(0); i < n; i++ {
		var wd uintptr
		if err := winErr(wincom.Call(words, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&wd)))); err != nil {
			return l, err
		}
		var rc rect
		var hs uintptr
		err1 := winErr(wincom.Call(wd, slotOcrWordBoundingRect, uintptr(unsafe.Pointer(&rc))))
		err2 := winErr(wincom.Call(wd, slotOcrWordText, uintptr(unsafe.Pointer(&hs))))
		wincom.Release(wd)
		if err1 != nil {
			return l, err1
		}
		if err2 != nil {
			return l, err2
		}
		str := wincom.HString(hs)
		text := str.String()
		str.Free()
		box := image.Rect(int(math.Floor(float64(rc.X))), int(math.Floor(float64(rc.Y))),
			int(math.Ceil(float64(rc.X+rc.W))), int(math.Ceil(float64(rc.Y+rc.H)))).Add(off)
		l.Words = append(l.Words, Word{Text: text, Bounds: box, Confidence: -1})
		l.Bounds = l.Bounds.Union(box)
	}
	return l, nil
}
