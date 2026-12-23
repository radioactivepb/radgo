package print

// The platform-neutral half of the macOS path: the mapping between Setup
// and what an NSPrintInfo holds. It builds everywhere so it can be
// tested on Linux.

import (
	"math"
	"strconv"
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
// carry. s may come from a JSON file, so values of the wrong type or out
// of range are left unknown.
func macPrefsFromSetup(s *Setup) macPrefs {
	var p macPrefs
	if s == nil {
		return p
	}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	p.printer = str(s.Settings, "printer")
	if n, err := strconv.Atoi(str(s.Settings, "n-copies")); err == nil && n >= 1 {
		p.copies = min(n, maxCopies)
	}
	switch str(s.Settings, "collate") {
	case "true":
		p.collate = 1
	case "false":
		p.collate = 2
	}
	p.orient = macOrient(str(s.PageSetup, "Orientation"))
	if p.orient == 0 {
		p.orient = macOrient(str(s.Settings, "orientation"))
	}
	// PMDuplexMode numbers the bindings as DMDUP_* does, so the
	// Windows table serves.
	d := str(s.Settings, "duplex")
	for _, g := range gtkDuplex {
		if g.gtk == d {
			p.duplex = g.code
		}
	}
	if str(s.Settings, "print-pages") == "ranges" {
		p.first, p.last = pageSpan(str(s.Settings, "page-ranges"))
	}
	w, wok := s.PageSetup["Width"].(float64)
	h, hok := s.PageSetup["Height"].(float64)
	if wok && hok && paperMM(w) && paperMM(h) {
		p.paperW, p.paperH = min(w, h)*72/25.4, max(w, h)*72/25.4
	}
	p.paper = swapPaperSep(str(s.PageSetup, "Name"), "_", "-")
	return p
}

// setup is the Setup p makes; what is unknown is left out.
func (p macPrefs) setup() *Setup {
	s := &Setup{Settings: map[string]any{}, PageSetup: map[string]any{}}
	if p.printer != "" {
		s.Settings["printer"] = p.printer
	}
	if p.copies >= 1 {
		s.Settings["n-copies"] = strconv.Itoa(min(p.copies, maxCopies))
	}
	if p.collate == 1 || p.collate == 2 {
		s.Settings["collate"] = strconv.FormatBool(p.collate == 1)
	}
	switch p.orient {
	case 1:
		s.Settings["orientation"], s.PageSetup["Orientation"] = "portrait", "portrait"
	case 2:
		s.Settings["orientation"], s.PageSetup["Orientation"] = "landscape", "landscape"
	}
	for _, g := range gtkDuplex {
		if g.code == p.duplex {
			s.Settings["duplex"] = g.gtk
		}
	}
	s.Settings["print-pages"] = "all"
	if p.first >= 1 && p.last >= p.first && p.last <= math.MaxInt32 {
		s.Settings["print-pages"] = "ranges"
		r := strconv.Itoa(p.first - 1)
		if p.last > p.first {
			r += "-" + strconv.Itoa(p.last-1)
		}
		s.Settings["page-ranges"] = r
	}
	w, h := p.paperW*25.4/72, p.paperH*25.4/72
	if paperMM(w) && paperMM(h) {
		s.PageSetup["Width"], s.PageSetup["Height"] = min(w, h), max(w, h)
	}
	if name := swapPaperSep(p.paper, "-", "_"); name != "" {
		s.PageSetup["Name"] = name
	}
	return s
}

// macOrient is macPrefs.orient for a GTK orientation. NSPrintInfo has no
// reversed ones, so they read as the plain ones.
func macOrient(o string) int {
	o = strings.TrimPrefix(strings.TrimPrefix(o, "reverse_"), "reverse-")
	switch o {
	case "portrait":
		return 1
	case "landscape":
		return 2
	}
	return 0
}

// pageSpan is the pages, from 1, that GTK's page-ranges (from 0) lie
// within: NSPrintInfo holds only one range. It is 0, 0 (all pages) if any
// range is bad, rather than printing part of what was asked for.
func pageSpan(ranges string) (first, last int) {
	// Below MaxInt32, so that counting from 1 cannot overflow.
	page := func(s string) (int, bool) {
		n, err := strconv.ParseUint(s, 10, 31)
		return int(n) + 1, err == nil && n < math.MaxInt32
	}
	for _, r := range strings.Split(ranges, ",") {
		from, to, dash := strings.Cut(r, "-")
		if !dash {
			to = from
		}
		a, aok := page(from)
		b, bok := page(to)
		if !aok || !bok || b < a {
			return 0, 0
		}
		if first == 0 || a < first {
			first = a
		}
		last = max(last, b)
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
