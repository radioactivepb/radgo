package print

// The platform-neutral half of the portal path: the mapping between
// Setup and the portal's two dictionaries, under GTK's print settings
// and page setup keys. It builds everywhere so it can be tested on any
// system.

import (
	"maps"
	"strconv"
	"strings"
)

// gtkOrient, gtkSides and gtkCollate pair GTK's strings with Setup's
// constants. GTK's duplex "horizontal" is CUPS DuplexNoTumble, binding
// on the long edge.
var (
	gtkOrient = map[string]Orientation{
		"portrait": Portrait, "landscape": Landscape,
		"reverse_portrait": ReversePortrait, "reverse_landscape": ReverseLandscape,
	}
	gtkSides   = map[string]Duplex{"simplex": OneSided, "horizontal": LongEdge, "vertical": ShortEdge}
	gtkCollate = map[string]Collation{"true": Collated, "false": Uncollated}
)

// gtkName is the GTK string for v in m, or "".
func gtkName[T comparable](m map[string]T, v T) string {
	for name, got := range m {
		if got == v {
			return name
		}
	}
	return ""
}

// setupFromPortal makes a Setup of the dialog's dictionaries. A key
// moves into a field only when the field can say what it said; all
// others, and values of an unexpected type, stay in Portal.
func setupFromPortal(settings, pageSetup map[string]any) *Setup {
	st, ps := maps.Clone(settings), maps.Clone(pageSetup)
	s := &Setup{}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	// take moves m[k] into *dst if it is a non-empty string.
	take := func(m map[string]any, k string, dst *string) {
		if v := str(m, k); v != "" {
			*dst = v
			delete(m, k)
		}
	}

	take(st, "printer", &s.Printer)
	if n, err := strconv.Atoi(str(st, "n-copies")); err == nil && n >= 1 && n <= maxCopies {
		s.Copies = n
		delete(st, "n-copies")
	}
	if c, ok := gtkCollate[str(st, "collate")]; ok {
		s.Collate = c
		delete(st, "collate")
	}
	if d, ok := gtkSides[str(st, "duplex")]; ok {
		s.Duplex = d
		delete(st, "duplex")
	}

	orient := func(m map[string]any, k string) (Orientation, bool) {
		o, ok := gtkOrient[strings.ReplaceAll(str(m, k), "-", "_")]
		return o, ok
	}
	if o, ok := orient(ps, "Orientation"); ok {
		s.Orientation = o
		delete(ps, "Orientation")
		delete(st, "orientation") // the page setup's wins
	} else if o, ok := orient(st, "orientation"); ok {
		s.Orientation = o
		delete(st, "orientation")
	}

	take(ps, "Name", &s.Paper.Name)
	take(ps, "DisplayName", &s.Paper.DisplayName)
	take(ps, "PPDName", &s.Paper.PPDName)
	w, wok := ps["Width"].(float64)
	h, hok := ps["Height"].(float64)
	if wok && hok && paperMM(w) && paperMM(h) {
		s.Paper.Width, s.Paper.Height = w, h
		delete(ps, "Width")
		delete(ps, "Height")
	}

	top, tok := ps["MarginTop"].(float64)
	bottom, bok := ps["MarginBottom"].(float64)
	left, lok := ps["MarginLeft"].(float64)
	right, rok := ps["MarginRight"].(float64)
	if tok && bok && lok && rok {
		s.Margins = &Margins{Top: top, Bottom: bottom, Left: left, Right: right}
		for _, k := range []string{"MarginTop", "MarginBottom", "MarginLeft", "MarginRight"} {
			delete(ps, k)
		}
	}

	switch str(st, "print-pages") {
	case "all":
		delete(st, "print-pages")
		delete(st, "page-ranges")
	case "ranges":
		if r := parseRanges(str(st, "page-ranges")); r != nil {
			s.Pages = r
			delete(st, "print-pages")
			delete(st, "page-ranges")
		}
	}

	if len(st) > 0 || len(ps) > 0 {
		s.Portal = &PortalSetup{}
		if len(st) > 0 {
			s.Portal.Settings = st
		}
		if len(ps) > 0 {
			s.Portal.PageSetup = ps
		}
	}
	return s
}

// portal is s as the dialog's two dictionaries: new maps, nil when
// empty. s is not changed.
func (s *Setup) portal() (settings, pageSetup map[string]any) {
	if s == nil {
		return nil, nil
	}
	st, ps := map[string]any{}, map[string]any{}
	if s.Portal != nil {
		maps.Copy(st, s.Portal.Settings)
		maps.Copy(ps, s.Portal.PageSetup)
	}
	put := func(m map[string]any, k, v string) {
		if v != "" {
			m[k] = v
		}
	}
	put(st, "printer", s.Printer)
	if n := s.copies(); n > 0 {
		st["n-copies"] = strconv.Itoa(n)
	}
	put(st, "collate", gtkName(gtkCollate, s.Collate))
	put(st, "duplex", gtkName(gtkSides, s.Duplex))
	if o := gtkName(gtkOrient, s.Orientation); o != "" {
		st["orientation"], ps["Orientation"] = o, o
	}
	if s.Paper.Name != "" || s.Paper.sized() {
		// Older paper keys would speak against the page setup, and a
		// left-over name of another paper against the one chosen.
		for _, k := range []string{"paper-format", "paper-width", "paper-height"} {
			delete(st, k)
		}
		for _, k := range []string{"Name", "DisplayName", "PPDName", "Width", "Height"} {
			delete(ps, k)
		}
	}
	put(ps, "Name", s.Paper.Name)
	put(ps, "DisplayName", s.Paper.DisplayName)
	put(ps, "PPDName", s.Paper.PPDName)
	if s.Paper.sized() {
		ps["Width"], ps["Height"] = s.Paper.Width, s.Paper.Height
	}
	if m := s.Margins; m != nil && marginsOK(*m) {
		ps["MarginTop"], ps["MarginBottom"] = m.Top, m.Bottom
		ps["MarginLeft"], ps["MarginRight"] = m.Left, m.Right
	}
	if r := s.pages(); len(r) > 0 {
		st["print-pages"], st["page-ranges"] = "ranges", formatRanges(r)
	}
	if len(st) == 0 {
		st = nil
	}
	if len(ps) == 0 {
		ps = nil
	}
	return st, ps
}

// marginsOK reports margins that could be a page's.
func marginsOK(m Margins) bool {
	for _, v := range []float64{m.Top, m.Bottom, m.Left, m.Right} {
		if !(v >= 0 && v <= maxPaperMM) {
			return false
		}
	}
	return true
}

// parseRanges reads GTK's page-ranges, such as "0-2,4" (from 0). It is
// nil if any range is bad.
func parseRanges(ranges string) []PageRange {
	// Below MaxInt32, so that counting from 1 cannot overflow.
	page := func(s string) (int, bool) {
		n, err := strconv.ParseUint(s, 10, 31)
		return int(n) + 1, err == nil && n < 1<<31-2
	}
	var out []PageRange
	for _, r := range strings.Split(ranges, ",") {
		from, to, dash := strings.Cut(r, "-")
		if !dash {
			to = from
		}
		a, aok := page(from)
		b, bok := page(to)
		if !aok || !bok || b < a {
			return nil
		}
		out = append(out, PageRange{From: a, To: b})
	}
	return out
}

// formatRanges writes GTK's page-ranges.
func formatRanges(ranges []PageRange) string {
	var b strings.Builder
	for i, r := range ranges {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(r.From - 1))
		if r.To > r.From {
			b.WriteByte('-')
			b.WriteString(strconv.Itoa(r.To - 1))
		}
	}
	return b.String()
}
