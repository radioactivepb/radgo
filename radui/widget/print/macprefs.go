package print

// The platform-neutral half of the macOS path: the mapping between Setup
// and what an NSPrintInfo holds. It builds everywhere so it can be
// tested on Linux.

import (
	"math"
	"strings"
)

// macPrefs is what a Setup and an NSPrintInfo can both hold.
type macPrefs struct {
	printer        string
	copies         int     // 0 unknown
	collate        int     // 0 unknown, 1 yes, 2 no
	orient         int     // 0 unknown, 1 portrait, 2 landscape
	duplex         int     // PMDuplexMode: 0 unknown, 1 none, 2 no tumble (long edge), 3 tumble (short edge)
	first, last    int     // page range, 1-based and inclusive; 0, 0 is all pages
	paperW, paperH float64 // points, portrait; 0 unknown
	paper          string  // AppKit's paper name, such as "iso-a4"; setPrefs goes by the size
}

// paperPrefixes are the PWG classes of paper names. Only names in them
// are known to differ from AppKit's by no more than one separator.
var paperPrefixes = []string{"iso", "na", "jis", "om", "roc", "prc"}

// macPrefsFromSetup reads the choices in s that an NSPrintInfo can
// carry. s may come from a JSON file, so values out of range are left
// unknown.
func macPrefsFromSetup(s *Setup) macPrefs {
	var p macPrefs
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
	case Portrait, ReversePortrait:
		p.orient = 1
	case Landscape, ReverseLandscape:
		p.orient = 2
	}
	// PMDuplexMode numbers the bindings as DMDUP_* does, so the
	// Windows table serves.
	p.duplex = duplexCode(s.Duplex)
	p.first, p.last = pageSpan(s.pages())
	if s.Paper.sized() {
		w, h := s.Paper.Width, s.Paper.Height
		p.paperW, p.paperH = min(w, h)*72/25.4, max(w, h)*72/25.4
	}
	p.paper = swapPaperSep(s.Paper.Name, "_", "-")
	return p
}

// setup is the Setup p makes; what is unknown is left out.
func (p macPrefs) setup() *Setup {
	s := &Setup{Printer: p.printer, Duplex: codeDuplex(p.duplex)}
	if p.copies >= 1 {
		s.Copies = min(p.copies, maxCopies)
	}
	switch p.collate {
	case 1:
		s.Collate = Collated
	case 2:
		s.Collate = Uncollated
	}
	switch p.orient {
	case 1:
		s.Orientation = Portrait
	case 2:
		s.Orientation = Landscape
	}
	if p.first >= 1 && p.last >= p.first && p.last < math.MaxInt32 {
		s.Pages = []PageRange{{From: p.first, To: p.last}}
	}
	w, h := p.paperW*25.4/72, p.paperH*25.4/72
	if paperMM(w) && paperMM(h) {
		s.Paper.Width, s.Paper.Height = min(w, h), max(w, h)
	}
	s.Paper.Name = swapPaperSep(p.paper, "-", "_")
	return s
}

// pageSpan is the pages the ranges lie within: NSPrintInfo holds only
// one range. It is 0, 0 (all pages) for none.
func pageSpan(ranges []PageRange) (first, last int) {
	for _, r := range ranges {
		if first == 0 || r.From < first {
			first = r.From
		}
		last = max(last, r.To)
	}
	return first, last
}

// swapPaperSep turns a paper name from AppKit's form to PWG's or back:
// they differ in the separator after the class. It is "" for a name
// outside paperPrefixes.
func swapPaperSep(name, from, to string) string {
	for _, class := range paperPrefixes {
		if rest, ok := strings.CutPrefix(name, class+from); ok && rest != "" {
			return class + to + rest
		}
	}
	return ""
}
