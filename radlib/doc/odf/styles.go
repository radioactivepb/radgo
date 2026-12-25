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
	list                          listLevels // of listStyle, or nil
	outline                       int
	look                          *textLook // text, parsed on first use
}

// listLevels are the levels of a list style by their text:level.
type listLevels map[string]listLevel

type listLevel struct {
	ordered bool
	start   int
}

type styles struct {
	byKey     map[string]*style     // family + "/" + name
	defaults  map[string]*style     // default style per family
	lists     map[string]listLevels // text:list-style by name
	fontFaces map[string]string     // style:font-face name -> family
}

func newStyles(p *pkg) *styles {
	s := &styles{byKey: map[string]*style{}, defaults: map[string]*style{}, lists: map[string]listLevels{}, fontFaces: map[string]string{}}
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
				s.lists[k.attr(nsStyle, "name")] = readListLevels(k)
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
	// Parents and list styles are found once: a long name may be shared
	// by a style that every paragraph or cell uses.
	for _, st := range s.byKey {
		if st.listStyle != "" {
			st.list = s.lists[st.listStyle]
		}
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

// readListLevels reads the levels of a text:list-style; the first of two
// with one number counts.
func readListLevels(ls *node) listLevels {
	out := listLevels{}
	for _, k := range ls.kids {
		n := k.attr(nsText, "level")
		if _, ok := out[n]; ok || n == "" {
			continue
		}
		var l listLevel
		// A level without a number format shows no number.
		if k.is(nsText, "list-level-style-number") && k.attr(nsStyle, "num-format") != "" {
			l.ordered = true
			l.start, _ = strconv.Atoi(k.attr(nsText, "start-value"))
		}
		out[n] = l
	}
	return out
}

// listLevel reports whether level (from 0) of a list style is numbered,
// and its start value. The list style is the list's, else (when that is
// nil) the one of the paragraph's style chain.
func (s *styles) listLevel(list listLevels, level int, ps []*style) (ordered bool, start int) {
	if list == nil {
		for _, st := range ps {
			if st.listStyle != "" {
				list = st.list
				break
			}
		}
	}
	l := list[strconv.Itoa(level+1)]
	return l.ordered, l.start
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
		s.apply(&rp, d)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		s.apply(&rp, chain[i])
	}
	return rp
}

// textLook is what a style's text properties say. They are parsed once
// per style, not for each paragraph and span that has it: a small file can
// give one style an attribute of megabytes and use it everywhere.
type textLook struct {
	props                                             runProps
	bold, italic, underline, strike, pos, font, color bool // the props stated
}

func (s *styles) apply(rp *runProps, st *style) {
	if st.text == nil {
		return
	}
	if st.look == nil {
		st.look = s.parseText(st.text)
	}
	l := st.look
	if l.bold {
		rp.bold = l.props.bold
	}
	if l.italic {
		rp.italic = l.props.italic
	}
	if l.underline {
		rp.underline = l.props.underline
	}
	if l.strike {
		rp.strike = l.props.strike
	}
	if l.pos {
		rp.sup, rp.sub = l.props.sup, l.props.sub
	}
	if l.font {
		rp.font, rp.code = l.props.font, l.props.code
	}
	if l.color {
		rp.color = l.props.color
	}
}

func (s *styles) parseText(tp *node) *textLook {
	l := &textLook{}
	rp := &l.props
	if w := tp.attr(nsFO, "font-weight"); w != "" {
		n, err := strconv.Atoi(w)
		l.bold, rp.bold = true, w == "bold" || err == nil && n >= 600
	}
	if v := tp.attr(nsFO, "font-style"); v != "" {
		l.italic, rp.italic = true, v == "italic" || v == "oblique"
	}
	if v := tp.attr(nsStyle, "text-underline-style"); v != "" {
		l.underline, rp.underline = true, v != "none"
	}
	if v := tp.attr(nsStyle, "text-line-through-style"); v != "" {
		l.strike, rp.strike = true, v != "none"
	}
	if v := tp.attr(nsStyle, "text-position"); v != "" {
		f := strings.Fields(v)
		if len(f) == 0 {
			f = []string{""}
		}
		l.pos = true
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
		l.font, rp.font, rp.code = true, v, isCodeFont(v)
	} else if v := tp.attr(nsFO, "font-family"); v != "" {
		v = strings.Trim(v, `'"`)
		l.font, rp.font, rp.code = true, v, isCodeFont(v)
	}
	if tp.attr(nsStyle, "use-window-font-color") == "true" {
		l.color, rp.color = true, "" // automatic, whatever fo:color says
	} else if v := tp.attr(nsFO, "color"); len(v) == 7 && v[0] == '#' {
		l.color, rp.color = true, strings.ToUpper(v[1:])
		if rp.color == "000000" {
			rp.color = ""
		}
	}
	return l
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
