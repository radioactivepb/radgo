package print

import (
	"bytes"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/testfont/testtheme"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/pdfexport"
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

// TestWinPrintSetupMapping: a Setup from the portal (or an earlier
// Windows print) becomes the DEVMODE the dialog starts from, and the
// DEVMODE the dialog returns comes back as the same Setup keys.
func TestWinPrintSetupMapping(t *testing.T) {
	s := &Setup{
		Settings: map[string]any{
			"printer": "Büro Laser", "n-copies": "3", "collate": "false",
			"orientation": "reverse-landscape", "duplex": "horizontal",
		},
		PageSetup: map[string]any{"Name": "iso_a4", "Width": 210.0, "Height": 297.0},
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
	p = prefsFromSetup(&Setup{PageSetup: map[string]any{"Width": 100.0, "Height": 148.0, "Orientation": "portrait"}})
	if want := (devPrefs{landscape: 2, paperW: 1000, paperL: 1480}); p != want {
		t.Errorf("custom paper %+v, want %+v", p, want)
	}
	if back := parseDevmode(p.devmode()); back != p {
		t.Errorf("custom paper round trip %+v", back)
	}

	// Values that are not settings are left out.
	p = prefsFromSetup(&Setup{
		Settings:  map[string]any{"n-copies": "0", "collate": "maybe", "duplex": 2, "printer": 7},
		PageSetup: map[string]any{"Width": "210", "Height": 297.0},
	})
	if p != (devPrefs{}) {
		t.Errorf("junk setup %+v", p)
	}
	if prefsFromSetup(nil) != (devPrefs{}) {
		t.Error("nil setup")
	}
	if p := prefsFromSetup(&Setup{Settings: map[string]any{"n-copies": "100000"}}); p.copies != maxCopies {
		t.Errorf("copies %d, want the cap", p.copies)
	}

	// A printer name too long for dmDeviceName is left to DEVNAMES.
	long := strings.Repeat("x", devmodeDeviceNameChars)
	if got := parseDevmode(devPrefs{printer: long}.devmode()).printer; got != "" {
		t.Errorf("long name in DEVMODE: %q", got)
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
	wantSettings := map[string]any{"printer": "P", "n-copies": "2", "collate": "true", "duplex": "vertical", "orientation": "portrait"}
	if !reflect.DeepEqual(s.Settings, wantSettings) {
		t.Errorf("settings %v", s.Settings)
	}
	if s.PageSetup["Name"] != "iso_a4" || s.PageSetup["Orientation"] != "portrait" {
		t.Errorf("page setup %v", s.PageSetup)
	}
	size, ok := s.PageSize()
	if !ok || math.Abs(size.Width-595.2) > 0.1 || math.Abs(size.Height-841.92) > 0.1 {
		t.Errorf("page size %v %v", size, ok)
	}

	// Landscape: the DC's page is wide, PageSetup keeps the portrait
	// paper and says landscape, so PageSize turns it back.
	wide := paper{dpiX: 300, dpiY: 300, w: 3508, h: 2480}
	s = wide.setup(devPrefs{landscape: 1})
	if s.PageSetup["Width"].(float64) > s.PageSetup["Height"].(float64) || s.Settings["orientation"] != "landscape" {
		t.Errorf("landscape page setup %v %v", s.PageSetup, s.Settings)
	}
	if size, _ := s.PageSize(); math.Abs(size.Width-wide.size().Width) > 1e-6 || math.Abs(size.Height-wide.size().Height) > 1e-6 {
		t.Errorf("landscape PageSize %v, want %v", size, wide.size())
	}
	// No orientation in the DEVMODE: the page's shape says.
	if s := wide.setup(devPrefs{}); s.Settings["orientation"] != "landscape" {
		t.Errorf("unset orientation of a wide page: %v", s.Settings)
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
