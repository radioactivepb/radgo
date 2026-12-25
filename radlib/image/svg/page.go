package svg

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/property"
)

// pageStyle returns a style of c with what an inline SVG inherits from the
// element around it, whose style is s. That one can come from another
// cascade, which may not compute values: font sizes, font weights and lengths
// are computed here, from the top of the page down.
func pageStyle(c *cascade.Cascade, s *cascade.Style) *cascade.Style {
	var chain []*cascade.Style
	for p := s; p != nil; p = p.Parent() {
		chain = append(chain, p)
	}
	slices.Reverse(chain)
	size, rootSize := 16.0, 16.0
	values := map[string][]css.Value{}
	for i, p := range chain {
		// set returns what p sets a property to, and false if p inherits it.
		set := func(name string) ([]css.Value, bool) {
			d := p.Declared(name)
			if d == nil {
				return nil, false
			}
			if kw, ok := property.IsWideKeyword(d.Value); ok && kw != "initial" {
				return nil, false
			}
			return p.Value(name), true
		}
		if v, ok := set("font-size"); ok {
			size = computeFontSize(absolute(v, size, rootSize), size)
		}
		if i == 0 {
			rootSize = size
		}
		for _, name := range p.Names() {
			if strings.HasPrefix(name, "--") {
				continue // CustomNames has the inherited ones too
			}
			prop := c.Registry().Lookup(name)
			if prop == nil || !prop.Inherited || name == "font-size" {
				continue
			}
			v, ok := set(name)
			if x := css.TrimWhitespace(v); !ok || name == "color" && len(x) == 1 && x[0].Type == css.Ident && strings.EqualFold(x[0].Value, "currentcolor") {
				continue
			}
			if name == "font-weight" {
				v = weightOf(v, numPx(values[name], 400))
			}
			values[name] = absolute(v, size, rootSize)
		}
	}
	values["font-size"] = pxValue(size)
	for _, name := range s.CustomNames() {
		if v, ok := s.Custom(name); ok {
			values[name] = v
		}
	}
	o := cascade.Options{}
	for name, v := range values {
		o.Inline = append(o.Inline, css.Declaration{Name: name, Value: v})
	}
	return c.Style(nil, o)
}

// absolute replaces lengths in units of the font size by px.
func absolute(vs []css.Value, size, rootSize float64) []css.Value {
	out := slices.Clone(vs)
	for i, v := range out {
		if v.Children != nil {
			out[i].Children = absolute(v.Children, size, rootSize)
			continue
		}
		if v.Type != css.Dimension {
			continue
		}
		switch strings.ToLower(v.Unit) {
		case "em", "ex", "ch":
			px, _ := absLength(v.Num, v.Unit, size)
			out[i] = pxValue(px)[0]
		case "rem":
			out[i] = pxValue(v.Num * rootSize)[0]
		}
	}
	return out
}

// pageFontSize is the font size of the page's root element, for rem.
func pageFontSize(s *cascade.Style) float64 {
	for s.Parent() != nil {
		s = s.Parent()
	}
	return computeFontSize(absolute(s.Value("font-size"), 16, 16), 16)
}

// pageLang returns the language of the page around an inline SVG.
func pageLang(s *cascade.Style) (lang string, ok bool) {
	if s == nil {
		return "", false
	}
	for e := s.Element(); e != nil && !ok; e = e.Parent() {
		e.EachAttr(func(space, name, value string) bool {
			if name == "lang" && (space == "" || space == XMLNS) {
				lang, ok = strings.TrimSpace(value), true
			}
			return true
		})
	}
	return lang, ok
}
