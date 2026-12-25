//go:build windows

package print

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

var (
	comdlg32 = win32.NewDLL("comdlg32.dll")
	gdi32    = win32.NewDLL("gdi32.dll")
	user32   = win32.NewDLL("user32.dll")

	procPrintDlgEx           = comdlg32.Proc("PrintDlgExW")
	procCommDlgExtendedError = comdlg32.Proc("CommDlgExtendedError")
	procStartDoc             = gdi32.Proc("StartDocW")
	procStartPage            = gdi32.Proc("StartPage")
	procEndPage              = gdi32.Proc("EndPage")
	procEndDoc               = gdi32.Proc("EndDoc")
	procAbortDoc             = gdi32.Proc("AbortDoc")
	procStretchDIBits        = gdi32.Proc("StretchDIBits")
	procCreateFont           = gdi32.Proc("CreateFontW")
	procSetTextColor         = gdi32.Proc("SetTextColor")
	procSetBkMode            = gdi32.Proc("SetBkMode")
	procSetTextAlign         = gdi32.Proc("SetTextAlign")
	procTextOut              = gdi32.Proc("TextOutW")
	procEnumThreadWindows    = user32.Proc("EnumThreadWindows")
	procIsWindowVisible      = user32.Proc("IsWindowVisible")
	procSetStretchBltMode    = gdi32.Proc("SetStretchBltMode")
	procSetBrushOrgEx        = gdi32.Proc("SetBrushOrgEx")
)

const (
	gmemMoveable  = 0x2
	logPixelsX    = 88
	logPixelsY    = 90
	physWidth     = 110
	physHeight    = 111
	physOffsetX   = 112
	physOffsetY   = 113
	dibRGBColors  = 0
	srcCopy       = 0x00CC0020
	biRGB         = 0
	transparentBk = 1
	taCenter      = 6
	taBaseline    = 24
	wmCommand     = 0x0111
	idCancel      = 2
	fwNormal      = 400
	halftone      = 4 // SetStretchBltMode
	wsPopup       = 0x80000000
)

// errDialogFailed is PrintDlgEx failing (an HRESULT < 0), as when it
// refuses the DEVMODE or DEVNAMES it was given; never a choice of the
// user's.
var errDialogFailed = errors.New("print: PrintDlgEx failed")

// docInfo is DOCINFOW.
type docInfo struct {
	Size     int32
	DocName  *uint16
	Output   *uint16
	Datatype *uint16
	Type     uint32
}

// run shows PrintDlgEx and prints j.content as raster pages through
// GDI. A finished PDF can't be printed: Windows has no PDF renderer.
func run(ctx context.Context, opt *Options, j job) (*Setup, error) {
	if j.content == nil {
		return nil, fmt.Errorf("%w: Windows can print widgets, not a finished PDF", ErrUnavailable)
	}
	var o Options
	if opt != nil {
		o = *opt
	}
	str := o.Strings.filled()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := procPrintDlgEx.Find(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	// The dialog's COM state and its windows belong to this thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED); err == nil {
		defer win32.CoUninitialize()
	}

	res, err := dialog(ctx, &o)
	if err != nil {
		return nil, err
	}
	defer win32.DeleteDC(win32.HDC(res.dc))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	err = printPages(ctx, res, &o, j, jobTitle(&o, str))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	return res.setup, nil
}

// dialogResult is what the dialog gave: a DC for the printer, the
// user's settings, the pages to print. Copies and collation are the
// driver's: they are in the DC's DEVMODE (PD_USEDEVMODECOPIESANDCOLL).
type dialogResult struct {
	dc     uintptr
	paper  paper
	setup  *Setup
	ranges []pageRange
}

// dialog shows PrintDlgEx, starting from o.Setup's choices; if the
// dialog refuses them (a printer that is gone), it starts again from
// the defaults.
func dialog(ctx context.Context, o *Options) (*dialogResult, error) {
	prefs, ranges := prefsFromSetup(o.Setup), dialogRanges(o.Setup)
	res, err := showDialog(ctx, o, prefs, ranges)
	if errors.Is(err, errDialogFailed) && ctx.Err() == nil && (prefs != (devPrefs{}) || ranges != nil) {
		res, err = showDialog(ctx, o, devPrefs{}, nil)
	}
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return res, err
}

// dlgMem is the memory PrintDlgEx works on: one heap object, so the
// page ranges, which PRINTDLGEX holds only as an address, can't sit on
// a goroutine stack that moves while the dialog runs.
type dlgMem struct {
	pd     printDlgEx
	ranges [maxPageRanges]pageRange
}

func showDialog(ctx context.Context, o *Options, prefs devPrefs, ranges []pageRange) (*dialogResult, error) {
	m := new(dlgMem)
	pd := &m.pd
	*pd = printDlgEx{
		Owner: parseWindowsParent(o.Parent),
		// With PD_USEDEVMODECOPIESANDCOLL the copies and collation go
		// to the driver through the DEVMODE (nCopies comes back 1).
		Flags:          pdReturnDC | pdNoSelection | pdNoCurrentPage | pdUseDevModeCopiesAndColl,
		NMaxPageRanges: maxPageRanges,
		PageRanges:     uintptr(unsafe.Pointer(&m.ranges[0])),
		MinPage:        1,
		MaxPage:        maxDialogPage,
		Copies:         1,
		StartPage:      startPageGeneral,
	}
	pd.StructSize = uint32(unsafe.Sizeof(*pd))
	if len(ranges) > 0 {
		pd.Flags |= pdPageNums
		pd.NPageRanges = uint32(copy(m.ranges[:], ranges))
	}
	if pd.Owner == 0 {
		// PrintDlgEx needs an owner window: a hidden one of this
		// thread's own.
		h, err := win32.CreateWindowEx(0, "STATIC", "", wsPopup, 0, 0, 0, 0, 0, 0, win32.GetModuleHandle(), 0)
		if err != nil {
			return nil, fmt.Errorf("print: no owner window for the print dialog: %w", err)
		}
		defer win32.DestroyWindow(h)
		pd.Owner = uintptr(h)
	}
	if prefs != (devPrefs{}) {
		var err error
		if pd.DevMode, err = globalBytes(prefs.devmode()); err != nil {
			return nil, err
		}
		if prefs.printer != "" {
			if pd.DevNames, err = globalBytes(devnames(prefs.printer)); err != nil {
				win32.GlobalFree(win32.Handle(pd.DevMode))
				return nil, err
			}
		}
	}
	defer func() {
		if pd.DevMode != 0 {
			win32.GlobalFree(win32.Handle(pd.DevMode))
		}
		if pd.DevNames != 0 {
			win32.GlobalFree(win32.Handle(pd.DevNames))
		}
	}()

	stop := closeOnDone(ctx, win32.GetCurrentThreadId())
	hr, _, _ := procPrintDlgEx.Call(uintptr(unsafe.Pointer(pd)))
	stop()
	runtime.KeepAlive(m)
	if int32(hr) < 0 {
		code, _, _ := procCommDlgExtendedError.Call()
		return nil, fmt.Errorf("%w: HRESULT %#x, error %#x", errDialogFailed, uint32(hr), uint32(code))
	}
	if pd.ResultAction != pdResultPrint {
		if pd.DC != 0 {
			win32.DeleteDC(win32.HDC(pd.DC))
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrCancelled
	}
	if pd.DC == 0 {
		return nil, errors.New("print: the print dialog gave no printer")
	}
	dc := win32.HDC(pd.DC)
	caps := func(i int32) float64 { return float64(win32.GetDeviceCaps(dc, i)) }
	res := &dialogResult{dc: pd.DC, paper: paper{
		dpiX: caps(logPixelsX), dpiY: caps(logPixelsY),
		w: caps(physWidth), h: caps(physHeight),
		offX: caps(physOffsetX), offY: caps(physOffsetY),
	}}
	if !res.paper.ok() {
		win32.DeleteDC(dc)
		return nil, fmt.Errorf("print: the printer reports an unusable page %+v", res.paper)
	}
	got := parseDevmode(globalRead(pd.DevMode, devmodeSize))
	if name := parseDevnames(globalRead(pd.DevNames, 8+2*maxPrinterNameChars)); name != "" {
		got.printer = name
	}
	if pd.Flags&pdPageNums != 0 {
		res.ranges = append(res.ranges, m.ranges[:min(int(pd.NPageRanges), maxPageRanges)]...)
	}
	res.setup = res.paper.setup(got)
	res.setup.Pages = setupRanges(res.ranges)
	return res, nil
}

// printPages lays the content out for the printer's paper and prints
// the chosen pages.
func printPages(ctx context.Context, res *dialogResult, o *Options, j job, title string) error {
	var po pdfexport.Options
	if o.PDF != nil {
		po = *o.PDF
	}
	d, err := newRasterDoc(j.content, po, res.paper.size(), res.paper.dpiX, res.paper.dpiY)
	if err != nil {
		return err
	}
	var pages []int
	for i := range d.pages.Len() {
		if rangesHave(res.ranges, i+1) {
			pages = append(pages, i)
		}
	}
	if len(pages) == 0 {
		return nil // the ranges chosen name no page the content has
	}

	dc := res.dc
	name, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		name, _ = syscall.UTF16PtrFromString("Document")
	}
	di := docInfo{DocName: name}
	di.Size = int32(unsafe.Sizeof(di))
	if r, _, e := procStartDoc.Call(dc, uintptr(unsafe.Pointer(&di))); int32(r) <= 0 {
		return fmt.Errorf("print: StartDoc: %w", e)
	}
	done := false
	defer func() {
		if !done {
			procAbortDoc.Call(dc)
		}
	}()
	// The image is never shrunk (newRasterDoc paints it at the size it
	// prints); HALFTONE smooths the printer's scaling up from 600 dpi.
	procSetStretchBltMode.Call(dc, halftone)
	procSetBrushOrgEx.Call(dc, 0, 0, 0)
	kx, ky, x0, y0 := res.paper.placement(d.size)
	for _, i := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r, _, e := procStartPage.Call(dc); int32(r) <= 0 {
			return fmt.Errorf("print: StartPage: %w", e)
		}
		if err := d.printPage(ctx, dc, i, kx, ky, x0, y0); err != nil {
			return err
		}
		if r, _, e := procEndPage.Call(dc); int32(r) <= 0 {
			return fmt.Errorf("print: EndPage: %w", e)
		}
	}
	if r, _, e := procEndDoc.Call(dc); int32(r) <= 0 {
		return fmt.Errorf("print: EndDoc: %w", e)
	}
	done = true
	return nil
}

// printPage draws page i band by band, and its number. kx and ky are
// device pixels per point, (x0, y0) the page's corner on the device.
func (d *rasterDoc) printPage(ctx context.Context, dc uintptr, i int, kx, ky, x0, y0 float64) error {
	w, h := d.pixels(i)
	rows := bandRows(w)
	s := gfx.NewSurface(w, min(rows, h))
	// Device pixels per image pixel, and the content area's corner.
	sx, sy := kx/d.rx, ky/d.ry
	ax, ay := x0+d.margin*kx, y0+d.margin*ky
	dw := int32(math.Round(float64(w) * sx))
	for top := 0; top < h; top += rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(rows, h-top)
		d.paint(s, i, top)
		var bi win32.BitmapInfo
		bi.Header = win32.BitmapInfoHeader{Width: int32(w), Height: -int32(n), Planes: 1, BitCount: 32, Compression: biRGB}
		bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
		// Round both edges, so bands meet without a gap or overlap.
		dy0 := int32(math.Round(ay + float64(top)*sy))
		dy1 := int32(math.Round(ay + float64(top+n)*sy))
		r, _, _ := procStretchDIBits.Call(dc,
			uintptr(int32(math.Round(ax))), uintptr(dy0), uintptr(dw), uintptr(dy1-dy0),
			0, 0, uintptr(w), uintptr(n),
			uintptr(unsafe.Pointer(&s.Pix[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors, srcCopy)
		if r == 0 {
			return errors.New("print: the printer driver did not take a page image (StretchDIBits)")
		}
	}
	if d.numbers {
		x, y, size := d.numberAt()
		textOut(dc, x0+x*kx, y0+y*ky, size*ky, fmt.Sprintf("%d / %d", i+1, d.pages.Len()))
	}
	return nil
}

// textOut draws s centred on (x, y), its baseline, in device units, in
// grey Arial size device pixels high, as pdfexport numbers pages.
func textOut(dc uintptr, x, y, size float64, s string) {
	face, _ := syscall.UTF16PtrFromString("Arial")
	font, _, _ := procCreateFont.Call(uintptr(-int32(math.Round(size))), 0, 0, 0, fwNormal, 0, 0, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(face)))
	if font == 0 {
		return
	}
	defer win32.DeleteObject(win32.HGDIOBJ(font))
	old := win32.SelectObject(win32.HDC(dc), win32.HGDIOBJ(font))
	defer win32.SelectObject(win32.HDC(dc), old)
	procSetTextColor.Call(dc, uintptr(win32.RGB(120, 120, 120)))
	procSetBkMode.Call(dc, transparentBk)
	procSetTextAlign.Call(dc, taCenter|taBaseline)
	u := syscall.StringToUTF16(s)
	procTextOut.Call(dc, uintptr(int32(math.Round(x))), uintptr(int32(math.Round(y))), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

// globalBytes copies b into a new movable global memory block, as
// PrintDlgEx takes DEVMODE and DEVNAMES.
func globalBytes(b []byte) (uintptr, error) {
	h, err := win32.GlobalAlloc(gmemMoveable, uintptr(len(b)))
	if err != nil {
		return 0, fmt.Errorf("print: %w", err)
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		win32.GlobalFree(h)
		return 0, fmt.Errorf("print: %w", err)
	}
	copy(unsafe.Slice((*byte)(p), len(b)), b)
	win32.GlobalUnlock(h)
	return uintptr(h), nil
}

// globalRead copies up to limit bytes of a global memory block.
func globalRead(h uintptr, limit int) []byte {
	if h == 0 {
		return nil
	}
	n := min(int(win32.GlobalSize(win32.Handle(h))), limit)
	if n <= 0 {
		return nil
	}
	p, err := win32.GlobalLock(win32.Handle(h))
	if err != nil {
		return nil
	}
	defer win32.GlobalUnlock(win32.Handle(h))
	return append([]byte(nil), unsafe.Slice((*byte)(p), n)...)
}

// closeOnDone presses Cancel in the dialogs of thread tid once ctx
// ends, until stop is called. The dialog may not be up yet when ctx
// ends, so it keeps trying.
func closeOnDone(ctx context.Context, tid uint32) (stop func()) {
	if ctx.Done() == nil {
		return func() {}
	}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-quit:
			return
		case <-ctx.Done():
		}
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			procEnumThreadWindows.Call(uintptr(tid), cancelProc(), 0)
			select {
			case <-quit:
				return
			case <-t.C:
			}
		}
	}()
	return func() { close(quit); wg.Wait() }
}

// cancelProc is the EnumThreadWindows callback that presses Cancel in
// each visible window; it is made once (callbacks are never freed).
var cancelProc = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if v, _, _ := procIsWindowVisible.Call(hwnd); v != 0 {
			win32.PostMessage(win32.HWND(hwnd), wmCommand, idCancel, 0)
		}
		return 1
	})
})
