package print

// The platform-neutral half of the Windows path: the PRINTDLGEX
// structure, the DEVMODE and DEVNAMES blocks the dialog takes and
// returns, the mapping between them and Setup, and the page geometry.
// It builds everywhere so it can be tested on Linux; print_windows.go
// makes the calls.

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// windowsParent is Options.Parent for an HWND.
func windowsParent(hwnd uintptr) string { return "windows:" + strconv.FormatUint(uint64(hwnd), 16) }

// parseWindowsParent reads an HWND from Options.Parent; 0 when it names
// none (empty, another platform's handle, or malformed).
func parseWindowsParent(s string) uintptr {
	hex, ok := strings.CutPrefix(s, "windows:")
	if !ok {
		return 0
	}
	v, err := strconv.ParseUint(hex, 16, 64)
	if err != nil || uint64(uintptr(v)) != v {
		return 0
	}
	return uintptr(v)
}

// printDlgEx is PRINTDLGEXW (commdlg.h). It is naturally aligned on
// 64-bit Windows (136 bytes); commdlg.h packs it to 1 byte on 32-bit,
// where every field is 4 bytes anyway (84 bytes).
type printDlgEx struct {
	StructSize     uint32
	Owner          uintptr // HWND
	DevMode        uintptr // HGLOBAL
	DevNames       uintptr // HGLOBAL
	DC             uintptr // HDC
	Flags          uint32
	Flags2         uint32
	ExclusionFlags uint32
	NPageRanges    uint32
	NMaxPageRanges uint32
	PageRanges     uintptr // *pageRange
	MinPage        uint32
	MaxPage        uint32
	Copies         uint32
	Instance       uintptr
	PrintTemplate  uintptr
	Callback       uintptr
	NPropertyPages uint32
	PropertyPages  uintptr
	StartPage      uint32
	ResultAction   uint32
}

// pageRange is PRINTPAGERANGE.
type pageRange struct{ From, To uint32 }

// PRINTDLGEX flags and results.
const (
	pdPageNums                = 0x2
	pdNoSelection             = 0x4
	pdReturnDC                = 0x100
	pdUseDevModeCopiesAndColl = 0x40000
	pdNoCurrentPage           = 0x800000
	pdResultCancel            = 0
	pdResultPrint             = 1
	startPageGeneral          = 0xFFFFFFFF
	maxPageRanges             = 16
	maxDialogPage             = 9999 // the highest page the dialog accepts
	devmodeSize               = 220  // sizeof(DEVMODEW)
	dmSpecVersion             = 0x0401
	dmOrientationField        = 0x1
	dmPaperSizeField          = 0x2
	dmPaperLengthField        = 0x4
	dmPaperWidthField         = 0x8
	dmCopiesField             = 0x100
	dmDuplexField             = 0x1000
	dmCollateField            = 0x8000
	dmOrientPortrait          = 1
	dmOrientLandscape         = 2
	dmDupSimplex              = 1
	dmDupVertical             = 2 // long edge
	dmDupHorizontal           = 3 // short edge
	devmodeDeviceNameChars    = 32
	maxPrinterNameChars       = 1024 // bound on a DEVNAMES name we read
	offDevmodeSpecVersion     = 64
	offDevmodeSize            = 68
	offDevmodeFields          = 72
	offDevmodeOrientation     = 76
	offDevmodePaperSize       = 78
	offDevmodePaperLength     = 80
	offDevmodePaperWidth      = 82
	offDevmodeCopies          = 86
	offDevmodeDuplex          = 94
	offDevmodeCollate         = 100
	devmodeFieldsEnd          = offDevmodeCollate + 2
	maxCopies                 = 999
)

// devPrefs are the printer settings Setup and DEVMODE share. Zero
// fields are unset.
type devPrefs struct {
	printer   string
	copies    int
	collate   int // 1 on, 2 off
	landscape int // 1 landscape, 2 portrait
	duplex    int // dmDup*
	paper     int // DMPAPER_*
	paperW    int // tenths of a millimetre, portrait
	paperL    int
}

// papers are the DMPAPER codes of common papers, by their PWG names
// (GTK's paper names, which the portal's PageSetup "Name" holds).
var papers = []struct {
	name string
	code int
}{
	{"na_letter", 1}, {"na_legal", 5}, {"iso_a3", 8}, {"iso_a4", 9},
	{"iso_a5", 11}, {"jis_b5", 13}, {"na_executive", 7},
}

// duplexModes pairs Setup's duplex modes with DMDUP_*: DMDUP_VERTICAL
// is bound on the long edge.
var duplexModes = []struct {
	mode Duplex
	code int
}{{OneSided, dmDupSimplex}, {LongEdge, dmDupVertical}, {ShortEdge, dmDupHorizontal}}

// duplexCode is the DMDUP_* value of d, or 0.
func duplexCode(d Duplex) int {
	for _, m := range duplexModes {
		if m.mode == d {
			return m.code
		}
	}
	return 0
}

// codeDuplex is the Duplex of a DMDUP_* value, or "".
func codeDuplex(code int) Duplex {
	for _, m := range duplexModes {
		if m.code == code {
			return m.mode
		}
	}
	return ""
}

// prefsFromSetup reads the choices in s that a DEVMODE can carry. The
// page ranges are not among them: dialogRanges has those.
func prefsFromSetup(s *Setup) devPrefs {
	var p devPrefs
	if s == nil {
		return p
	}
	p.printer = s.Printer
	p.copies = s.copies()
	switch s.Collate {
	case Collated:
		p.collate = 1
	case Uncollated:
		p.collate = 2
	}
	switch s.Orientation {
	case Landscape, ReverseLandscape:
		p.landscape = 1
	case Portrait, ReversePortrait:
		p.landscape = 2
	}
	p.duplex = duplexCode(s.Duplex)
	for _, pp := range papers {
		if pp.name == s.Paper.Name {
			p.paper = pp.code
		}
	}
	if w, h, ok := s.Paper.size(); ok && p.paper == 0 && w*10 <= math.MaxInt16 && h*10 <= math.MaxInt16 {
		p.paperW, p.paperL = int(math.Round(w*10)), int(math.Round(h*10))
	}
	return p
}

// dialogRanges are s's page ranges as PrintDlgEx takes them: none when
// there are more than it has room for or one ends past its last page,
// so that the dialog starts with all pages.
func dialogRanges(s *Setup) []pageRange {
	if s == nil {
		return nil
	}
	ranges := s.pages()
	if len(ranges) > maxPageRanges {
		return nil
	}
	var out []pageRange
	for _, r := range ranges {
		if r.To > maxDialogPage {
			return nil
		}
		out = append(out, pageRange{From: uint32(r.From), To: uint32(r.To)})
	}
	return out
}

// setupRanges are the dialog's page ranges as Setup keeps them.
func setupRanges(rs []pageRange) []PageRange {
	var out []PageRange
	for _, r := range rs {
		out = append(out, PageRange{From: int(r.From), To: int(r.To)})
	}
	return out
}

// devmode is a DEVMODEW holding p, with no driver data.
func (p devPrefs) devmode() []byte {
	b := make([]byte, devmodeSize)
	le := binary.LittleEndian
	// dmDeviceName holds 31 characters and a NUL. A longer name is cut
	// there, as printer drivers cut it; DEVNAMES carries the whole name.
	for i, c := range cutUTF16(p.printer, devmodeDeviceNameChars-1) {
		le.PutUint16(b[2*i:], c)
	}
	le.PutUint16(b[offDevmodeSpecVersion:], dmSpecVersion)
	le.PutUint16(b[offDevmodeSize:], devmodeSize)
	var fields uint32
	put := func(off int, v int, field uint32) {
		if v != 0 {
			le.PutUint16(b[off:], uint16(int16(v)))
			fields |= field
		}
	}
	put(offDevmodeCopies, p.copies, dmCopiesField)
	if p.collate != 0 {
		// DMCOLLATE_TRUE is 1, DMCOLLATE_FALSE 0.
		le.PutUint16(b[offDevmodeCollate:], uint16(2-p.collate))
		fields |= dmCollateField
	}
	switch p.landscape {
	case 1:
		put(offDevmodeOrientation, dmOrientLandscape, dmOrientationField)
	case 2:
		put(offDevmodeOrientation, dmOrientPortrait, dmOrientationField)
	}
	put(offDevmodeDuplex, p.duplex, dmDuplexField)
	put(offDevmodePaperSize, p.paper, dmPaperSizeField)
	put(offDevmodePaperWidth, p.paperW, dmPaperWidthField)
	put(offDevmodePaperLength, p.paperL, dmPaperLengthField)
	le.PutUint32(b[offDevmodeFields:], fields)
	return b
}

// cutUTF16 is s in UTF-16, cut to at most n units and never through a
// surrogate pair.
func cutUTF16(s string, n int) []uint16 {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return u
	}
	if n > 0 && u[n-1] >= 0xD800 && u[n-1] < 0xDC00 {
		n--
	}
	return u[:n]
}

// parseDevmode reads the fields devmode writes from a DEVMODEW the
// dialog returned. b may be cut short; missing fields stay unset.
func parseDevmode(b []byte) devPrefs {
	var p devPrefs
	if len(b) < devmodeFieldsEnd {
		return p
	}
	le := binary.LittleEndian
	p.printer = utf16z(b[:2*devmodeDeviceNameChars])
	fields := le.Uint32(b[offDevmodeFields:])
	get := func(off int, field uint32) int {
		if fields&field == 0 {
			return 0
		}
		return int(int16(le.Uint16(b[off:])))
	}
	if c := get(offDevmodeCopies, dmCopiesField); c >= 1 {
		p.copies = min(c, maxCopies)
	}
	if fields&dmCollateField != 0 {
		p.collate = 2 - min(1, max(0, get(offDevmodeCollate, dmCollateField)))
	}
	switch get(offDevmodeOrientation, dmOrientationField) {
	case dmOrientLandscape:
		p.landscape = 1
	case dmOrientPortrait:
		p.landscape = 2
	}
	if d := get(offDevmodeDuplex, dmDuplexField); d >= dmDupSimplex && d <= dmDupHorizontal {
		p.duplex = d
	}
	p.paper = max(0, get(offDevmodePaperSize, dmPaperSizeField))
	p.paperW = max(0, get(offDevmodePaperWidth, dmPaperWidthField))
	p.paperL = max(0, get(offDevmodePaperLength, dmPaperLengthField))
	return p
}

// devnames is a DEVNAMES naming printer, with empty driver and port
// (the dialog looks them up).
func devnames(printer string) []byte {
	name := utf16.Encode([]rune(printer))
	// Header of 4 WORDs, then driver "" at 4, device at 5, port "" after.
	b := make([]byte, 8+2*(1+len(name)+1+1))
	le := binary.LittleEndian
	le.PutUint16(b[0:], 4)
	le.PutUint16(b[2:], 5)
	le.PutUint16(b[4:], uint16(5+len(name)+1))
	for i, c := range name {
		le.PutUint16(b[2*(5+i):], c)
	}
	return b
}

// parseDevnames reads the printer's name from a DEVNAMES.
func parseDevnames(b []byte) string {
	if len(b) < 8 {
		return ""
	}
	off := 2 * int(binary.LittleEndian.Uint16(b[2:]))
	if off < 8 || off >= len(b) {
		return ""
	}
	return utf16z(b[off:min(len(b), off+2*maxPrinterNameChars)])
}

// utf16z decodes little-endian UTF-16 up to the first NUL.
func utf16z(b []byte) string {
	var u []uint16
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// paper is the printer's page in device units, from GetDeviceCaps.
type paper struct {
	dpiX, dpiY float64 // LOGPIXELSX, LOGPIXELSY
	w, h       float64 // PHYSICALWIDTH, PHYSICALHEIGHT
	offX, offY float64 // PHYSICALOFFSETX, PHYSICALOFFSETY: the unprintable edge
}

// ok reports a usable page: positive resolution and a paper size
// PageSize would accept.
func (p paper) ok() bool {
	if !(p.dpiX > 0 && p.dpiY > 0) {
		return false
	}
	w, h := p.w/p.dpiX*25.4, p.h/p.dpiY*25.4
	return paperMM(w) && paperMM(h)
}

// size is the paper's size in points, as it is printed (turned for
// landscape).
func (p paper) size() pdf.Size {
	return pdf.Size{Width: p.w / p.dpiX * 72, Height: p.h / p.dpiY * 72}
}

// setup is the Setup the dialog's choices make: d from its DEVMODE and
// DEVNAMES, the paper from the printer's DC.
func (p paper) setup(d devPrefs) *Setup {
	s := &Setup{Printer: d.printer, Copies: d.copies, Duplex: codeDuplex(d.duplex)}
	switch d.collate {
	case 1:
		s.Collate = Collated
	case 2:
		s.Collate = Uncollated
	}
	landscape := d.landscape == 1 || d.landscape == 0 && p.w > p.h
	s.Orientation = Portrait
	if landscape {
		s.Orientation = Landscape
	}
	for _, pp := range papers {
		if pp.code == d.paper {
			s.Paper.Name = pp.name
		}
	}
	if p.ok() {
		w, h := p.w/p.dpiX*25.4, p.h/p.dpiY*25.4
		if landscape {
			w, h = h, w // Paper's size is the upright sheet's
		}
		s.Paper.Width, s.Paper.Height = w, h
	}
	return s
}

// placement maps a content page onto the paper: device pixels per point
// across and down, and where the page's top-left corner falls in device
// coordinates (whose origin is the printable area's corner). A page
// larger than the paper is scaled down to fit; a smaller one is printed
// at its size from the paper's corner.
func (p paper) placement(page pdf.Size) (kx, ky, x0, y0 float64) {
	f := fitScale(p.size(), page)
	return p.dpiX / 72 * f, p.dpiY / 72 * f, -p.offX, -p.offY
}

// fitScale is how much a page is shrunk to fit the paper: 1 for a page
// no larger than it.
func fitScale(paper, page pdf.Size) float64 {
	if page.Width > 0 && page.Height > 0 && paper.Width > 0 && paper.Height > 0 {
		return min(1, paper.Width/page.Width, paper.Height/page.Height)
	}
	return 1
}

// rangesHave reports whether page n (from 1) is in the dialog's page
// ranges; no ranges mean every page.
func rangesHave(rs []pageRange, n int) bool {
	if len(rs) == 0 {
		return true
	}
	for _, r := range rs {
		if uint32(n) >= r.From && uint32(n) <= r.To {
			return true
		}
	}
	return false
}
