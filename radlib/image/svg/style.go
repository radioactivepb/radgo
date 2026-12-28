package svg

import (
	"errors"
	"fmt"
	stdhtml "html"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/property"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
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
// the CSS property of the same name. font-size-adjust is one only in the
// specification, not in browsers.
var presentation = map[string]bool{
	"alignment-baseline": true, "baseline-shift": true, "clip-path": true, "clip-rule": true,
	"color": true, "color-interpolation": true, "color-interpolation-filters": true,
	"color-rendering": true, "cursor": true, "direction": true, "display": true,
	"dominant-baseline": true, "fill": true, "fill-opacity": true, "fill-rule": true,
	"filter": true, "flood-color": true, "flood-opacity": true,
	"font-family": true, "font-size": true, "font-stretch": true,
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
	// page is the style that the root inherits from, and around what is
	// around it, for an SVG inside a web page.
	page   *cascade.Style
	around *surroundings
	// rem is the root element's font size, and view what vw and vh are of:
	// the picture's size, or the page's window.
	rem  float64
	view gfx.Rect
	// pageEnv is the environment of the page if it has no window, or nil.
	pageEnv *media.Env
}

type styleKey struct {
	e      *Element
	parent *cascade.Style
}

// svgProperties are the standard properties, with the names that SVG 1.1
// gave the writing modes.
var svgProperties = sync.OnceValue(func() *property.Registry {
	r := property.NewRegistry(property.Standard())
	also := func(name, syntax string) {
		p := property.Standard().Lookup(name)
		r.Add(property.NewProperty(p.Name, p.Syntax().String()+" | "+syntax, p.Initial, p.Inherited))
	}
	also("writing-mode", "lr | lr-tb | rl | rl-tb | tb | tb-rl")
	also("d", "<path()>") // SVG 2 has d: path("..."), as browsers do
	return r
})

// newStyler collects the document's style sheets. Those that it links or
// imports are fetched like images, and take from the same budget.
func newStyler(root *Element, opts *Options, budget *imageBudget) *styler {
	c := cascade.New(svgProperties())
	c.Add(cascade.NewSheet(uaSheet, cascade.UserAgent))
	type loaded struct {
		sheet *cascade.Sheet
		size  int64
	}
	fetched := map[string]loaded{}
	sheets := 0
	c.Loader = func(u string) (*cascade.Sheet, error) {
		// A sheet used again is worked through again.
		if sheets++; sheets > maxSheets {
			return nil, errTooBig
		}
		if l, ok := fetched[u]; ok {
			if !spend(&budget.bytes, l.size) {
				return nil, errTooBig
			}
			c := *l.sheet
			return &c, nil
		}
		data, _, err := opts.fetch(u)
		if err != nil {
			return nil, err
		}
		if !spend(&budget.bytes, int64(len(data))) {
			return nil, errTooBig
		}
		sheet := cascade.NewSheet(string(data), cascade.Author)
		if !strings.HasPrefix(strings.ToLower(u), "data:") {
			sheet.URL = u
		}
		fetched[u] = loaded{sheet, int64(len(data))}
		return sheet, nil
	}
	c.MaxImports = maxSheets
	c.Add(opts.Sheets...)
	if opts.Env != nil {
		c.SetEnv(opts.Env)
	}
	isCSS := func(kind string) bool {
		kind = strings.TrimSpace(kind)
		return kind == "" || strings.EqualFold(kind, "text/css")
	}
	link := func(href, kind, mediaList string) {
		if href == "" || !isCSS(kind) {
			return
		}
		if sheet, err := c.Loader(opts.resolveURL(strings.TrimSpace(href))); err == nil {
			sheet.Media = media.Parse(mediaList)
			c.Add(sheet)
		}
	}
	for _, pi := range root.sheets {
		a := pseudoAttrs(pi)
		if !strings.EqualFold(a["alternate"], "yes") {
			link(a["href"], a["type"], a["media"])
		}
	}
	var walk func(*Element)
	walk = func(e *Element) {
		kind, _ := e.attr("type")
		list, _ := e.attr("media")
		switch {
		case e.is("style"):
			if isCSS(kind) {
				sheet := cascade.NewSheet(e.TextContent(), cascade.Author)
				sheet.URL = opts.BaseURL
				sheet.Media = media.Parse(list)
				c.Add(sheet)
			}
		case e.Space == html.HTMLNS && e.Name == "link":
			rel, _ := e.attr("rel")
			rels := strings.Fields(strings.ToLower(rel))
			if slices.Contains(rels, "stylesheet") && !slices.Contains(rels, "alternate") {
				href, _ := e.attr("href")
				link(href, kind, list)
			}
		}
		for ch := range e.kids() {
			walk(ch)
		}
	}
	walk(root)
	if len(opts.ClassColors) > 0 {
		c.Add(cascade.NewSheet(classColors(opts.ClassColors), cascade.Author))
	}
	st := &styler{c: c, memo: map[styleKey]*cascade.Style{}, rem: 16}
	c.Compute = st.compute
	return st
}

// classColors writes the style sheet of Options.ClassColors, in the order of
// the names: an element with two of the classes looks the same every time.
func classColors(colors map[string]gfx.Color) string {
	var b strings.Builder
	for _, class := range slices.Sorted(maps.Keys(colors)) {
		if class != "" {
			fmt.Fprintf(&b, ".%s{color:%s}\n", css.EscapeIdent(class), colors[class])
		}
	}
	return b.String()
}

// maxSheets is the most style sheets a document may link and import.
const maxSheets = 64

var errTooBig = errors.New("svg: too much data")

// pseudoAttr matches an attribute of an xml-stylesheet instruction.
var pseudoAttr = regexp.MustCompile(`([a-z]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// pseudoAttrs reads the attributes of an <?xml-stylesheet?> instruction.
func pseudoAttrs(inst string) map[string]string {
	attrs := map[string]string{}
	for _, m := range pseudoAttr.FindAllStringSubmatch(inst, -1) {
		attrs[m[1]] = stdhtml.UnescapeString(m[2] + m[3])
	}
	return attrs
}

// style returns e's style, inheriting from parent.
func (st *styler) style(e *Element, parent *cascade.Style) *cascade.Style {
	k := styleKey{e, parent}
	if s, ok := st.memo[k]; ok {
		return s
	}
	o := cascade.Options{Parent: parent}
	for _, a := range e.attrs {
		if a.space == XMLNS && a.name == "space" {
			// xml:space is white-space of old.
			mode := "collapse"
			if strings.TrimSpace(a.value) == "preserve" {
				mode = "preserve-spaces"
			}
			if d, ok := presentationDecl(st.c.Registry(), "white-space-collapse", mode); ok {
				o.Hints = append(o.Hints, d)
			}
			continue
		}
		if a.space != "" || !presentation[a.name] && !geometryHint(e, a.name, a.value) {
			continue
		}
		if d, ok := presentationDecl(st.c.Registry(), a.name, a.value); ok {
			o.Hints = append(o.Hints, d)
		}
	}
	if v, ok := e.attr("style"); ok {
		o.Inline = css.ParseDeclarations(v)
		reg := st.c.Registry()
		for i, d := range o.Inline {
			// As in browsers a bare number is a length here too, but not in font,
			// in functions or in style sheets.
			if px, changed := numbersToPx(d.Value, false); changed && d.Name != "font" && !reg.Valid(d.Name, d.Value) && reg.Valid(d.Name, px) {
				o.Inline[i].Value = px
			}
		}
	}
	s := st.c.Style(st.inScope(e, parent), o)
	st.memo[k] = s
	return s
}

// screen returns the environment of a picture of the size: a screen, or that of
// the page if it doesn't say how large its window is.
func (st *styler) screen(w, h float64) *media.Env {
	if st.pageEnv == nil {
		return media.Screen(w, h)
	}
	env := *st.pageEnv
	env.Width, env.Height = w, h
	return &env
}

// setEnv changes what media queries are about.
func (st *styler) setEnv(env *media.Env) {
	st.c.SetEnv(env)
	clear(st.memo)
}

// A scopedElement is an element of a tree of its own, so that selectors don't
// see what is around it in the document: where a use draws it (SVG 2, "The
// use-element shadow tree"), or in an SVG inside a web page. root is the
// element that the use refers to, or the SVG's; around is the page.
type scopedElement struct {
	e, root *Element
	around  *surroundings
}

// surroundings are an inline SVG's neighbors in the page. Each may be nil.
type surroundings struct {
	parent, prev, next selector.Element
	// svg is the root's node in the page, and nodes those of all elements, for
	// the page's own pseudo-classes. Only FromHTML knows them.
	svg   *html.Node
	nodes map[*Element]*html.Node
	root  *Element
}

// inScope returns e as selectors see it when its style inherits from
// parent: as an element of the document, or of a tree of its own. The root
// of such a tree is the only element with the style of another element than
// its parent.
func (st *styler) inScope(e *Element, parent *cascade.Style) selector.Element {
	if parent == st.page {
		if st.around != nil && e.parent == nil {
			return scopedElement{e, e, st.around}
		}
		return e
	}
	switch p := parent.Element().(type) {
	case scopedElement:
		if p.e == e.parent {
			return scopedElement{e, p.root, p.around}
		}
	case *Element:
		if p == e.parent {
			return e
		}
	}
	return scopedElement{e: e, root: e}
}

func (u scopedElement) in(e *Element) selector.Element {
	if e == nil {
		return nil
	}
	return scopedElement{e, u.root, u.around}
}

func (u scopedElement) Parent() selector.Element {
	if u.e != u.root {
		return u.in(u.e.parent)
	}
	if u.around != nil {
		return u.around.parent
	}
	return nil
}

func (u scopedElement) FirstChild() selector.Element { return u.in(childFrom(u.e.first)) }

func (u scopedElement) PrevSibling() selector.Element {
	if u.e != u.root {
		return u.in(u.e.prevElement())
	}
	if u.around != nil {
		return u.around.prev
	}
	return nil
}

func (u scopedElement) NextSibling() selector.Element {
	if u.e != u.root {
		return u.in(u.e.nextElement())
	}
	if u.around != nil {
		return u.around.next
	}
	return nil
}

func (u scopedElement) LocalName() string { return u.e.Name }
func (u scopedElement) Namespace() string { return u.e.Space }
func (u scopedElement) IsEmpty() bool     { return u.e.IsEmpty() }

func (u scopedElement) EachAttr(fn func(namespace, name, value string) bool) { u.e.EachAttr(fn) }

// MatchPseudoClass implements selector.StateMatcher: the top of such a tree
// isn't the document's root, unless it is an SVG with nothing around it.
func (u scopedElement) MatchPseudoClass(s *selector.Simple, _ *selector.Context) (match, known bool) {
	return false, s.Name == "root" && (u.around == nil || u.around.parent != nil)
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

// compute computes the values the renderer needs computed: font sizes, and
// the lengths that depend on them, become px.
func (st *styler) compute(s *cascade.Style, name string, v []css.Value) []css.Value {
	switch name {
	case "font-weight":
		return computeWeight(s, v)
	case "font-size":
		parent := 16.0
		if p := s.Parent(); p != nil {
			parent = numPx(p.Value("font-size"), 16)
		}
		return pxValue(st.computeFontSize(v, parent))
	case "color":
		return st.computeColor(s, v)
	case "fill", "stroke":
		v = settleColors(v, func() bool { return st.dark(s) })
	}
	// An element that inherits 1em gets the length, not its own font size.
	if hasEm(v) {
		if p := st.c.Registry().Lookup(name); p != nil && p.Inherited || strings.HasPrefix(name, "--") {
			return emToPx(v, numPx(s.Value("font-size"), 16))
		}
	}
	return v
}

// computeColor computes color. The elements that inherit it get the color, and
// don't mix or choose it anew.
func (st *styler) computeColor(s *cascade.Style, v []css.Value) []css.Value {
	parent := func() []css.Value {
		if p := s.Parent(); p != nil {
			return p.Value("color")
		}
		return css.ParseComponentValues("black")
	}
	x := css.TrimWhitespace(v)
	if len(x) != 1 || x[0].IsIdent("currentcolor") {
		return parent()
	}
	cv, err := css.ParseColor(x[0])
	if err != nil {
		return parent()
	}
	if x[0].Type == css.Hash {
		return v
	}
	ctx := &css.ColorContext{Dark: st.dark(s)}
	if x[0].Type == css.Function {
		if p, err := css.ParseColorString(css.Serialize(parent())); err == nil {
			ctx.CurrentColor = p.Resolve(&css.ColorContext{})
		}
	}
	return css.ParseComponentValues(cv.Resolve(ctx).String())
}

// settleColors returns v with the colors that depend on the color scheme
// replaced: who inherits them can have another one.
func settleColors(v []css.Value, dark func() bool) []css.Value {
	var out []css.Value
	set := func(i int, x css.Value) {
		if out == nil {
			out = slices.Clone(v)
		}
		out[i] = x
	}
	for i, x := range v {
		switch {
		case x.IsFunction("light-dark"):
			if args := css.SplitCommas(x.Children); len(args) == 2 {
				k := 0
				if dark() {
					k = 1
				}
				if c := settleColors(css.TrimWhitespace(args[k]), dark); len(c) == 1 {
					set(i, c[0])
				}
			}
		case x.Type == css.Ident:
			name := strings.ToLower(x.Value)
			if css.SystemColor(name, false).Alpha > 0 {
				set(i, css.ParseComponentValues(css.SystemColor(name, dark()).String())[0])
			}
		case len(x.Children) > 0:
			if c := settleColors(x.Children, dark); &c[0] != &x.Children[0] {
				x.Children = c
				set(i, x)
			}
		}
	}
	if out == nil {
		return v
	}
	return out
}

// dark reports whether system colors and light-dark() are the dark ones
// (CSS Color Adjustment 1, 2.2).
func (st *styler) dark(s *cascade.Style) bool {
	var light, dark bool
	for _, v := range s.Value("color-scheme") {
		light = light || v.IsIdent("light")
		dark = dark || v.IsIdent("dark")
	}
	if light && dark {
		env := st.c.Env()
		return env != nil && strings.EqualFold(env.ColorScheme, "dark")
	}
	return dark
}

func isEm(v css.Value) bool { return v.Type == css.Dimension && strings.EqualFold(v.Unit, "em") }

func hasEm(vs []css.Value) bool {
	return slices.ContainsFunc(vs, func(v css.Value) bool { return isEm(v) || hasEm(v.Children) })
}

func emToPx(vs []css.Value, fontSize float64) []css.Value {
	out := slices.Clone(vs)
	for i, v := range out {
		if isEm(v) {
			out[i] = pxValue(v.Num * fontSize)[0]
		} else if v.Children != nil {
			out[i].Children = emToPx(v.Children, fontSize)
		}
	}
	return out
}

// computeFontSize returns a font size in px, given the parent's.
func (st *styler) computeFontSize(v []css.Value, parent float64) float64 {
	x := css.TrimWhitespace(v)
	if len(x) != 1 {
		return parent
	}
	switch t := x[0]; {
	case t.Type == css.Ident:
		kw := strings.ToLower(t.Value)
		if f, ok := fontSizes[kw]; ok {
			return f
		}
		switch kw {
		case "larger":
			return parent * 1.2
		case "smaller":
			return parent / 1.2
		}
	case t.Type == css.Percentage:
		return parent * t.Num / 100
	case t.Type == css.Dimension:
		if f, ok := st.length(t.Num, t.Unit, parent); ok {
			return f
		}
	case t.Type == css.Number:
		return t.Num
	case t.Type == css.Function:
		if m, err := css.ParseMath(t); err == nil {
			env := &css.MathEnv{
				Percent: &css.Quantity{Value: parent, Unit: "px"},
				Length:  func(n float64, unit string) (float64, bool) { return st.length(n, unit, parent) },
			}
			if q, err := m.Eval(env); err == nil && q.Unit == "px" {
				return q.Value
			}
		}
	}
	return parent
}

// computeWeight computes font-weight as a number.
func computeWeight(s *cascade.Style, v []css.Value) []css.Value {
	parent := 400.0
	if p := s.Parent(); p != nil {
		parent = numPx(p.Value("font-weight"), 400)
	}
	return weightOf(v, parent)
}

// weightOf resolves bolder and lighter against the parent's weight as CSS
// Fonts 4 does.
func weightOf(v []css.Value, parent float64) []css.Value {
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

// length converts a length to px given the font size for em.
func (st *styler) length(n float64, unit string, fontSize float64) (float64, bool) {
	switch strings.ToLower(unit) {
	case "rem":
		return n * st.rem, true
	case "vw", "svw", "lvw", "dvw", "vi", "svi", "lvi", "dvi":
		return n / 100 * st.view.W, true
	case "vh", "svh", "lvh", "dvh", "vb", "svb", "lvb", "dvb":
		return n / 100 * st.view.H, true
	case "vmin", "svmin", "lvmin", "dvmin":
		return n / 100 * math.Min(st.view.W, st.view.H), true
	case "vmax", "svmax", "lvmax", "dvmax":
		return n / 100 * math.Max(st.view.W, st.view.H), true
	}
	return absLength(n, unit, fontSize)
}

// absLength is length for the units that depend on nothing else.
func absLength(n float64, unit string, fontSize float64) (float64, bool) {
	switch strings.ToLower(unit) {
	case "px", "":
		return n, true
	case "em":
		return n * fontSize, true
	case "ex", "ch":
		return n * fontSize / 2, true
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
