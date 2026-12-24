package odf

import (
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// style is a paragraph or text style.
type style struct {
	name, display, family, parent string
	up                            *style // the parent style, or nil
	auto                          bool   // automatic (unnamed in the UI)
	text                          *node
	cell, para                    *node // table-cell and paragraph properties
	align                         string
	listStyle                     string
	outline                       int
}

type styles struct {
	byKey     map[string]*style // family + "/" + name
	defaults  map[string]*style // default style per family
	lists     map[string]*node  // text:list-style by name
	fontFaces map[string]string // style:font-face name -> family
}

func newStyles(p *pkg) *styles {
	s := &styles{byKey: map[string]*style{}, defaults: map[string]*style{}, lists: map[string]*node{}, fontFaces: map[string]string{}}
	add := func(container *node, auto bool) {
		if container == nil {
			return
		}
		for _, k := range container.kids {
			switch {
			case k.is(nsStyle, "style"):
				st := &style{
					name: k.attr(nsStyle, "name"), display: k.attr(nsStyle, "display-name"),
					family: k.attr(nsStyle, "family"), parent: k.attr(nsStyle, "parent-style-name"),
					auto: auto, text: k.child(nsStyle, "text-properties"),
					cell: k.child(nsStyle, "table-cell-properties"), para: k.child(nsStyle, "paragraph-properties"),
					listStyle: k.attr(nsStyle, "list-style-name"),
				}
				st.outline, _ = strconv.Atoi(k.attr(nsStyle, "default-outline-level"))
				switch a := k.child(nsStyle, "paragraph-properties").attr(nsFO, "text-align"); a {
				case "start", "left":
					st.align = "left"
				case "end", "right":
					st.align = "right"
				case "center":
					st.align = "center"
				case "justify":
					st.align = "both"
				}
				s.byKey[st.family+"/"+st.name] = st
			case k.is(nsStyle, "default-style"):
				s.defaults[k.attr(nsStyle, "family")] = &style{family: k.attr(nsStyle, "family"), text: k.child(nsStyle, "text-properties")}
			case k.is(nsText, "list-style"):
				s.lists[k.attr(nsStyle, "name")] = k
			case k.is(nsStyle, "font-face"):
				if f := strings.Trim(k.attr(nsSVG, "font-family"), `'"`); f != "" {
					s.fontFaces[k.attr(nsStyle, "name")] = f
				}
			}
		}
	}
	for _, doc := range []*node{p.styles, p.content} {
		if doc == nil {
			continue
		}
		add(doc.child(nsOffice, "font-face-decls"), false)
		add(doc.child(nsOffice, "styles"), false)
		add(doc.child(nsOffice, "automatic-styles"), true)
	}
	// Parents are found once: a long parent name may be shared by a
	// style that every paragraph or cell uses.
	for _, st := range s.byKey {
		if st.parent != "" {
			st.up = s.byKey[st.family+"/"+st.parent]
		}
	}
	return s
}

// chain returns a style and its ancestors, nearest first.
func (s *styles) chain(family, name string) []*style {
	var out []*style
	if name == "" {
		return nil
	}
	for st := s.byKey[family+"/"+name]; st != nil && len(out) < 32; st = st.up {
		out = append(out, st)
	}
	return out
}

func (s *styles) outlineLevel(ps []*style) int {
	for _, st := range ps {
		if st.outline > 0 {
			return min(st.outline, 9)
		}
	}
	return 0
}

// listLevel reports whether level (from 0) of a list style is numbered,
// and its start value. The list style comes from the list, else from the
// paragraph's style chain.
func (s *styles) listLevel(listStyle string, level int, ps []*style) (ordered bool, start int) {
	ls := s.lists[listStyle]
	if ls == nil {
		for _, st := range ps {
			if st.listStyle != "" {
				ls = s.lists[st.listStyle]
				break
			}
		}
	}
	if ls == nil {
		return false, 0
	}
	want := strconv.Itoa(level + 1)
	for _, k := range ls.kids {
		if k.attr(nsText, "level") != want {
			continue
		}
		if k.is(nsText, "list-level-style-number") {
			if k.attr(nsStyle, "num-format") == "" {
				return false, 0 // numbering without a number
			}
			start, _ = strconv.Atoi(k.attr(nsText, "start-value"))
			return true, start
		}
		return false, 0
	}
	return false, 0
}

// runProps is resolved character formatting.
type runProps struct {
	bold, italic, underline, strike, sup, sub, code bool
	font, color                                     string
}

func (r runProps) run() docx.Run {
	return docx.Run{Bold: r.bold, Italic: r.italic, Underline: r.underline, Strike: r.strike,
		Superscript: r.sup, Subscript: r.sub, Code: r.code, Color: r.color}
}

// textProps applies a style chain's text properties over base (or the
// paragraph defaults when base is nil).
func (s *styles) textProps(chain []*style, base *runProps) runProps {
	var rp runProps
	if base != nil {
		rp = *base
	} else if d := s.defaults["paragraph"]; d != nil {
		s.apply(&rp, d.text)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		s.apply(&rp, chain[i].text)
	}
	return rp
}

func (s *styles) apply(rp *runProps, tp *node) {
	if tp == nil {
		return
	}
	if w := tp.attr(nsFO, "font-weight"); w != "" {
		n, err := strconv.Atoi(w)
		rp.bold = w == "bold" || err == nil && n >= 600
	}
	if v := tp.attr(nsFO, "font-style"); v != "" {
		rp.italic = v == "italic" || v == "oblique"
	}
	if v := tp.attr(nsStyle, "text-underline-style"); v != "" {
		rp.underline = v != "none"
	}
	if v := tp.attr(nsStyle, "text-line-through-style"); v != "" {
		rp.strike = v != "none"
	}
	if v := tp.attr(nsStyle, "text-position"); v != "" {
		f := strings.Fields(v)
		if len(f) == 0 {
			f = []string{""}
		}
		rp.sup, rp.sub = false, false
		switch {
		case f[0] == "super":
			rp.sup = true
		case f[0] == "sub":
			rp.sub = true
		case strings.HasSuffix(f[0], "%"):
			if n, err := strconv.ParseFloat(strings.TrimSuffix(f[0], "%"), 64); err == nil {
				rp.sup, rp.sub = n > 0, n < 0
			}
		}
	}
	if v := tp.attr(nsStyle, "font-name"); v != "" {
		if fam, ok := s.fontFaces[v]; ok {
			v = fam
		}
		rp.font = v
		rp.code = isCodeFont(v)
	} else if v := tp.attr(nsFO, "font-family"); v != "" {
		rp.font = strings.Trim(v, `'"`)
		rp.code = isCodeFont(rp.font)
	}
	if v := tp.attr(nsFO, "color"); len(v) == 7 && v[0] == '#' {
		rp.color = strings.ToUpper(v[1:])
		if rp.color == "000000" {
			rp.color = ""
		}
	}
}

// maxFontNameScan is how much of a font name isCodeFont examines. It is
// called for every run (or style), and the name can come from one style
// or table entry shared by all of them, so examining all of a long name
// makes reading quadratic (#385). Real font names are far shorter.
const maxFontNameScan = 256

func isCodeFont(f string) bool {
	if len(f) > maxFontNameScan {
		f = f[:maxFontNameScan]
	}
	l := strings.ToLower(f)
	for _, m := range []string{"courier", "consolas", "menlo", "monaco", "lucida console", "lucida sans typewriter", "inconsolata", "mono", "code", "andale"} {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}
