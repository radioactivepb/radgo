package svg

import (
	"math"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/property"
)

// uaSheet is the SVG 2 user agent style sheet (appendix D), plus the
// elements that never render directly.
const uaSheet = `
@namespace url(http://www.w3.org/2000/svg);
svg:not(:root), image, marker, pattern, symbol { overflow: hidden; }
defs, clipPath, mask, marker, desc, title, metadata, pattern,
linearGradient, radialGradient, script, style, symbol, filter { display: none !important; }
`

// presentation lists the presentation attributes: attributes that set
// the CSS property of the same name.
var presentation = map[string]bool{
	"alignment-baseline": true, "baseline-shift": true, "clip-path": true, "clip-rule": true,
	"color": true, "color-interpolation": true, "color-interpolation-filters": true,
	"color-rendering": true, "cursor": true, "direction": true, "display": true,
	"dominant-baseline": true, "fill": true, "fill-opacity": true, "fill-rule": true,
	"filter": true, "flood-color": true, "flood-opacity": true,
	"font-family": true, "font-size": true, "font-size-adjust": true, "font-stretch": true,
	"font-style": true, "font-variant": true, "font-weight": true,
	"glyph-orientation-vertical": true, "image-rendering": true,
	"letter-spacing": true, "lighting-color": true, "marker-end": true, "marker-mid": true,
	"marker-start": true, "mask": true, "mask-type": true,
	"opacity": true, "overflow": true, "paint-order": true, "pointer-events": true,
	"shape-rendering": true, "stop-color": true, "stop-opacity": true, "stroke": true,
	"stroke-dasharray": true, "stroke-dashoffset": true, "stroke-linecap": true,
	"stroke-linejoin": true, "stroke-miterlimit": true, "stroke-opacity": true,
	"stroke-width": true, "text-anchor": true, "text-decoration": true,
	"text-rendering": true, "transform-origin": true, "unicode-bidi": true,
	"vector-effect": true, "visibility": true, "white-space": true, "word-spacing": true,
	"writing-mode": true,
}

// styler computes element styles with the CSS cascade.
type styler struct {
	c    *cascade.Cascade
	memo map[styleKey]*cascade.Style
}

type styleKey struct {
	e      *Element
	parent *cascade.Style
}

// svgProperties are the standard properties, with the names that SVG 1.1
// gave the writing modes, and with bare numbers for the stroke's lengths:
// SVG allows them there in style sheets too, unlike anywhere else, and
// Illustrator, matplotlib and others write them.
var svgProperties = sync.OnceValue(func() *property.Registry {
	r := property.NewRegistry(property.Standard())
	also := func(name, syntax string) {
		p := property.Standard().Lookup(name)
		r.Add(property.NewProperty(p.Name, p.Syntax().String()+" | "+syntax, p.Initial, p.Inherited))
	}
	also("writing-mode", "lr | lr-tb | rl | rl-tb | tb | tb-rl")
	also("stroke-width", "<number>")
	also("stroke-dashoffset", "<number>")
	also("stroke-dasharray", "[ <length-percentage> | <number> ]+#")
	return r
})

// newStyler collects the document's style sheets.
func newStyler(root *Element, opts *Options) *styler {
	c := cascade.New(svgProperties())
	c.Add(cascade.NewSheet(uaSheet, cascade.UserAgent))
	if opts != nil {
		c.Add(opts.Sheets...)
		if opts.Env != nil {
			c.SetEnv(opts.Env)
		}
	}
	var walk func(*Element)
	walk = func(e *Element) {
		if e.is("style") {
			if t, ok := e.attr("type"); !ok || t == "" || strings.EqualFold(strings.TrimSpace(t), "text/css") {
				c.Add(cascade.NewSheet(e.TextContent(), cascade.Author))
			}
		}
		for _, ch := range e.Children {
			walk(ch)
		}
	}
	walk(root)
	c.Compute = computeSVG
	return &styler{c: c, memo: map[styleKey]*cascade.Style{}}
}

// style returns e's style, inheriting from parent.
func (st *styler) style(e *Element, parent *cascade.Style) *cascade.Style {
	k := styleKey{e, parent}
	if s, ok := st.memo[k]; ok {
		return s
	}
	o := cascade.Options{Parent: parent}
	for _, a := range e.Attr {
		if a.Name.Space != "" || !presentation[a.Name.Local] {
			continue
		}
		if d, ok := presentationDecl(st.c.Registry(), a.Name.Local, a.Value); ok {
			o.Hints = append(o.Hints, d)
		}
	}
	if v, ok := e.attr("style"); ok {
		o.Inline = css.ParseDeclarations(v)
	}
	s := st.c.Style(e, o)
	st.memo[k] = s
	return s
}

// presentationDecl parses a presentation attribute as a declaration.
// SVG attributes accept lengths without units, so bare numbers are
// retried as px.
func presentationDecl(r *property.Registry, name, value string) (css.Declaration, bool) {
	vs := css.TrimWhitespace(css.ParseComponentValues(value))
	if len(vs) == 0 {
		return css.Declaration{}, false
	}
	if _, wide := property.IsWideKeyword(vs); wide && name != "font" {
		// CSS-wide keywords are not valid attribute values, except
		// inherit, which SVG 1.1 allowed.
		if !(len(vs) == 1 && strings.EqualFold(vs[0].Value, "inherit")) {
			return css.Declaration{}, false
		}
	}
	d := css.Declaration{Name: name, Value: vs}
	if r.Valid(name, vs) || property.HasVar(vs) {
		return d, true
	}
	px, changed := numbersToPx(vs, name == "filter")
	if changed && r.Valid(name, px) {
		d.Value = px
		return d, true
	}
	return css.Declaration{}, false
}

// numbersToPx turns bare numbers into px lengths, inside functions too
// when deep is set (filter="blur(4)", accepted by browsers in the
// attribute). The zero amount and angle arguments stay numbers.
func numbersToPx(vs []css.Value, deep bool) ([]css.Value, bool) {
	px := make([]css.Value, len(vs))
	changed := false
	for i, v := range vs {
		px[i] = v
		switch {
		case v.Type == css.Number:
			px[i].Type, px[i].Unit, changed = css.Dimension, "px", true
		case deep && (v.IsFunction("blur") || v.IsFunction("drop-shadow")):
			ch, c := numbersToPx(v.Children, false)
			px[i].Children, changed = ch, changed || c
		}
	}
	return px, changed
}

// fontSizes are the absolute font-size keywords, in px.
var fontSizes = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18,
	"x-large": 24, "xx-large": 32, "xxx-large": 48,
}

// computeSVG computes the values the renderer needs computed: font
// sizes become px.
func computeSVG(s *cascade.Style, name string, v []css.Value) []css.Value {
	if name == "font-weight" {
		return computeWeight(s, v)
	}
	if name != "font-size" {
		return v
	}
	parent := 16.0
	if p := s.Parent(); p != nil {
		parent = numPx(p.Value("font-size"), 16)
	}
	x := css.TrimWhitespace(v)
	if len(x) != 1 {
		return pxValue(parent)
	}
	switch t := x[0]; {
	case t.Type == css.Ident:
		kw := strings.ToLower(t.Value)
		if f, ok := fontSizes[kw]; ok {
			return pxValue(f)
		}
		switch kw {
		case "larger":
			return pxValue(parent * 1.2)
		case "smaller":
			return pxValue(parent / 1.2)
		}
	case t.Type == css.Percentage:
		return pxValue(parent * t.Num / 100)
	case t.Type == css.Dimension:
		if f, ok := absLength(t.Num, t.Unit, parent); ok {
			return pxValue(f)
		}
	case t.Type == css.Number:
		return pxValue(t.Num)
	case t.Type == css.Function:
		if m, err := css.ParseMath(t); err == nil {
			env := &css.MathEnv{
				Percent: &css.Quantity{Value: parent, Unit: "px"},
				Length:  func(n float64, unit string) (float64, bool) { return absLength(n, unit, parent) },
			}
			if q, err := m.Eval(env); err == nil && q.Unit == "px" {
				return pxValue(q.Value)
			}
		}
	}
	return pxValue(parent)
}

// computeWeight computes font-weight as a number, resolving bolder and
// lighter against the parent's weight as CSS Fonts 4 does.
func computeWeight(s *cascade.Style, v []css.Value) []css.Value {
	parent := 400.0
	if p := s.Parent(); p != nil {
		parent = numPx(p.Value("font-weight"), 400)
	}
	w := parent
	x := css.TrimWhitespace(v)
	if len(x) == 1 {
		switch t := x[0]; {
		case t.Type == css.Number && t.Num >= 1 && t.Num <= 1000:
			w = t.Num
		case t.Type == css.Ident:
			switch strings.ToLower(t.Value) {
			case "normal":
				w = 400
			case "bold":
				w = 700
			case "bolder":
				switch {
				case parent < 350:
					w = 400
				case parent < 550:
					w = 700
				case parent < 900:
					w = 900
				}
			case "lighter":
				switch {
				case parent < 550:
					w = math.Min(parent, 100)
				case parent < 750:
					w = 400
				default:
					w = 700
				}
			}
		}
	}
	return []css.Value{{Token: css.Token{Type: css.Number, Num: w, Repr: css.FormatNumber(w)}}}
}

// absLength converts a length to px given the font size for em.
func absLength(n float64, unit string, fontSize float64) (float64, bool) {
	switch strings.ToLower(unit) {
	case "px", "":
		return n, true
	case "em":
		return n * fontSize, true
	case "ex":
		return n * fontSize / 2, true
	case "rem":
		return n * 16, true
	case "in":
		return n * 96, true
	case "cm":
		return n * 96 / 2.54, true
	case "mm":
		return n * 96 / 25.4, true
	case "q":
		return n * 96 / 101.6, true
	case "pt":
		return n * 4 / 3, true
	case "pc":
		return n * 16, true
	}
	return 0, false
}

// pxValue is a one-dimension px value.
func pxValue(f float64) []css.Value {
	return []css.Value{{Token: css.Token{Type: css.Dimension, Num: f, Unit: "px", Repr: css.FormatNumber(f)}}}
}

// numPx reads a px or bare number value.
func numPx(v []css.Value, def float64) float64 {
	v = css.TrimWhitespace(v)
	if len(v) == 1 && (v[0].Type == css.Dimension || v[0].Type == css.Number) {
		return v[0].Num
	}
	return def
}
