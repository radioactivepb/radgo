package text

import "git.radon.win/radon/radgo/radlib/unicode/linebreak"

// oldBreakLines is the measure-each-segment line breaker that the
// one-pass measurer replaced, kept as a reference for TestBreakLinesMatchesOld.
// It returns the byte ranges of the lines of s, wrapping at
// maxWidth when it is positive.
func oldBreakLines(f *Face, s string, maxWidth float64) [][2]int {
	var out [][2]int
	start, pos := 0, 0
	w := 0.0 // width of s[start:pos], including trailing spaces
	for seg := range linebreak.SegmentsOptions(s, &lbOptions) {
		end := pos + len(seg.Text)
		segStart := pos
		if maxWidth > 0 {
			inkEnd := trimSpace(s, pos, trimNewline(s, pos, end))
			ink := f.Advance(s[pos:inkEnd])
			// White space never starts a line: it hangs off the end of the
			// one before, however far past the edge that already is.
			if pos > start && pos < inkEnd && w+ink > maxWidth {
				out = append(out, [2]int{start, pos})
				start, w = pos, 0
			}
			// A single segment wider than the line is broken between
			// grapheme clusters. Each pass measures only about a line's
			// worth of it, so a megabyte with no break opportunity (a
			// data URL, say) still wraps in linear time.
			for pos == start && ink > maxWidth {
				cut := fitGraphemes(f, s[pos:inkEnd], maxWidth)
				if cut >= inkEnd-pos {
					break // what is left fits, or is one cluster
				}
				out = append(out, [2]int{start, pos + cut})
				pos += cut
				start = pos
			}
			w += f.Advance(s[pos:end])
		}
		pos = end
		if seg.Mandatory && (pos < len(s) || trimNewline(s, segStart, pos) != pos) {
			out = append(out, [2]int{start, pos})
			start, w = pos, 0
		}
	}
	out = append(out, [2]int{start, len(s)})
	// Text ending in a line separator gets an empty last line, where a
	// caret after it belongs.
	return out
}
