package print

// The platform-neutral half of the portal path: the mapping between
// Setup and the portal's two dictionaries, under GTK's print settings
// and page setup keys. It builds everywhere so it can be tested on any
// system.

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The portal's two common backends don't agree on the strings. GTK's
// (also GNOME's) writes "true" and "false", and its duplex "horizontal"
// is CUPS DuplexNoTumble, turned over the long edge. KDE's writes "yes"
// and "no" and means the short edge by "horizontal". Their orientations
// differ too: GTK's page setup has "reverse-landscape" where its print
// settings, and KDE in both, have "reverse_landscape".
var (
	gtkOrient = map[string]Orientation{
		"portrait": Portrait, "landscape": Landscape,
		"reverse_portrait": ReversePortrait, "reverse_landscape": ReverseLandscape,
	}
	gtkSides   = map[string]Duplex{"simplex": OneSided, "horizontal": LongEdge, "vertical": ShortEdge}
	kdeSides   = map[string]Duplex{"simplex": OneSided, "horizontal": ShortEdge, "vertical": LongEdge}
	gtkCollate = map[string]Collation{"true": Collated, "false": Uncollated}
	kdeCollate = map[string]Collation{"yes": Collated, "no": Uncollated}
)

// dialect is the strings one backend takes.
func dialect(kde bool) (map[string]Duplex, map[string]Collation) {
	if kde {
		return kdeSides, kdeCollate
	}
	return gtkSides, gtkCollate
}

// kdeAnswered reports whether settings came from KDE's backend, going by
// how they write yes; hint says it when they don't tell.
func kdeAnswered(settings map[string]any, hint bool) bool {
	for _, k := range []string{"use-color", "collate", "reverse"} {
		switch settings[k] {
		case "yes", "no":
			return true
		case "true", "false":
			return false
		}
	}
	return hint
}

// kdeAsked reports whether KDE's backend will get s: the desktop says,
// in the form of XDG_CURRENT_DESKTOP, and without one the keys kept from
// the last dialog do.
func kdeAsked(desktop string, s *Setup) bool {
	if desktop != "" {
		return slices.Contains(strings.Split(desktop, ":"), "KDE")
	}
	return s != nil && s.Portal != nil && kdeAnswered(s.Portal.Settings, false)
}

// gtkName is the portal's string for v in m, or "".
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
// others, and values of an unexpected type, stay in Portal. kde is what
// to take the strings for when they don't tell (kdeAnswered).
func setupFromPortal(settings, pageSetup map[string]any, kde bool) *Setup {
	st, ps := maps.Clone(settings), maps.Clone(pageSetup)
	// JSON has no infinity or NaN, so a Setup must not hold one.
	maps.DeleteFunc(ps, func(_ string, v any) bool {
		f, ok := v.(float64)
		return ok && (math.IsNaN(f) || math.IsInf(f, 0))
	})
	sides, collations := dialect(kdeAnswered(settings, kde))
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
	if c, ok := collations[str(st, "collate")]; ok {
		s.Collate = c
		delete(st, "collate")
	}
	if d, ok := sides[str(st, "duplex")]; ok {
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
	if m := (Margins{Top: top, Bottom: bottom, Left: left, Right: right}); tok && bok && lok && rok && marginsOK(m) {
		s.Margins = &m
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

// portal is s as the dialog's two dictionaries, in the strings of KDE's
// backend or of GTK's: new maps, nil when empty. s is not changed.
func (s *Setup) portal(kde bool) (settings, pageSetup map[string]any) {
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
	sides, collations := dialect(kde)
	put(st, "collate", gtkName(collations, s.Collate))
	put(st, "duplex", gtkName(sides, s.Duplex))
	if o := gtkName(gtkOrient, s.Orientation); o != "" {
		st["orientation"] = o
		if !kde {
			o = strings.ReplaceAll(o, "_", "-")
		}
		ps["Orientation"] = o
	}
	w, h, sized := s.Paper.size()
	if s.Paper.Name != "" || sized {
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
	if sized {
		ps["Width"], ps["Height"] = w, h
		// Both backends pass over a size that has no name.
		if s.Paper.Name == "" && s.Paper.PPDName == "" {
			ps["Name"] = fmt.Sprintf("custom_%gx%gmm", w, h)
		}
	}
	if m := s.Margins; m != nil && marginsOK(*m) {
		ps["MarginTop"], ps["MarginBottom"] = m.Top, m.Bottom
		ps["MarginLeft"], ps["MarginRight"] = m.Left, m.Right
	}
	if r := s.pages(); len(r) > 0 {
		first := 0
		if kde {
			first = 1
		}
		st["print-pages"], st["page-ranges"] = "ranges", formatRanges(r, first)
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

// parseRanges reads the dialog's page-ranges, such as "0-2,4" (from 0).
// It is nil if any range is bad.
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

// formatRanges writes page-ranges for the dialog, counting the first
// page as first: 0 for GTK's backend, and 1 for KDE's, which writes
// them from 0 but reads them from 1 (5.27 to 6.7). Its dialog holds one
// range, so it shows several as one from the first page to the last.
func formatRanges(ranges []PageRange, first int) string {
	var b strings.Builder
	for i, r := range ranges {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(r.From - 1 + first))
		if r.To > r.From {
			b.WriteByte('-')
			b.WriteString(strconv.Itoa(r.To - 1 + first))
		}
	}
	return b.String()
}
