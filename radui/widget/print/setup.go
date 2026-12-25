package print

import (
	"math"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// Setup is what the user chose in the print dialog: printer, copies,
// pages and paper. Pass it back in Options.Setup to start the next
// dialog with the same choices; it survives a round trip through JSON,
// so an app may keep it between runs. A zero field means that nothing
// is said, and the dialog keeps the system's default for it. Values the
// dialog can't use (a negative count, a constant this package doesn't
// define, a paper size outside 10 mm to 10 m) are ignored.
//
// Not every system takes or reports every field; each field says where
// it does not. More fields may be added to Setup and to the types in
// it, so build them with named fields.
type Setup struct {
	// Printer is the printer's name; "" is the default printer.
	Printer string `json:"printer,omitempty"`
	// Copies is the number of copies, at most 999; 0 is not said.
	Copies int `json:"copies,omitempty"`
	// Collate says whether copies come out as whole documents.
	Collate Collation `json:"collate,omitempty"`
	// Duplex says whether both sides of the paper are printed.
	Duplex Duplex `json:"duplex,omitempty"`
	// Orientation turns the pages on the paper. Windows and macOS have
	// no reversed ones: they read them as Portrait and Landscape, and
	// never report them.
	Orientation Orientation `json:"orientation,omitempty"`
	// Paper is the paper.
	Paper Paper `json:"paper,omitzero"`
	// Margins are the margins of the portal's page setup, or nil when
	// none were reported. Widget lays content out with
	// Options.PDF.Margin, not with these. Windows and macOS neither
	// report nor take them.
	Margins *Margins `json:"margins,omitempty"`
	// Pages are the pages to print; none means all, unless Portal says
	// "current" or "selection" under "print-pages". macOS takes and
	// reports only one range, so several become the one from the first
	// page to the last, and so does KDE's dialog when it starts from
	// them. The Windows dialog starts with all pages when given more
	// than 16 ranges or a page past 9999.
	Pages []PageRange `json:"pages,omitempty"`
	// Portal is what only the XDG portal has (Linux and other Unix
	// systems); nil elsewhere, and ignored there.
	Portal *PortalSetup `json:"portal,omitempty"`
}

// Collation is Setup's choice between whole documents and stacks of
// each page when there are several copies.
type Collation string

// The collations; the zero Collation is the printer's default.
const (
	Collated   Collation = "collated"
	Uncollated Collation = "uncollated"
)

// Duplex is which sides of the paper are printed.
type Duplex string

// The duplex modes; the zero Duplex is the printer's default.
const (
	OneSided Duplex = "one-sided"
	// LongEdge prints both sides, turned over the long edge like a
	// book page in portrait.
	LongEdge Duplex = "long-edge"
	// ShortEdge prints both sides, turned over the short edge.
	ShortEdge Duplex = "short-edge"
)

// Orientation is how pages lie on the paper.
type Orientation string

// The orientations; the zero Orientation is the default.
const (
	Portrait         Orientation = "portrait"
	Landscape        Orientation = "landscape"
	ReversePortrait  Orientation = "reverse-portrait"
	ReverseLandscape Orientation = "reverse-landscape"
)

// Paper is a paper size. Width and Height are those of the sheet held
// upright, in millimetres, whatever the Orientation. Both may be left 0
// when Name is one of iso_a3, iso_a4, iso_a5, iso_b5, jis_b5,
// na_letter, na_legal or na_executive. To choose another paper, replace
// the whole struct, so that no name of the old one stays.
type Paper struct {
	// Name is the paper's PWG name, such as "iso_a4" or "na_letter";
	// "" when the system gave none, which is common on Linux: go by
	// Width and Height there.
	Name   string  `json:"name,omitempty"`
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
	// DisplayName is the name to show the user, and PPDName the CUPS
	// driver's name for the paper. Only the portal reports them.
	DisplayName string `json:"display_name,omitempty"`
	PPDName     string `json:"ppd_name,omitempty"`
}

// Margins are page margins in millimetres.
type Margins struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

// PageRange is the pages From to To, both included, counted from 1.
type PageRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// PortalSetup holds the print settings and page setup of the XDG portal
// that Setup has no field for, under GTK's keys and as the portal sent
// them, such as "resolution", "use-color" or "output-bin". Its strings
// and float64s survive a round trip through JSON. A field of Setup that
// is set wins over a key here that says the same. A later version may
// move a key from here into a new field of Setup.
type PortalSetup struct {
	Settings  map[string]any `json:"settings,omitempty"`
	PageSetup map[string]any `json:"page_setup,omitempty"`
}

// Limits on the paper size PageSize accepts from the dialog, in
// millimetres: anything outside them is not a paper size.
const (
	minPaperMM = 10
	maxPaperMM = 10000
)

// PageSize is the size of s.Paper in points, turned for a landscape
// orientation. ok is false when the setup holds no usable paper size
// (missing, or outside 10 mm to 10 m).
func (s *Setup) PageSize() (size pdf.Size, ok bool) {
	if s == nil {
		return pdf.Size{}, false
	}
	w, h, ok := s.Paper.size()
	if !ok {
		return pdf.Size{}, false
	}
	size = pdf.Size{Width: w * 72 / 25.4, Height: h * 72 / 25.4}
	switch s.Orientation {
	case Landscape, ReverseLandscape:
		if size.Width < size.Height {
			size.Width, size.Height = size.Height, size.Width
		}
	}
	return size, true
}

// paperSizes are the millimetres of the papers a Name is enough for.
var paperSizes = map[string][2]float64{
	"iso_a3": {297, 420}, "iso_a4": {210, 297}, "iso_a5": {148, 210},
	"iso_b5": {176, 250}, "jis_b5": {182, 257},
	"na_letter": {215.9, 279.4}, "na_legal": {215.9, 355.6}, "na_executive": {184.15, 266.7},
}

// size is p's width and height in millimetres: Width and Height, or
// when both are 0 those of its Name.
func (p Paper) size() (w, h float64, ok bool) {
	w, h = p.Width, p.Height
	if w == 0 && h == 0 {
		known := paperSizes[p.Name]
		w, h = known[0], known[1]
	}
	if !paperMM(w) || !paperMM(h) {
		return 0, 0, false
	}
	return w, h, true
}

func paperMM(v float64) bool {
	return !math.IsNaN(v) && v >= minPaperMM && v <= maxPaperMM
}

// copies is s.Copies in range: 0 for not said.
func (s *Setup) copies() int { return max(0, min(s.Copies, maxCopies)) }

// pages is s.Pages, or nil if any range of it is bad: printing all
// pages is better than printing part of what was asked for.
func (s *Setup) pages() []PageRange {
	for _, r := range s.Pages {
		if r.From < 1 || r.To < r.From || r.To >= math.MaxInt32 {
			return nil
		}
	}
	return s.Pages
}
