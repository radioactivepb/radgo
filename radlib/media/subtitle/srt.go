package subtitle

import "strings"

// srt reads a SubRip file. Files made by hand and by many programs leave out
// numbers or the empty line between cues, or have one inside a text, so cues
// are told apart by their timing lines.
func (p *parser) srt(text string) {
	var (
		cue   Cue
		lines []string
		open  bool
		gap   bool // an empty line followed the last of lines
	)
	// flush ends the cue; numbered says that the line before the next
	// timing line is read.
	flush := func(numbered bool) bool {
		if !open {
			return true
		}
		if numbered && len(lines) > 0 && isNumber(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		srtText(&cue, strings.Join(lines, "\n"), Style{}, &p.runsLeft)
		return p.add(cue)
	}
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		start, end, _, ok := timing(line)
		if !ok {
			if open {
				if gap = strings.TrimSpace(line) == ""; !gap {
					lines = append(lines, line)
				}
			}
			continue
		}
		if !flush(!gap) {
			return
		}
		cue = Cue{Start: start, End: end, Align: Bottom}
		lines, open, gap = lines[:0], true, false
	}
	flush(false)
}

func isNumber(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// maxTag is the longest "<...>" or "{...}" taken as markup in SRT.
const maxTag = 256

// srtText reads the text of an SRT cue: the tags b, i, u, s and font, and
// the override blocks of ASS that many files carry, of which the alignment
// and italics and the like are followed. What is not known as a tag is text.
func srtText(c *Cue, s string, base Style, budget *int) {
	var b builder
	style := base
	var bold, italic, underline, strike int
	var fonts []Style
	for s != "" {
		i := strings.IndexAny(s, "<{")
		if i < 0 {
			b.add(s, style)
			break
		}
		b.add(s[:i], style)
		s = s[i:]
		closer := byte('>')
		if s[0] == '{' {
			closer = '}'
		}
		window := s[:min(len(s), maxTag)]
		j := strings.IndexByte(window, closer)
		if j < 0 {
			b.add(s[:1], style)
			s = s[1:]
			continue
		}
		tag := s[1:j]
		if closer == '}' {
			if !strings.HasPrefix(tag, `\`) {
				b.add(s[:1], style)
				s = s[1:]
				continue
			}
			s = s[j+1:]
			for _, t := range strings.Split(tag, `\`) {
				switch {
				case len(t) == 3 && strings.HasPrefix(t, "an") && t[2] >= '1' && t[2] <= '9':
					c.Align = Align(t[2] - '0')
				case t == "i1":
					style.Italic = true
				case t == "i0":
					style.Italic = base.Italic
				case t == "b1":
					style.Bold = true
				case t == "b0":
					style.Bold = base.Bold
				case t == "u1":
					style.Underline = true
				case t == "u0":
					style.Underline = base.Underline
				}
			}
			continue
		}
		name, closing := strings.CutPrefix(tag, "/")
		if k := strings.IndexAny(name, " \t"); k >= 0 {
			name = name[:k]
		}
		count := func(n *int, on *bool, was bool) {
			if closing {
				*n = max(*n-1, 0)
			} else {
				*n++
			}
			*on = was || *n > 0
		}
		switch strings.ToLower(name) {
		case "b":
			count(&bold, &style.Bold, base.Bold)
		case "i":
			count(&italic, &style.Italic, base.Italic)
		case "u":
			count(&underline, &style.Underline, base.Underline)
		case "s", "strike":
			count(&strike, &style.Strike, base.Strike)
		case "font":
			if closing {
				if n := len(fonts); n > 0 {
					style.Color, style.Font = fonts[n-1].Color, fonts[n-1].Font
					fonts = fonts[:n-1]
				}
				break
			}
			if len(fonts) < 64 {
				fonts = append(fonts, style)
			}
			if col, ok := htmlColor(attribute(tag, "color")); ok {
				style.Color = col
			}
			if face := attribute(tag, "face"); face != "" {
				style.Font = face
			}
		default:
			b.add(s[:1], style)
			s = s[1:]
			continue
		}
		s = s[j+1:]
	}
	b.finish(c, budget)
}
