package print

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

// TestWinPrintStructSize: PRINTDLGEXW is 136 bytes on 64-bit Windows
// and 84 on 32-bit, and the Go struct matches on every architecture.
func TestWinPrintStructSize(t *testing.T) {
	want := uintptr(136)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 84
	}
	if got := unsafe.Sizeof(printDlgEx{}); got != want {
		t.Errorf("sizeof(printDlgEx) = %d, want %d", got, want)
	}
	if got := unsafe.Sizeof(pageRange{}); got != 8 {
		t.Errorf("sizeof(pageRange) = %d", got)
	}
}

func TestWinPrintParent(t *testing.T) {
	for _, c := range []struct {
		in   string
		want uintptr
	}{
		{windowsParent(0x1a2b3c), 0x1a2b3c},
		{"windows:ff", 0xff},
		{"", 0},
		{"x11:4a00007", 0},
		{"wayland:abc", 0},
		{"windows:", 0},
		{"windows:zz", 0},
		{"windows:-1", 0},
	} {
		if got := parseWindowsParent(c.in); got != c.want {
			t.Errorf("%q: %#x, want %#x", c.in, got, c.want)
		}
	}
	if got := windowsParent(0x1a2b3c); got != "windows:1a2b3c" {
		t.Errorf("windowsParent: %q", got)
	}
}

// TestWinPrintSetupMapping: a Setup becomes the DEVMODE the dialog
// starts from, and the DEVMODE the dialog returns comes back the same.
func TestWinPrintSetupMapping(t *testing.T) {
	s := &Setup{
		Printer: "Büro Laser", Copies: 3, Collate: Uncollated,
		Orientation: ReverseLandscape, Duplex: LongEdge,
		Paper: Paper{Name: "iso_a4", Width: 210, Height: 297},
	}
	p := prefsFromSetup(s)
	want := devPrefs{printer: "Büro Laser", copies: 3, collate: 2, landscape: 1, duplex: dmDupVertical, paper: 9}
	if p != want {
		t.Fatalf("prefs %+v, want %+v", p, want)
	}
	back := parseDevmode(p.devmode())
	if back != want {
		t.Errorf("DEVMODE round trip %+v, want %+v", back, want)
	}

	// An unknown paper goes by its size, in tenths of a millimetre.
	p = prefsFromSetup(&Setup{Paper: Paper{Width: 100, Height: 148}, Orientation: Portrait})
	if want := (devPrefs{landscape: 2, paperW: 1000, paperL: 1480}); p != want {
		t.Errorf("custom paper %+v, want %+v", p, want)
	}
	if back := parseDevmode(p.devmode()); back != p {
		t.Errorf("custom paper round trip %+v", back)
	}

	// Values the dialog can't use are left out.
	p = prefsFromSetup(&Setup{Copies: -1, Collate: "maybe", Duplex: "both", Paper: Paper{Height: 297}})
	if p != (devPrefs{}) {
		t.Errorf("junk setup %+v", p)
	}
	if prefsFromSetup(nil) != (devPrefs{}) {
		t.Error("nil setup")
	}
	if p := prefsFromSetup(&Setup{Copies: 100000}); p.copies != maxCopies {
		t.Errorf("copies %d, want the cap", p.copies)
	}

}

// TestWinPrintLongPrinterName: dmDeviceName holds 31 characters and a
// NUL. A longer name is cut there, as printer drivers cut it, and not
// through a surrogate pair.
func TestWinPrintLongPrinterName(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	for _, c := range []struct{ name, want string }{
		{x(31), x(31)},
		{x(32), x(31)},
		{x(200), x(31)},
		{x(29) + "\U0001F5A8y", x(29) + "\U0001F5A8"},
		{x(30) + "\U0001F5A8", x(30)},
	} {
		b := devPrefs{printer: c.name}.devmode()
		if got := parseDevmode(b).printer; got != c.want {
			t.Errorf("%q in DEVMODE: %q, want %q", c.name, got, c.want)
		}
		if b[2*devmodeDeviceNameChars-2] != 0 || b[2*devmodeDeviceNameChars-1] != 0 {
			t.Errorf("%q: dmDeviceName has no NUL", c.name)
		}
	}
}

func TestWinPrintParseDevmodeShort(t *testing.T) {
	full := devPrefs{copies: 2, landscape: 1}.devmode()
	for n := range devmodeFieldsEnd {
		if p := parseDevmode(full[:n]); p != (devPrefs{}) {
			t.Fatalf("%d bytes: %+v", n, p)
		}
	}
	if p := parseDevmode(full[:devmodeFieldsEnd]); p.copies != 2 || p.landscape != 1 {
		t.Errorf("minimal DEVMODE %+v", p)
	}
}

func TestWinPrintDevnames(t *testing.T) {
	for _, name := range []string{"", "PDF", "Drucker 2 — Flur"} {
		if got := parseDevnames(devnames(name)); got != name {
			t.Errorf("%q came back as %q", name, got)
		}
	}
	b := devnames("PDF")
	for n := range len(b) {
		parseDevnames(b[:n]) // must not panic
	}
	bad := bytes.Clone(b)
	bad[2] = 0xff // device offset past the end
	if got := parseDevnames(bad); got != "" {
		t.Errorf("bad offset: %q", got)
	}
	if got := parseDevnames(b[:len(b)-4]); got != "PD" && got != "PDF" {
		t.Errorf("cut name: %q", got)
	}
}

// winPrintA4At600 is A4 at 600 dpi with a 1/6 inch unprintable edge.
var winPrintA4At600 = paper{dpiX: 600, dpiY: 600, w: 4960, h: 7016, offX: 100, offY: 100}

func TestWinPrintPaperSetup(t *testing.T) {
	s := winPrintA4At600.setup(devPrefs{printer: "P", copies: 2, collate: 1, landscape: 2, duplex: dmDupHorizontal, paper: 9})
	want := Setup{Printer: "P", Copies: 2, Collate: Collated, Duplex: ShortEdge, Orientation: Portrait, Paper: s.Paper}
	if !reflect.DeepEqual(*s, want) {
		t.Errorf("setup %+v, want %+v", *s, want)
	}
	if s.Paper.Name != "iso_a4" {
		t.Errorf("paper %+v", s.Paper)
	}
	size, ok := s.PageSize()
	if !ok || math.Abs(size.Width-595.2) > 0.1 || math.Abs(size.Height-841.92) > 0.1 {
		t.Errorf("page size %v %v", size, ok)
	}

	// Landscape: the DC's page is wide, Paper keeps the upright
	// sheet and Orientation says landscape, so PageSize turns it back.
	wide := paper{dpiX: 300, dpiY: 300, w: 3508, h: 2480}
	s = wide.setup(devPrefs{landscape: 1})
	if s.Paper.Width > s.Paper.Height || s.Orientation != Landscape {
		t.Errorf("landscape setup %+v", s)
	}
	if size, _ := s.PageSize(); math.Abs(size.Width-wide.size().Width) > 1e-6 || math.Abs(size.Height-wide.size().Height) > 1e-6 {
		t.Errorf("landscape PageSize %v, want %v", size, wide.size())
	}
	// No orientation in the DEVMODE: the page's shape says.
	if s := wide.setup(devPrefs{}); s.Orientation != Landscape {
		t.Errorf("unset orientation of a wide page: %+v", s)
	}

	// A DC with a nonsense page gives no paper size.
	for _, p := range []paper{{}, {dpiX: 600, dpiY: 600, w: 1, h: 7016}, {dpiX: math.NaN(), dpiY: 600, w: 4960, h: 7016}} {
		if p.ok() {
			t.Errorf("%+v ok", p)
		}
		if _, ok := p.setup(devPrefs{}).PageSize(); ok {
			t.Errorf("%+v has a page size", p)
		}
	}
}

func TestWinPrintPlacement(t *testing.T) {
	kx, ky, x0, y0 := winPrintA4At600.placement(winPrintA4At600.size())
	if kx != 600.0/72 || ky != 600.0/72 || x0 != -100 || y0 != -100 {
		t.Errorf("A4 on A4: %v %v %v %v", kx, ky, x0, y0)
	}
	// A3 content on A4 paper shrinks to fit; Letter (wider) is scaled
	// by its width.
	kx, _, _, _ = winPrintA4At600.placement(pdf.A3)
	if f := kx / (600.0 / 72); math.Abs(f-595.2/pdf.A3.Width) > 0.01 {
		t.Errorf("A3 on A4 scale %v", f)
	}
	kx, ky, _, _ = winPrintA4At600.placement(pdf.Letter)
	if kx != ky || kx >= 600.0/72 {
		t.Errorf("Letter on A4: %v %v", kx, ky)
	}
	// A small page is printed at its size.
	if kx, _, _, _ := winPrintA4At600.placement(pdf.Size{Width: 200, Height: 300}); kx != 600.0/72 {
		t.Errorf("small page scale %v", kx)
	}
}

func TestWinPrintRanges(t *testing.T) {
	rs := []pageRange{{1, 2}, {5, 5}}
	for n, want := range map[int]bool{1: true, 2: true, 3: false, 5: true, 6: false} {
		if rangesHave(rs, n) != want {
			t.Errorf("page %d: %v", n, !want)
		}
	}
	if !rangesHave(nil, 42) {
		t.Error("no ranges must mean every page")
	}
}

// TestWinPrintRaster: the raster pages break where pdfexport's do, and
// painting a page in bands gives the same image as painting it whole.
func TestWinPrintRaster(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	var sb strings.Builder
	for range 40 {
		sb.WriteString("A paragraph of plain words that wraps over a few lines of the page, again and again.\n\n")
	}
	o := pdfexport.Options{Theme: th, PageNumbers: true}
	d, err := newRasterDoc(widget.NewMarkdownView(sb.String()), o, pdf.A4, 150, 150)
	if err != nil {
		t.Fatal(err)
	}
	if d.pages.Len() < 2 {
		t.Fatalf("%d pages", d.pages.Len())
	}
	if d.size != pdf.A4 || d.margin != 54 || d.scale != 0.75 {
		t.Errorf("defaults: %v %v %v", d.size, d.margin, d.scale)
	}
	w, h := d.pixels(0)
	if wantW := int(math.Ceil(d.pages.Width * 0.75 * 150 / 72)); w != wantW || h < 100 || float64(h) > (pdf.A4.Height-108)*150/72+1 {
		t.Errorf("page 0 image %dx%d", w, h)
	}

	whole := gfx.NewSurface(w, h)
	d.paint(whole, 0, 0)
	dark := 0
	for i := 0; i < len(whole.Pix); i += 4 {
		if whole.Pix[i] < 128 {
			dark++
		}
	}
	if dark == 0 {
		t.Fatal("page 0 is blank")
	}
	band := gfx.NewSurface(w, 37)
	for top := 0; top < h; top += band.H {
		d.paint(band, 0, top)
		n := min(band.H, h-top)
		for y := range n {
			got := band.Pix[y*band.Stride : y*band.Stride+4*w]
			want := whole.Pix[(top+y)*whole.Stride : (top+y)*whole.Stride+4*w]
			if !bytes.Equal(got, want) {
				t.Fatalf("band at %d, row %d differs from the whole page", top, y)
			}
		}
	}

	// Same page breaks as the PDF export.
	var pdfBuf bytes.Buffer
	o.Size = pdf.A4
	if err := pdfexport.Write(&pdfBuf, widget.NewMarkdownView(sb.String()), &o); err != nil {
		t.Fatal(err)
	}
	if n := len(regexp.MustCompile(`/Type\s*/Page\b`).FindAll(pdfBuf.Bytes(), -1)); n != d.pages.Len() {
		t.Errorf("PDF has %d pages, raster %d", n, d.pages.Len())
	}

	x, y, size := d.numberAt()
	if x != pdf.A4.Width/2 || y != pdf.A4.Height-27 || size != 8.5 {
		t.Errorf("page number at %v %v %v", x, y, size)
	}

	// The resolution is capped, and the bands bounded.
	d2, err := newRasterDoc(widget.NewMarkdownView("x"), o, pdf.A4, 2400, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if d2.rx != maxRasterDPI/72.0 || d2.ry != maxRasterDPI/72.0 {
		t.Errorf("raster resolution %v %v", d2.rx*72, d2.ry*72)
	}
	if r := bandRows(5000); r*5000*4 > maxBandBytes || r < 1 {
		t.Errorf("bandRows(5000) = %d", r)
	}
	if bandRows(1<<30) != 1 {
		t.Error("a band holds at least one row")
	}

	if _, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th, Margin: 400}, pdf.A4, 300, 300); err == nil {
		t.Error("margins wider than the page accepted")
	}
	if _, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th}, pdf.A4, 0, 300); err == nil {
		t.Error("zero resolution accepted")
	}
}

func TestWinPrintParentOfNil(t *testing.T) {
	if got := ParentOf(nil); got != "" {
		t.Errorf("ParentOf(nil) = %q", got)
	}
}

// TestWinPrintDlgExLayout checks PRINTDLGEXW's field offsets against
// commdlg.h's layout, not only its size.
func TestWinPrintDlgExLayout(t *testing.T) {
	var pd printDlgEx
	type off struct {
		name     string
		got      uintptr
		w64, w32 uintptr
	}
	for _, c := range []off{
		{"Owner", unsafe.Offsetof(pd.Owner), 8, 4},
		{"DC", unsafe.Offsetof(pd.DC), 32, 16},
		{"Flags", unsafe.Offsetof(pd.Flags), 40, 20},
		{"NPageRanges", unsafe.Offsetof(pd.NPageRanges), 52, 32},
		{"PageRanges", unsafe.Offsetof(pd.PageRanges), 64, 40},
		{"Copies", unsafe.Offsetof(pd.Copies), 80, 52},
		{"PropertyPages", unsafe.Offsetof(pd.PropertyPages), 120, 72},
		{"StartPage", unsafe.Offsetof(pd.StartPage), 128, 76},
		{"ResultAction", unsafe.Offsetof(pd.ResultAction), 132, 80},
		{"sizeof", unsafe.Sizeof(pd), 136, 84},
	} {
		want := c.w64
		if unsafe.Sizeof(uintptr(0)) == 4 {
			want = c.w32
		}
		if c.got != want {
			t.Errorf("%s at %d, want %d", c.name, c.got, want)
		}
	}
}

// TestWinPrintDevmodeGolden checks DEVMODEW bytes at wingdi.h's
// offsets, both ways, with the offsets and flags written out here.
func TestWinPrintDevmodeGolden(t *testing.T) {
	le := binary.LittleEndian
	b := make([]byte, 220)
	le.PutUint16(b[64:], 0x0401) // dmSpecVersion
	le.PutUint16(b[68:], 220)    // dmSize
	// DM_ORIENTATION|DM_PAPERSIZE|DM_PAPERLENGTH|DM_PAPERWIDTH|DM_COPIES|DM_DUPLEX|DM_COLLATE
	le.PutUint32(b[72:], 0x1|0x2|0x4|0x8|0x100|0x1000|0x8000)
	le.PutUint16(b[76:], 2)    // DMORIENT_LANDSCAPE
	le.PutUint16(b[78:], 9)    // DMPAPER_A4
	le.PutUint16(b[80:], 2970) // length, 0.1 mm
	le.PutUint16(b[82:], 2100) // width
	le.PutUint16(b[86:], 3)    // copies
	le.PutUint16(b[94:], 3)    // DMDUP_HORIZONTAL
	le.PutUint16(b[100:], 1)   // DMCOLLATE_TRUE
	want := devPrefs{copies: 3, collate: 1, landscape: 1, duplex: dmDupHorizontal, paper: 9, paperW: 2100, paperL: 2970}
	if got := parseDevmode(b); got != want {
		t.Errorf("parsed %+v, want %+v", got, want)
	}
	if got := want.devmode(); !bytes.Equal(got, b) {
		for i := range b {
			if got[i] != b[i] {
				t.Errorf("byte %d: %#x, want %#x", i, got[i], b[i])
			}
		}
	}
	// A field whose flag is not set is not read.
	le.PutUint32(b[72:], 0x100)
	if got := parseDevmode(b); got != (devPrefs{copies: 3}) {
		t.Errorf("only DM_COPIES: %+v", got)
	}
}

// TestWinPrintWidePaper: a custom paper wider than a DEVMODE short can
// hold in tenths of a millimetre is left out, as a long one is.
func TestWinPrintWidePaper(t *testing.T) {
	for _, wh := range [][2]float64{{4000, 200}, {200, 4000}} {
		p := prefsFromSetup(&Setup{Paper: Paper{Width: wh[0], Height: wh[1]}})
		if p.paperW != 0 || p.paperL != 0 {
			t.Errorf("%v mm: paper %d x %d", wh, p.paperW, p.paperL)
		}
	}
}

// TestWinPrintFitByHeight: a tall page is shrunk to the paper's
// height, and painted at the size it prints, so the printer scales the
// image up (or not at all), never down.
func TestWinPrintFitByHeight(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	ps := winPrintA4At600.size()
	page := pdf.Size{Width: ps.Width * 0.75, Height: ps.Height * 2} // f = 0.5, by height
	kx, ky, _, _ := winPrintA4At600.placement(page)
	if math.Abs(kx-600.0/72*0.5) > 1e-9 || kx != ky {
		t.Errorf("tall page scale %v %v, want %v", kx, ky, 600.0/72*0.5)
	}
	for _, dpi := range []float64{600, 1200} {
		p := winPrintA4At600
		p.dpiX, p.dpiY = dpi, dpi
		p.w, p.h = p.w*dpi/600, p.h*dpi/600
		kx, ky, _, _ := p.placement(page)
		d, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th, Size: page}, p.size(), dpi, dpi)
		if err != nil {
			t.Fatal(err)
		}
		sx, sy := kx/d.rx, ky/d.ry
		if want := dpi / 600; math.Abs(sx-want) > 1e-9 || math.Abs(sy-want) > 1e-9 {
			t.Errorf("%v dpi: device pixels per image pixel %v %v, want %v", dpi, sx, sy, want)
		}
	}
}

// TestWinPrintUnequalDPI: a printer with different x and y
// resolutions gets an image of each, placed by each.
func TestWinPrintUnequalDPI(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	p := paper{dpiX: 600, dpiY: 300, w: 4960, h: 3508}
	kx, ky, _, _ := p.placement(p.size())
	if kx != 600.0/72 || ky != 300.0/72 {
		t.Errorf("placement %v %v", kx, ky)
	}
	d, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th}, p.size(), p.dpiX, p.dpiY)
	if err != nil {
		t.Fatal(err)
	}
	if d.rx != 600.0/72 || d.ry != 300.0/72 {
		t.Errorf("image resolution %v %v", d.rx*72, d.ry*72)
	}
	v := d.pages.View(0)
	w, h := d.pixels(0)
	if want := int(math.Ceil(v.W * d.scale * 600 / 72)); w != want {
		t.Errorf("width %d, want %d", w, want)
	}
	if want := max(1, int(math.Ceil(v.H*d.scale*300/72))); h != want {
		t.Errorf("height %d, want %d", h, want)
	}
	if kx/d.rx != 1 || ky/d.ry != 1 {
		t.Errorf("image scaled %v %v", kx/d.rx, ky/d.ry)
	}
}

// TestWinPrintHugePage: a page side over maxPageSide points is refused
// before any image is made.
func TestWinPrintHugePage(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	for _, s := range []pdf.Size{{Width: 14401, Height: 800}, {Width: 600, Height: 1e9}, {Width: math.NaN(), Height: 800}, {Width: math.Inf(1), Height: 800}} {
		if _, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th, Size: s}, pdf.A4, 600, 600); err == nil {
			t.Errorf("page %v accepted", s)
		}
	}
	if _, err := newRasterDoc(widget.NewMarkdownView("x"), pdfexport.Options{Theme: th, Size: pdf.Size{Width: 14400, Height: 14400}}, pdf.A4, 600, 600); err != nil {
		t.Errorf("largest page refused: %v", err)
	}
}

func TestWinPrintPageRanges(t *testing.T) {
	in := []PageRange{{1, 3}, {5, 5}}
	got := dialogRanges(&Setup{Pages: in})
	if want := []pageRange{{1, 3}, {5, 5}}; !reflect.DeepEqual(got, want) {
		t.Errorf("dialog ranges %v, want %v", got, want)
	}
	if back := setupRanges(got); !reflect.DeepEqual(back, in) {
		t.Errorf("round trip %v, want %v", back, in)
	}
	for _, s := range []*Setup{
		nil, {},
		{Pages: []PageRange{{3, 1}}},
		{Pages: []PageRange{{1, maxDialogPage + 1}}},
		{Pages: make([]PageRange, maxPageRanges+1)},
	} {
		if got := dialogRanges(s); got != nil {
			t.Errorf("%+v: %v, want none", s, got)
		}
	}
}
