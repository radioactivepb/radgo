package sfnt

import "math"

// What ReadInfo says about the kind of a font: Info.Color, Variable,
// MinWeight, MaxWeight and Monospaced. None of it can make ReadInfo
// fail: what is missing, cut off or malformed leaves a field false or 0.

// traits sets info's Color, Variable, MinWeight and MaxWeight from the
// tables readInfo read.
func (f *Font) traits(info *Info) {
	has := func(t string) bool { _, ok := f.tables[tag(t)]; return ok }
	info.Color = has("COLR") || has("sbix") || has("SVG ") || has("CBDT") && has("CBLC")
	axes := f.axes()
	info.Variable = len(axes) > 0
	if !has("gvar") && !has("CFF2") {
		return
	}
	for _, a := range axes {
		if a.Tag != "wght" {
			continue
		}
		lo, hi := math.Round(a.Min), math.Round(a.Max)
		if w := float64(info.Style.Weight); lo >= 1 && hi <= 1000 && lo <= w && w <= hi {
			info.MinWeight, info.MaxWeight = int(lo), int(hi)
		}
		return
	}
}

// Bounds on what monospaced reads, whatever the file claims.
const (
	monoCmapHead    = 1 << 10  // of cmap: its records and, in many fonts, the subtable
	monoCmapRecords = 64       // encoding records looked at; real fonts have under 10
	monoCmapSub     = 68 << 10 // of a larger subtable: past format 4's 64 KB
)

// monoSample is what Info.Monospaced compares the widths of.
const monoSample = "ilW0. "

// monospaced reports whether the characters of monoSample all have one
// advance, reading the parts of cmap and hmtx that say so. dir holds the
// table directory, numGlyphs and numHMetrics are maxp's and hhea's.
func monospaced(h *headReader, dir data, numGlyphs, numHMetrics int) bool {
	numHMetrics = min(numHMetrics, numGlyphs)
	cmapOff, cmapLen, ok1 := findTable(dir, tag("cmap"))
	hmtxOff, hmtxLen, ok2 := findTable(dir, tag("hmtx"))
	numHMetrics = int(min(int64(numHMetrics), hmtxLen/4))
	if !ok1 || !ok2 || numHMetrics <= 0 {
		return false
	}
	c := readASCIICmap(h, cmapOff, cmapLen)
	// A symbol font's glyphs stand in for letters; they are not letters.
	if c.sub == nil || c.symbol {
		return false
	}
	var ids [len(monoSample)]int
	lo, hi := numHMetrics-1, 0
	for k := range ids {
		g := int(c.lookup(rune(monoSample[k])))
		if g == 0 || g >= numGlyphs {
			return false
		}
		ids[k] = min(g, numHMetrics-1) // later glyphs share the last advance
		lo, hi = min(lo, ids[k]), max(hi, ids[k])
	}
	// A font that draws every character as one glyph, such as a last
	// resort font, has no letters.
	if c.lookup('i') == c.lookup('W') {
		return false
	}
	// The glyphs of a font's ASCII are usually close together, so one
	// read has them all. A CJK font can have them tens of thousands of
	// glyphs apart: then each advance is read by itself.
	var span data
	if n := 4*(hi-lo) + 2; n <= len(h.scratch) {
		span = h.view(hmtxOff+int64(4*lo), int64(n), h.scratch[:])
	}
	width := -1
	for _, id := range ids {
		adv := span.slice(4*(id-lo), 2)
		if adv == nil {
			adv = h.view(hmtxOff+int64(4*id), 2, nil) // span may be h.scratch
		}
		w := int(adv.u16(0))
		if w == 0 || width >= 0 && w != width {
			return false
		}
		width = w
	}
	return true
}

// findTable returns where the table of tag t is, from the records of a
// table directory.
func findTable(dir data, t uint32) (off, length int64, ok bool) {
	for rec := 0; rec+16 <= len(dir); rec += 16 {
		if dir.u32(rec) == t {
			return int64(dir.u32(rec + 8)), int64(dir.u32(rec + 12)), true
		}
	}
	return 0, 0, false
}

// readASCIICmap chooses the subtable parseCmap would choose from the cmap
// table at off, and reads as much of it as looking up ASCII characters
// needs. It returns the zero cmapTable where there is none to read.
func readASCIICmap(h *headReader, off, length int64) cmapTable {
	head := h.view(off, min(length, monoCmapHead), h.scratch[:])
	best, bestScore, bestOff := cmapTable{}, 0, int64(0)
	for i := 0; i < min(int(head.u16(2)), monoCmapRecords) && 4+8*i+8 <= len(head); i++ {
		pid, eid := head.u16(4+8*i), head.u16(6+8*i)
		at := int64(head.u32(8 + 8*i))
		if at > length-2 {
			continue
		}
		var format uint16
		if at <= int64(len(head))-2 {
			format = head.u16(int(at))
		} else {
			format = h.view(off+at, 2, nil).u16(0) // head is in use
		}
		if score := cmapScore(pid, eid, format); score > bestScore {
			best, bestScore, bestOff = cmapTable{format: format, symbol: pid == 3 && eid == 0}, score, at
		}
	}
	if bestScore == 0 {
		return cmapTable{}
	}
	if bestOff < int64(len(head)) {
		best.sub = head[bestOff:]
	}
	// Format 4 needs its four arrays, and then the glyph IDs some of
	// them point to, which for ASCII are the first ones. Formats 6 and
	// 0 are short, and the groups of 12 and 13 are sorted, ASCII first.
	need := int64(1024)
	if best.format == 4 {
		hdr := best.sub
		if len(hdr) < 8 {
			hdr = h.view(off+bestOff, 8, nil)
		}
		need += 4 * int64(hdr.u16(6))
	}
	if have := int64(len(best.sub)); have < need && bestOff+have < length {
		best.sub = h.view(off+bestOff, min(need, length-bestOff, monoCmapSub), h.scratch[:])
	}
	return best
}
