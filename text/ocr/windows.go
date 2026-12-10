//go:build windows

package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"runtime"
	"sort"
	"syscall"
	"time"
	"unsafe"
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
	combase                    = syscall.NewLazyDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRaw    = combase.NewProc("WindowsGetStringRawBuffer")
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var (
	iidOcrEngineStatics      = guid{0x5bffa85a, 0x3384, 0x3540, [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	iidSoftwareBitmapStatics = guid{0xdf0385db, 0x672f, 0x4a9d, [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	iidCryptoBufferStatics   = guid{0x320b7e22, 0x3cb0, 0x4cdf, [8]byte{0x86, 0x63, 0x1d, 0x28, 0x91, 0x00, 0x65, 0xeb}}
	iidAsyncInfo             = guid{0x00000036, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidClosable              = guid{0x30d5a829, 0x7fa4, 0x4026, [8]byte{0x83, 0xbb, 0xd7, 0x5b, 0xae, 0x4e, 0xa9, 0x9e}}
)

// Vtable slots. Every WinRT interface starts with IUnknown (0-2) and
// IInspectable (3-5).
const (
	slotQueryInterface = 0
	slotRelease        = 2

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

// call calls method slot of the COM or WinRT object obj. Out-parameters
// are passed as uintptr(unsafe.Pointer(&x)) in the argument list itself.
// Like syscall.LazyProc.Call, call is marked uintptrescapes, so every
// such x is put on the heap (which the garbage collector does not move)
// and kept alive until call returns. Without it x stays on the
// goroutine stack, which can move between the conversion and the
// system call, and Windows would write the result into the old stack
// (#74). Converting a pointer earlier and passing the uintptr variable
// is not safe. TestWinRTOutParamsOnHeap checks this for every call.
//
//go:uintptrescapes
func call(obj unsafe.Pointer, slot int, args ...uintptr) error {
	vt := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vt, slot*int(unsafe.Sizeof(uintptr(0)))))
	hr, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("ocr: winrt call failed: HRESULT 0x%08x", uint32(hr))
	}
	return nil
}

// release calls IUnknown::Release on obj. It takes no Go pointers, so
// it needs no uintptrescapes.
func release(obj unsafe.Pointer) {
	if obj != nil {
		vt := *(*unsafe.Pointer)(obj)
		fn := *(*uintptr)(unsafe.Add(vt, slotRelease*int(unsafe.Sizeof(uintptr(0)))))
		syscall.SyscallN(fn, uintptr(obj))
	}
}

func hstring(s string) (uintptr, error) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("ocr: WindowsCreateString: 0x%08x", uint32(hr))
	}
	return h, nil
}

func freeHstring(h uintptr) {
	if h != 0 {
		procWindowsDeleteString.Call(h)
	}
}

func goString(h uintptr) string {
	if h == 0 {
		return ""
	}
	var n uint32
	p, _, _ := procWindowsGetStringRaw.Call(h, uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	// The buffer belongs to the HSTRING, outside the Go heap; convert
	// through a variable's address so vet's uintptr check does not apply.
	buf := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(buf), n))
}

func factory(class string, iid *guid) (unsafe.Pointer, error) {
	h, err := hstring(class)
	if err != nil {
		return nil, err
	}
	defer freeHstring(h)
	var f unsafe.Pointer
	hr, _, _ := procRoGetActivationFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f)))
	if int32(hr) < 0 || f == nil {
		return nil, fmt.Errorf("%w: %s: 0x%08x", ErrUnsupported, class, uint32(hr))
	}
	return f, nil
}

func initThread() error {
	if err := procRoInitialize.Find(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	hr, _, _ := procRoInitialize.Call(1) // RO_INIT_MULTITHREADED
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
	if o.MaxPixels <= 0 {
		o.MaxPixels = DefaultMaxPixels
	}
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
	if call(statics, slotOcrStaticsMaxImageDimension, uintptr(unsafe.Pointer(&dim))) == nil && dim > 0 {
		e.maxDim = int(dim)
	} else {
		e.maxDim = 2600
	}
	release(eng)
	release(statics)
	return e, nil
}

func (e *Windows) engine() (eng, statics unsafe.Pointer, err error) {
	statics, err = factory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
	if err != nil {
		return nil, nil, err
	}
	if e.lang == "" {
		err = call(statics, slotOcrStaticsTryCreateFromUser, uintptr(unsafe.Pointer(&eng)))
	} else {
		var lang unsafe.Pointer
		lang, err = newLanguage(e.lang)
		if err == nil {
			err = call(statics, slotOcrStaticsTryCreateFromLang, uintptr(lang), uintptr(unsafe.Pointer(&eng)))
			release(lang)
		}
	}
	if err == nil && eng == nil {
		err = fmt.Errorf("%w: no OCR language installed", ErrUnsupported)
	}
	if err != nil {
		release(statics)
		return nil, nil, err
	}
	return eng, statics, nil
}

var iidLanguageFactory = guid{0x9b0252ac, 0x0c27, 0x44f8, [8]byte{0xb7, 0x92, 0x97, 0x93, 0xfb, 0x66, 0xc6, 0x3e}}

// newLanguage makes a Windows.Globalization.Language.
func newLanguage(tag string) (unsafe.Pointer, error) {
	f, err := factory("Windows.Globalization.Language", &iidLanguageFactory)
	if err != nil {
		return nil, err
	}
	defer release(f)
	h, err := hstring(tag)
	if err != nil {
		return nil, err
	}
	defer freeHstring(h)
	var lang unsafe.Pointer
	if err := call(f, 6, h, uintptr(unsafe.Pointer(&lang))); err != nil { // CreateLanguage
		return nil, err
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
	defer release(statics)
	defer release(eng)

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

func (e *Windows) recognizeTile(ctx context.Context, eng unsafe.Pointer, g *image.Gray, r image.Rectangle) ([]Line, error) {
	w, h := r.Dx(), r.Dy()
	pix := make([]byte, w*h)
	for y := 0; y < h; y++ {
		copy(pix[y*w:(y+1)*w], g.Pix[(r.Min.Y+y)*g.Stride+r.Min.X:])
	}
	crypto, err := factory("Windows.Security.Cryptography.CryptographicBuffer", &iidCryptoBufferStatics)
	if err != nil {
		return nil, err
	}
	defer release(crypto)
	var buf unsafe.Pointer
	if err := call(crypto, slotCryptoCreateFromByteArray, uintptr(len(pix)), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&buf))); err != nil {
		return nil, err
	}
	runtime.KeepAlive(pix)
	defer release(buf)
	bs, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapStatics)
	if err != nil {
		return nil, err
	}
	defer release(bs)
	var bmp unsafe.Pointer
	if err := call(bs, slotBitmapStaticsCreateCopyFromBuffer, uintptr(buf), pixelFormatGray8, uintptr(w), uintptr(h), uintptr(unsafe.Pointer(&bmp))); err != nil {
		return nil, err
	}
	defer func() {
		var cl unsafe.Pointer
		if call(bmp, slotQueryInterface, uintptr(unsafe.Pointer(&iidClosable)), uintptr(unsafe.Pointer(&cl))) == nil {
			call(cl, slotClosableClose)
			release(cl)
		}
		release(bmp)
	}()
	var op unsafe.Pointer
	if err := call(eng, slotOcrEngineRecognizeAsync, uintptr(bmp), uintptr(unsafe.Pointer(&op))); err != nil {
		return nil, err
	}
	defer release(op)
	var info unsafe.Pointer
	if err := call(op, slotQueryInterface, uintptr(unsafe.Pointer(&iidAsyncInfo)), uintptr(unsafe.Pointer(&info))); err != nil {
		return nil, err
	}
	defer release(info)
	for wait := time.Millisecond; ; wait = min(wait*2, 20*time.Millisecond) {
		var st int32
		if err := call(info, slotAsyncInfoStatus, uintptr(unsafe.Pointer(&st))); err != nil {
			return nil, err
		}
		if st == asyncDone {
			break
		}
		if st != asyncStarted {
			var code int32
			call(info, slotAsyncInfoErrorCode, uintptr(unsafe.Pointer(&code)))
			return nil, fmt.Errorf("ocr: recognition failed: status %d, HRESULT 0x%08x", st, uint32(code))
		}
		if ctx.Err() != nil {
			call(info, slotAsyncInfoCancel)
			return nil, fmt.Errorf("ocr: %w", ctx.Err())
		}
		time.Sleep(wait)
	}
	var res unsafe.Pointer
	if err := call(op, slotAsyncOpGetResults, uintptr(unsafe.Pointer(&res))); err != nil {
		return nil, err
	}
	defer release(res)
	var lines unsafe.Pointer
	if err := call(res, slotOcrResultLines, uintptr(unsafe.Pointer(&lines))); err != nil {
		return nil, err
	}
	defer release(lines)
	var n uint32
	if err := call(lines, slotVectorViewSize, uintptr(unsafe.Pointer(&n))); err != nil {
		return nil, err
	}
	var out []Line
	for i := uint32(0); i < n; i++ {
		var ln unsafe.Pointer
		if err := call(lines, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&ln))); err != nil {
			return nil, err
		}
		l, err := readLine(ln, r.Min)
		release(ln)
		if err != nil {
			return nil, err
		}
		if len(l.Words) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

func readLine(ln unsafe.Pointer, off image.Point) (Line, error) {
	var l Line
	var words unsafe.Pointer
	if err := call(ln, slotOcrLineWords, uintptr(unsafe.Pointer(&words))); err != nil {
		return l, err
	}
	defer release(words)
	var n uint32
	if err := call(words, slotVectorViewSize, uintptr(unsafe.Pointer(&n))); err != nil {
		return l, err
	}
	for i := uint32(0); i < n; i++ {
		var wd unsafe.Pointer
		if err := call(words, slotVectorViewGetAt, uintptr(i), uintptr(unsafe.Pointer(&wd))); err != nil {
			return l, err
		}
		var rc rect
		var hs uintptr
		err1 := call(wd, slotOcrWordBoundingRect, uintptr(unsafe.Pointer(&rc)))
		err2 := call(wd, slotOcrWordText, uintptr(unsafe.Pointer(&hs)))
		release(wd)
		if err1 != nil {
			return l, err1
		}
		if err2 != nil {
			return l, err2
		}
		text := goString(hs)
		freeHstring(hs)
		box := image.Rect(int(math.Floor(float64(rc.X))), int(math.Floor(float64(rc.Y))),
			int(math.Ceil(float64(rc.X+rc.W))), int(math.Ceil(float64(rc.Y+rc.H)))).Add(off)
		l.Words = append(l.Words, Word{Text: text, Bounds: box, Confidence: -1})
		l.Bounds = l.Bounds.Union(box)
	}
	return l, nil
}
