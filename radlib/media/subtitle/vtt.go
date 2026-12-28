package subtitle

import (
	"html"
	"math"
	"strconv"
	"strings"
)

// vtt reads a WebVTT file: cues, between which there can be notes, style
// sheets and regions, which are left out.
func (p *parser) vtt(text string) {
	var block []string
	first := true
	flush := func() bool {
		lines := block
		block = block[:0]
		if first {
			// The header, which a file without an empty line after it
			// shares with its first cue.
			first = false
			if len(lines) > 0 {
				lines = lines[1:]
			}
			for len(lines) > 0 && !strings.Contains(lines[0], "-->") {
				lines = lines[1:]
			}
		}
		if len(lines) == 0 {
			return true
		}
		if w, _, _ := strings.Cut(lines[0], " "); w == "NOTE" || w == "STYLE" || w == "REGION" {
			return true
		}
		if !strings.Contains(lines[0], "-->") {
			lines = lines[1:] // the cue's name
		}
		if len(lines) == 0 {
			return true
		}
		start, end, settings, ok := timing(lines[0])
		if !ok {
			return true
		}
		c := Cue{Start: start, End: end, Align: Bottom}
		vttSettings(&c, settings)
		vttText(&c, strings.Join(lines[1:], "\n"), &p.runsLeft)
		return p.add(c)
	}
	for text != "" {
		var line string
		line, text, _ = strings.Cut(text, "\n")
		if line == "" {
			if !flush() {
				return
			}
			continue
		}
		// A timing line starts a cue even without the empty line.
		if strings.Contains(line, "-->") && !first {
			for i := 1; i < len(block); i++ {
				if strings.Contains(block[i-1], "-->") {
					if !flush() {
						return
					}
					break
				}
			}
		}
		block = append(block, line)
	}
	flush()
}

// percent parses "42%" or "42.5%" as a fraction.
func percent(s string) (float64, bool) {
	s, ok := strings.CutSuffix(s, "%")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || v < 0 || v > 100 {
		return 0, false
	}
	return v / 100, true
}

// vttSettings places a cue by the settings after its timing: line, position
// and align. A cue with only align stays at the bottom.
func vttSettings(c *Cue, settings string) {
	column, row := 1, 0 // 0 left, 1 middle, 2 right; 0 bottom, 1 middle, 2 top
	x, y := math.NaN(), math.NaN()
	for _, f := range strings.Fields(settings) {
		key, value, _ := strings.Cut(f, ":")
		value, anchor, _ := strings.Cut(value, ",")
		switch key {
		case "align":
			switch value {
			case "start", "left":
				column = 0
			case "end", "right":
				column = 2
			}
		case "line":
			if v, ok := percent(value); ok {
				y = v
				switch anchor {
				case "center":
					row = 1
				case "end":
					row = 0
				default:
					row = 2
				}
			} else if n, err := strconv.Atoi(value); err == nil {
				// A line number counts from the top, or with a minus
				// from the bottom. A line is 1/18 of the height or so.
				const line = 0.0533
				if n >= 0 {
					y, row = min(float64(n)*line, 1), 2
				} else {
					y, row = max(1+float64(n+1)*line, 0), 0
				}
			}
		case "position":
			if v, ok := percent(value); ok {
				x = v
			}
		}
	}
	c.Align = Align(row*3 + column + 1)
	if math.IsNaN(x) && math.IsNaN(y) {
		return
	}
	if math.IsNaN(x) {
		x = []float64{0, 0.5, 1}[column]
	}
	if math.IsNaN(y) {
		y = 0.95
	}
	c.Position = &Point{x, y}
}

// vttText reads the text of a WebVTT cue: the tags b, i, u and the colour
// classes; voice, language, ruby and time tags leave only their text.
func vttText(c *Cue, s string, budget *int) {
	var b builder
	var style Style
	var bold, italic, underline, rt int
	var colors []Style
	add := func(t string) {
		if t != "" && rt == 0 {
			b.add(html.UnescapeString(t), style)
		}
	}
	for s != "" {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			add(s)
			break
		}
		add(s[:i])
		s = s[i+1:]
		j := strings.IndexByte(s, '>')
		if j < 0 {
			break // a tag that is not ended takes the rest
		}
		tag := s[:j]
		s = s[j+1:]
		name, closing := strings.CutPrefix(tag, "/")
		if k := strings.IndexAny(name, " \t"); k >= 0 {
			name = name[:k]
		}
		name, classes, _ := strings.Cut(name, ".")
		step := 1
		if closing {
			step = -1
		}
		switch name {
		case "b":
			bold = max(bold+step, 0)
			style.Bold = bold > 0
		case "i":
			italic = max(italic+step, 0)
			style.Italic = italic > 0
		case "u":
			underline = max(underline+step, 0)
			style.Underline = underline > 0
		case "rt":
			rt = max(rt+step, 0)
		case "ruby":
			if closing {
				rt = 0
			}
		case "c":
			if closing {
				if n := len(colors); n > 0 {
					style.Color, style.Back = colors[n-1].Color, colors[n-1].Back
					colors = colors[:n-1]
				}
				break
			}
			if len(colors) < 64 {
				colors = append(colors, style)
			}
			for _, class := range strings.Split(classes, ".") {
				if col, ok := vttColors[class]; ok {
					style.Color = col
				} else if name, ok := strings.CutPrefix(class, "bg_"); ok {
					if col, ok := vttColors[name]; ok {
						style.Back = col
					}
				}
			}
		}
	}
	b.finish(c, budget)
}
