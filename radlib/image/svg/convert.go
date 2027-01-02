package svg

import (
	"io"
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/net/url"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// Options control parsing and resolution.
type Options struct {
	// Sheets are style sheets for the document, such as those of the page
	// around an inline SVG. They come before the document's own <style>
	// elements, whose rules therefore win when both have the same
	// specificity; a rule here overrides them with a higher one or with
	// !important.
	Sheets []*cascade.Sheet
	// ClassColors sets the CSS color of the elements of a class, by the
	// class's name, for icons that are drawn in a color of the program's:
	// see Icons in the text color in the package documentation. It takes
	// the place of what the document's own <style> elements say for the
	// class. The style attribute of an element still wins, and so does a
	// rule with a higher specificity or !important. SVG images inside the
	// document keep their colors.
	//
	// Experimental: new in 1.3.
	ClassColors map[string]gfx.Color
	// Parent is the style of the element around an inline SVG, from the
	// page's own cascade. The <svg> inherits from it: its color, which
	// currentColor means, fonts, custom properties and language. If the
	// cascade has a Compute function, the values are those it gives. rem, vw
	// and vh are the page's, but vw and vh are Env's if that is set. When
	// nil, the <svg> is styled as if it stood alone.
	//
	// Parent brings no rules of the page: those are in Sheets, and match as
	// in the page. They see the elements around the <svg>, though its
	// siblings only with FromHTML, and the cascade's own pseudo-classes (its
	// Context.PseudoClass) are asked, about elements inside the <svg> only
	// with FromHTML.
	//
	// A Style isn't safe for concurrent use: neither are two builds with
	// styles of the same page.
	//
	// Experimental: what an inline SVG takes from its page may still change.
	Parent *cascade.Style
	// Env is the media environment for @media rules. Nil means that of
	// Parent's cascade, and without one a screen the size of the image.
	Env *media.Env
	// Load fetches the images, fonts and style sheets that the document
	// refers to, and the sheets that Sheets import, for every document
	// again (url is resolved against BaseURL). When nil, only data: URLs
	// load. A document loads at most 64 style sheets.
	//
	// The document chooses the url, which may be file:///etc/passwd, an
	// address inside your network, or, without a BaseURL, a path such as
	// ../../x. It also chooses how many images there are: Load is called for
	// every address, without a limit. For a document you don't trust, Load
	// must check each address and bound the size and number of what it
	// fetches.
	//
	// Experimental: it may be given a context and say what the file is for.
	Load func(url string) ([]byte, error)
	// BaseURL is the document's address.
	BaseURL string
	// Languages lists the user's languages for systemLanguage
	// ("en-US", "fr"); empty means English.
	Languages []string
	// MaxNodes bounds the size of the resolved tree, so that <use>
	// chains cannot multiply a small document into a huge one; 0 means
	// 100,000, which takes about two seconds to resolve. An element that
	// is referenced again also counts one node per 256 bytes of its
	// attributes and text, since they are read again, and dashes and the
	// segments of shared clip paths one node per 64. Raise it for
	// very large documents such as detailed maps. A negative value means
	// no limit, for trusted input only: a document of a few hundred bytes
	// can then nest <use> references into billions of nodes and exhaust
	// memory and time. What is past the limit is left out, without an error.
	MaxNodes int
	// Fonts supplies the fonts for <text>. Nil means text is not drawn,
	// so that a program never reads the system's fonts unless it asks
	// to. Use SystemFonts() for the installed fonts.
	Fonts FontSource
	// MaxTextChars bounds the characters of text laid out per document,
	// SVG images it references included; 0 means 1<<17 (131,072). Text
	// past the limit is left out. The glyph outline segments drawn are
	// bounded at 32 per allowed character, which covers Latin text;
	// complex glyphs, such as CJK ones, can reach that bound first. The
	// work of the fonts' rules and the glyphs that they add are bounded
	// likewise (see Limits in the package documentation). A negative value
	// means none of these limits, for trusted input only.
	MaxTextChars int

	nest   *nesting      // set for an SVG <image>'s document
	around *surroundings // with Parent, by FromHTML
}

// Parse reads an SVG document and resolves it into a render tree. As in
// browsers, a document that is cut off or malformed is drawn up to the error,
// and Parse returns no error for it if its root element was read.
func Parse(r io.Reader, opts *Options) (*Document, error) {
	root, err := parseXML(r)
	if err != nil {
		return nil, err
	}
	return Build(root, opts)
}

// ParseString is Parse on a string.
func ParseString(s string, opts *Options) (*Document, error) {
	return Parse(strings.NewReader(s), opts)
}

// FromHTML resolves an <svg> element of a parsed HTML document (inline
// SVG) into a render tree. The page's style sheets apply when they are in
// opts.Sheets, and what the element inherits from the page when the style of
// the element around it is in opts.Parent.
//
// Experimental: like Options.Parent, it may still change.
func FromHTML(n *html.Node, opts *Options) (*Document, error) {
	if n == nil || n.Type != html.ElementNode || n.Namespace != html.SVGNS || n.Data != "svg" {
		return nil, ErrNotSVG
	}
	if opts == nil || opts.Parent == nil {
		return Build(fromHTML(n, nil), opts)
	}
	o, in := *opts, &surroundings{svg: n}
	if opts.Parent.Cascade().Context.PseudoClass != nil {
		in.nodes = map[*Element]*html.Node{}
	}
	e := selector.HTML(n)
	in.parent, in.prev, in.next = in.wrap(e.Parent()), in.wrap(e.PrevSibling()), in.wrap(e.NextSibling())
	if in.parent == nil {
		in.parent = opts.Parent.Element() // of an element that isn't in the page yet
	}
	in.root = fromHTML(n, in.nodes)
	o.around = in
	return Build(in.root, &o)
}

// Build resolves a parsed element tree whose root is an <svg> element.
//
// Experimental: how elements are edited may still change.
func Build(root *Element, opts *Options) (*Document, error) {
	if !root.is("svg") {
		return nil, ErrNotSVG
	}
	if opts == nil {
		opts = &Options{}
	}
	c := &conv{opts: opts, ids: map[string]*Element{}, active: map[*Element]bool{}, pending: map[*Group]pendingFX{}}
	if opts.nest != nil {
		// An SVG <image>: share the referencing document's budget.
		c.budget = opts.nest.budget
		c.img = opts.nest.img
		c.textChars = opts.nest.chars
		c.tcache = opts.nest.tc
	} else {
		t := opts.MaxTextChars
		switch {
		case t == 0:
			t = defaultMaxTextChars
		case t < 0:
			t = math.MaxInt
		}
		c.textChars = &t
		c.img = &imageBudget{pixels: maxImagePixels, bytes: maxImageBytes}
		n := opts.MaxNodes
		switch {
		case n == 0:
			n = 100_000
		case n < 0:
			n = math.MaxInt // spend counts down from here: no limit
		}
		c.budget = &n
	}
	var index func(*Element)
	index = func(e *Element) {
		if id := e.ID(); id != "" {
			if _, dup := c.ids[id]; !dup {
				c.ids[id] = e
			}
		}
		for ch := range e.kids() {
			index(ch)
		}
	}
	index(root)
	c.root = root

	// The root's size: width and height, else the viewBox's, else that of CSS
	// for what has none. A viewBox gives the ratio when only one of the two is
	// set.
	vb, hasVB := parseViewBox(root)
	w, h := 300.0, 150.0
	if hasVB {
		w, h = vb.W, vb.H
	} else if opts.nest != nil {
		w, h = opts.nest.w, opts.nest.h
	}
	c.st = newStyler(root, opts, c.img)
	c.vp = []gfx.Rect{{W: w, H: h}}
	c.st.view = c.vp[0]
	inPage := opts.Parent != nil && c.st.inPage(opts)
	if opts.Env == nil && !inPage {
		c.st.c.SetEnv(c.st.screen(w, h))
	}
	rs := c.st.style(root, c.st.page)
	if opts.Parent == nil {
		c.st.rem = numPx(rs.Value("font-size"), 16)
	}
	rw, wOK := c.geomLength(root, rs, "width", axisX)
	rh, hOK := c.geomLength(root, rs, "height", axisY)
	// A zero width or height disables rendering, but the size stays
	// usable; a negative one is an error, as if there were none.
	disabled := wOK && rw == 0 || hOK && rh == 0 || viewBoxDisables(root)
	wOK, hOK = wOK && rw >= 0, hOK && rh >= 0
	if wOK && rw > 0 {
		w = rw
		if hasVB && !hOK {
			h = w * vb.H / vb.W
		}
	}
	if hOK && rh > 0 {
		h = rh
		if hasVB && !wOK {
			w = h * vb.W / vb.H
		}
	}
	if size := (gfx.Rect{W: w, H: h}); size != c.st.view && !inPage {
		c.st.view = size
		if opts.Env == nil {
			// Media queries are about the picture's size.
			c.st.c.SetEnv(c.st.screen(w, h))
		}
		clear(c.st.memo)
		if opts.Parent == nil {
			c.st.rem = 16 // for the root's own font size
		}
		rs = c.st.style(root, c.st.page)
		if opts.Parent == nil {
			c.st.rem = numPx(rs.Value("font-size"), 16)
		}
	}
	doc := &Document{Width: w, Height: h, Source: root, Root: &Group{Transform: gfx.Identity, Opacity: 1}}
	g := &Group{ID: root.ID(), Transform: gfx.Identity, Opacity: 1}
	if hasVB {
		par := parseAspect(root)
		g.Transform = viewBoxTransform(vb, par, w, h)
		c.vp[0] = vb
	} else {
		c.vp[0] = gfx.Rect{W: w, H: h}
	}
	if t, ok := c.rawTransform(root, rs, gfx.Rect{W: w, H: h}); ok {
		// The root's transform-origin defaults to its center.
		g.Transform = g.Transform.Then(c.aroundOrigin(t, rs, gfx.Rect{W: w, H: h}, true))
	}
	if disabled || ident(rs, "display") == "none" || !c.conditionsPass(root) {
		return doc, nil
	}
	if v := css.TrimWhitespace(rs.Value("background-color")); len(v) == 1 {
		if col, ok := c.color(v[0], rs); ok && col.A > 0 {
			doc.Root.Children = append(doc.Root.Children, &Path{Data: gfx.NewPath().Rect(gfx.Rect{W: w, H: h}), Fill: &Fill{Paint: Color{col}, Opacity: 1}})
		}
	}
	doc.Root.Children = append(doc.Root.Children, g)
	c.effects(g, root, rs)
	c.children(root, rs, g)
	if !c.finish(g) {
		g.Children = nil
	}
	if c.fixedStrokes {
		(&settler{}).group(doc.Root, gfx.Identity)
	}
	return doc, nil
}

// conv holds the state of a tree resolution.
type conv struct {
	opts        *Options
	st          *styler
	ids         map[string]*Element
	vp          []gfx.Rect   // viewport stack, for percentages
	budget      *int         // nodes left, shared with nested SVG images
	img         *imageBudget // <image> content left, shared likewise
	textChars   *int         // characters of text left, shared likewise
	tcache      *textCache   // fonts and glyph outlines used so far
	rules       *fontRules   // @font-face rules, nil when none
	rulesRead   bool
	anc         map[ancKey]ancVal                    // inherited text attributes
	decoMemo    map[*cascade.Style][3]*cascade.Style // who sets the decorations in force
	filterCosts map[*Element]int                     // conversion cost of filter elements
	read        map[*Element]bool                    // big elements read once already, for spendRepeat
	docStyles   map[*Element]*cascade.Style          // styles in document position
	root        *Element
	order       map[*Element][2]int32 // pre-order number and last descendant's, for isAncestor
	images      map[string]*loaded
	views       map[svgView]*loaded
	bounds      map[*Group]gfx.Rect  // finished groups' bounding boxes
	strokeBoxes map[*Group]gfx.Rect  // the same with strokes
	visual      map[*Group]visualBox // and the boxes they draw inside
	clipMemo    map[fxKey]clipResult
	maskMemo    map[fxKey]maskResult
	patternMemo map[fxKey]paintResult
	gradMemo    map[*Element]gradBase
	stopMemo    map[*Element][]Stop // each gradient element's own stops
	// curColors remembers the color property of computed styles.
	curColors map[*cascade.Style]gfx.Color
	active    map[*Element]bool // elements being resolved, for reference cycles
	// noFilter marks elements whose filter is dropped because an
	// feImage of that filter draws them.
	noFilter map[*Element]bool
	// pending holds groups' unresolved clip paths, masks and filters.
	pending map[*Group]pendingFX
	// inClip is set while resolving a clipPath's content.
	inClip bool
	// context is the element whose paints context-fill and context-stroke
	// are, nil when there is none.
	context *paintContext
	// fixedStrokes is set when a path has vector-effect:
	// non-scaling-stroke.
	fixedStrokes bool
	// unitFace is the font that ch and ex are of, where it is known.
	unitFace *sfnt.Font
	// listEntries counts the entries of position lists read, so that
	// tests can bound them.
	listEntries int
}

// axis says what a percentage length is relative to.
type axis uint8

const (
	axisX axis = iota
	axisY
	axisOther
)

// viewport returns the current viewport, a zero one outside of Build.
func (c *conv) viewport() gfx.Rect {
	if len(c.vp) == 0 {
		return gfx.Rect{}
	}
	return c.vp[len(c.vp)-1]
}

// lengthOf resolves one length token.
func (c *conv) lengthOf(v css.Value, s *cascade.Style, ax axis) (float64, bool) {
	vp := c.viewport()
	switch ax {
	case axisX:
		return c.lengthIn(v, s, vp.W)
	case axisY:
		return c.lengthIn(v, s, vp.H)
	}
	return c.lengthIn(v, s, math.Sqrt((vp.W*vp.W+vp.H*vp.H)/2))
}

// attrLength parses a length attribute.
func (c *conv) attrLength(v string, s *cascade.Style, ax axis) (float64, bool) {
	vs := css.TrimWhitespace(css.ParseComponentValues(v))
	if len(vs) != 1 {
		return 0, false
	}
	return c.lengthOf(vs[0], s, ax)
}

// length reads a length attribute with a default.
func (c *conv) length(e *Element, name string, s *cascade.Style, ax axis, def float64) float64 {
	if v, ok := e.attr(name); ok {
		if f, ok := c.attrLength(v, s, ax); ok {
			return f
		}
	}
	return def
}

// propLength reads a length-valued property.
func (c *conv) propLength(s *cascade.Style, name string, ax axis, def float64) float64 {
	v := css.TrimWhitespace(s.Value(name))
	if len(v) == 1 {
		if f, ok := c.lengthOf(v[0], s, ax); ok {
			return f
		}
	}
	return def
}

// number reads a number or percentage property, clamped to [0, 1].
func unitValue(s *cascade.Style, name string) float64 {
	v := css.TrimWhitespace(s.Value(name))
	if len(v) != 1 {
		return 1
	}
	f := 1.0
	switch v[0].Type {
	case css.Number:
		f = v[0].Num
	case css.Percentage:
		f = v[0].Num / 100
	}
	return math.Max(0, math.Min(1, f))
}

// ident returns a one-ident property value, lowercased.
func ident(s *cascade.Style, name string) string {
	v := css.TrimWhitespace(s.Value(name))
	if len(v) == 1 && v[0].Type == css.Ident {
		return strings.ToLower(v[0].Value)
	}
	return ""
}

// spend counts a node against the budget.
func (c *conv) spend() bool {
	*c.budget--
	return *c.budget >= 0
}

// defaultMaxTextChars is the default of Options.MaxTextChars.
const defaultMaxTextChars = 1 << 17

// spendN takes n nodes from the budget.
func (c *conv) spendN(n int) bool {
	*c.budget -= n
	return *c.budget >= 0
}

// spendRepeat charges the budget for reading an element's attributes
// and character data again, at one node per repeatBytes bytes. The first
// reading is free: it is linear in the size of the document. What a
// reference repeats is not, so a big element that is referenced many
// times costs as many nodes as the work it makes.
func (c *conv) spendRepeat(e *Element) {
	n := attrBytes(e)
	if h, ok := e.href(); ok && e.Name == "image" {
		// The image itself is decoded once: only its address is looked
		// up again.
		n -= len(h) - len(h)/16
	}
	for it := e.first; it != nil; it = it.next {
		n += len(it.text)
	}
	if n < repeatBytes {
		return
	}
	if !c.read[e] {
		if c.read == nil {
			c.read = map[*Element]bool{}
		}
		c.read[e] = true
		return
	}
	c.spendN(n / repeatBytes)
}

// repeatBytes is how much source text read again counts as one node, and
// repeatValues how many values of a declaration, which a rule may give to
// any number of elements.
const (
	repeatBytes  = 256
	repeatValues = 64
)

// attrBytes is the size of an element's attributes, counting 16 bytes
// more for each: every lookup scans them.
func attrBytes(e *Element) int {
	n := 0
	for _, a := range e.attrs {
		n += 16 + len(a.space) + len(a.name) + len(a.value)
	}
	return n
}

// children resolves e's child elements into g.
func (c *conv) children(e *Element, s *cascade.Style, g *Group) {
	for ch := range e.kids() {
		c.element(ch, s, g)
	}
}

// element resolves one element into out.
func (c *conv) element(e *Element, ps *cascade.Style, out *Group) {
	if e.Space != NS || !c.spend() {
		return
	}
	switch e.Name {
	case "g", "a", "svg", "switch", "use", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image", "text":
	default:
		return
	}
	if c.spendRepeat(e); *c.budget < 0 {
		return
	}
	if !c.conditionsPass(e) {
		return
	}
	s := c.st.style(e, ps)
	if ident(s, "display") == "none" {
		return
	}
	switch e.Name {
	case "g", "a":
		g := c.group(e, s)
		c.children(e, s, g)
		c.attach(out, g)
	case "switch":
		g := c.group(e, s)
		for ch := range e.kids() {
			if ch.Space == NS && c.conditionsPass(ch) && isRenderable(ch) {
				c.element(ch, s, g)
				break
			}
		}
		c.attach(out, g)
	case "svg":
		c.nestedSVG(e, s, out)
	case "use":
		c.use(e, s, out)
	case "image":
		c.image(e, s, out)
	case "text":
		c.text(e, s, out)
	default:
		c.shape(e, s, out)
	}
}

// isRenderable reports whether a switch child can be chosen. A foreignObject
// can't: it is not drawn, and what comes after it is there for that case
// (diagrams.net writes the text of its boxes twice like this).
func isRenderable(e *Element) bool {
	switch e.Name {
	case "g", "a", "svg", "switch", "use", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image", "text":
		return true
	}
	return false
}

// conditionsPass evaluates conditional processing attributes.
func (c *conv) conditionsPass(e *Element) bool {
	if v, ok := e.attr("requiredExtensions"); ok {
		if strings.TrimSpace(v) == "" {
			return false
		}
		return false // no extensions are supported
	}
	if v, ok := e.attr("requiredFeatures"); ok && strings.TrimSpace(v) == "" {
		return false
	}
	if v, ok := e.attr("systemLanguage"); ok {
		langs := c.opts.Languages
		if len(langs) == 0 {
			langs = []string{"en"}
		}
		match := false
		for _, want := range strings.Split(v, ",") {
			want = strings.TrimSpace(want)
			for _, have := range langs {
				if want == "" {
					continue
				}
				if strings.EqualFold(want, have) || strings.HasPrefix(strings.ToLower(have), strings.ToLower(want)+"-") ||
					strings.EqualFold(strings.SplitN(want, "-", 2)[0], have) {
					match = true
				}
			}
		}
		if !match {
			return false
		}
	}
	return true
}

// attach adds a group to its parent, dropping empty groups and
// flattening ones that do nothing.
func (c *conv) attach(out *Group, g *Group) {
	if len(g.Children) == 0 && !c.hasFilter(g) {
		delete(c.pending, g)
		return
	}
	if !c.finish(g) {
		return
	}
	out.Children = append(out.Children, g)
}

// group starts a group for a container or graphics element, with its
// transform, opacity, blending and effects.
func (c *conv) group(e *Element, s *cascade.Style) *Group {
	g := &Group{ID: e.ID(), Transform: c.transform(e, s), Opacity: 1}
	c.effects(g, e, s)
	return g
}

// effects sets a group's opacity, blending, isolation, clip path, mask
// and filters.
func (c *conv) effects(g *Group, e *Element, s *cascade.Style) {
	g.Opacity = unitValue(s, "opacity")
	if m, ok := blendModes[ident(s, "mix-blend-mode")]; ok {
		g.BlendMode = m
	}
	g.Isolate = ident(s, "isolation") == "isolate"
	c.clipMaskFilter(g, e, s)
}

var blendModes = map[string]gfx.BlendMode{
	"normal": gfx.SrcOver, "multiply": gfx.Multiply, "screen": gfx.Screen, "overlay": gfx.Overlay,
	"darken": gfx.Darken, "lighten": gfx.Lighten, "color-dodge": gfx.ColorDodge,
	"color-burn": gfx.ColorBurn, "hard-light": gfx.HardLight, "soft-light": gfx.SoftLight,
	"difference": gfx.Difference, "exclusion": gfx.Exclusion, "hue": gfx.Hue,
	"saturation": gfx.Saturation, "color": gfx.ColorMode, "luminosity": gfx.Luminosity,
	"plus-lighter": gfx.Plus,
}

// transform returns an element's transform: the CSS transform property
// when a style rule or the style attribute sets it, else the transform
// attribute, with transform-origin applied.
func (c *conv) transform(e *Element, s *cascade.Style) gfx.Affine {
	vp := c.viewport()
	return c.transformIn(e, s, gfx.Rect{W: vp.W, H: vp.H})
}

// transformIn is transform with the reference box given.
func (c *conv) transformIn(e *Element, s *cascade.Style, box gfx.Rect) gfx.Affine {
	m, ok := c.rawTransform(e, s, box)
	if !ok {
		return gfx.Identity
	}
	return c.aroundOrigin(m, s, box, false)
}

// rawTransform returns an element's transform without its origin.
// Percentages are of the reference box.
func (c *conv) rawTransform(e *Element, s *cascade.Style, box gfx.Rect) (gfx.Affine, bool) {
	t, ok := c.namedTransform(e, s, "transform", box)
	if !hasDeclared(s, "translate") && !hasDeclared(s, "rotate") && !hasDeclared(s, "scale") {
		return t, ok
	}
	m := inSpace(t)
	if n, good := cssScale(s.Value("scale")); good {
		m = m.then(n)
	}
	if n, good := cssRotate(s.Value("rotate")); good {
		m = m.then(n)
	}
	if n, good := cssTranslate(s.Value("translate"), c.lengthsIn(s, box)); good {
		m = m.then(n)
	}
	return m.flat(), true
}

// lengthsIn resolves lengths with percentages of the box.
func (c *conv) lengthsIn(s *cascade.Style, box gfx.Rect) func(css.Value, axis) (float64, bool) {
	return func(v css.Value, ax axis) (float64, bool) {
		if ax == axisY {
			return c.lengthIn(v, s, box.H)
		}
		return c.lengthIn(v, s, box.W)
	}
}

// namedTransform is rawTransform for an element with another name for its
// transform attribute: gradientTransform or patternTransform.
func (c *conv) namedTransform(e *Element, s *cascade.Style, attr string, box gfx.Rect) (gfx.Affine, bool) {
	if hasDeclared(s, "transform") {
		if !c.spendN(len(s.Value("transform")) / repeatValues) {
			return gfx.Identity, true
		}
		t, ok := cssTransform(s.Value("transform"), c.lengthsIn(s, box))
		if !ok {
			t = gfx.Identity
		}
		return t, true
	}
	v, ok := e.attr(attr)
	if !ok {
		return gfx.Identity, false
	}
	return ParseTransform(v)
}

// aroundOrigin applies m around the element's transform-origin, with
// percentages and keywords relative to ref. When def is set, an
// undeclared origin is the center of ref (CSS's initial value).
func (c *conv) aroundOrigin(m gfx.Affine, s *cascade.Style, ref gfx.Rect, def bool) gfx.Affine {
	ox, oy, ok := c.transformOrigin(s, ref)
	if !ok && def {
		ox, oy, ok = ref.X+ref.W/2, ref.Y+ref.H/2, true
	}
	if ok && (ox != 0 || oy != 0) {
		m = gfx.Translate(-ox, -oy).Then(m).Then(gfx.Translate(ox, oy))
	}
	return m
}

// transformOrigin resolves transform-origin in user units.
func (c *conv) transformOrigin(s *cascade.Style, vp gfx.Rect) (x, y float64, ok bool) {
	d := s.Declared("transform-origin")
	if d == nil {
		return 0, 0, false
	}
	var parts []css.Value
	for _, v := range s.Value("transform-origin") {
		if v.Type != css.Whitespace {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return 0, 0, false
	}
	kw := func(v css.Value, ax axis) (float64, bool) {
		if v.Type == css.Ident {
			size := vp.W
			if ax == axisY {
				size = vp.H
			}
			off := vp.X
			if ax == axisY {
				off = vp.Y
			}
			switch strings.ToLower(v.Value) {
			case "left", "top":
				return off, true
			case "center":
				return off + size/2, true
			case "right", "bottom":
				return off + size, true
			}
			return 0, false
		}
		if v.Type == css.Percentage {
			if ax == axisY {
				return vp.Y + v.Num/100*vp.H, true
			}
			return vp.X + v.Num/100*vp.W, true
		}
		return c.lengthOf(v, s, ax)
	}
	if len(parts) == 1 && parts[0].Type == css.Ident {
		switch strings.ToLower(parts[0].Value) {
		case "top", "bottom":
			y, _ = kw(parts[0], axisY)
			return vp.X + vp.W/2, y, true
		}
	}
	x, ok1 := kw(parts[0], axisX)
	y = vp.Y + vp.H/2
	ok2 := true
	if len(parts) > 1 {
		y, ok2 = kw(parts[1], axisY)
	}
	if len(parts) >= 2 && parts[0].Type == css.Ident && (strings.EqualFold(parts[0].Value, "top") || strings.EqualFold(parts[0].Value, "bottom")) {
		y, ok1 = kw(parts[0], axisY)
		x, ok2 = kw(parts[1], axisX)
	}
	return x, y, ok1 && ok2
}

// shape resolves a basic shape or path.
func (c *conv) shape(e *Element, s *cascade.Style, out *Group) {
	p := c.shapePath(e, s)
	if p == nil || p.Empty() {
		return
	}
	path := &Path{ID: e.ID(), Data: p}
	visible := ident(s, "visibility")
	if visible != "hidden" && visible != "collapse" {
		c.paint(path, e, s)
	}
	g := c.group(e, s)
	c.markers(e, s, path)
	// A shape that paints nothing still counts toward its ancestors'
	// bounding boxes.
	g.Children = append(g.Children, path)
	if len(g.Children) == 0 {
		delete(c.pending, g)
		return
	}
	if !c.finish(g) {
		return
	}
	if !g.needsLayer() && g.Transform == gfx.Identity {
		out.Children = append(out.Children, g.Children...)
		return
	}
	out.Children = append(out.Children, g)
}

// shapePath builds the outline of a shape element.
func (c *conv) shapePath(e *Element, s *cascade.Style) *gfx.Path {
	switch e.Name {
	case "path":
		p, _ := ParsePathData(c.pathData(e, s))
		return p
	case "rect":
		x := c.geom(e, s, "x", axisX, 0)
		y := c.geom(e, s, "y", axisY, 0)
		w := c.geom(e, s, "width", axisX, 0)
		h := c.geom(e, s, "height", axisY, 0)
		if w <= 0 || h <= 0 {
			return nil
		}
		rxv, ryv := c.radii(e, s)
		rxv = math.Min(rxv, w/2)
		ryv = math.Min(ryv, h/2)
		p := gfx.NewPath()
		if rxv <= 0 || ryv <= 0 {
			return p.Rect(gfx.Rect{X: x, Y: y, W: w, H: h})
		}
		const k = 0.5522847498307936
		p.MoveTo(x+rxv, y)
		p.LineTo(x+w-rxv, y)
		p.CubicTo(x+w-rxv+k*rxv, y, x+w, y+ryv-k*ryv, x+w, y+ryv)
		p.LineTo(x+w, y+h-ryv)
		p.CubicTo(x+w, y+h-ryv+k*ryv, x+w-rxv+k*rxv, y+h, x+w-rxv, y+h)
		p.LineTo(x+rxv, y+h)
		p.CubicTo(x+rxv-k*rxv, y+h, x, y+h-ryv+k*ryv, x, y+h-ryv)
		p.LineTo(x, y+ryv)
		p.CubicTo(x, y+ryv-k*ryv, x+rxv-k*rxv, y, x+rxv, y)
		return p.Close()
	case "circle":
		cx := c.geom(e, s, "cx", axisX, 0)
		cy := c.geom(e, s, "cy", axisY, 0)
		r := c.geom(e, s, "r", axisOther, 0)
		if r <= 0 {
			return nil
		}
		return ellipsePath(cx, cy, r, r)
	case "ellipse":
		cx := c.geom(e, s, "cx", axisX, 0)
		cy := c.geom(e, s, "cy", axisY, 0)
		rxv, ryv := c.radii(e, s)
		if rxv <= 0 || ryv <= 0 {
			return nil
		}
		return ellipsePath(cx, cy, rxv, ryv)
	case "line":
		p := gfx.NewPath()
		p.MoveTo(c.length(e, "x1", s, axisX, 0), c.length(e, "y1", s, axisY, 0))
		p.LineTo(c.length(e, "x2", s, axisX, 0), c.length(e, "y2", s, axisY, 0))
		return p
	case "polyline", "polygon":
		v, _ := e.attr("points")
		nums, _ := parseNumbers(v)
		if len(nums) < 4 {
			return nil
		}
		p := gfx.NewPath()
		for i := 0; i+1 < len(nums); i += 2 {
			if i == 0 {
				p.MoveTo(nums[0], nums[1])
			} else {
				p.LineTo(nums[i], nums[i+1])
			}
		}
		if e.Name == "polygon" {
			p.Close()
		}
		return p
	}
	return nil
}

// ellipsePath is an ellipse made of four cubics, starting at the
// rightmost point and running clockwise in a y-down space, as SVG
// specifies for stroke dashing.
func ellipsePath(cx, cy, rx, ry float64) *gfx.Path {
	const k = 0.5522847498307936
	p := gfx.NewPath()
	p.MoveTo(cx+rx, cy)
	p.CubicTo(cx+rx, cy+k*ry, cx+k*rx, cy+ry, cx, cy+ry)
	p.CubicTo(cx-k*rx, cy+ry, cx-rx, cy+k*ry, cx-rx, cy)
	p.CubicTo(cx-rx, cy-k*ry, cx-k*rx, cy-ry, cx, cy-ry)
	p.CubicTo(cx+k*rx, cy-ry, cx+rx, cy-k*ry, cx+rx, cy)
	return p.Close()
}

// parseViewBox reads a viewBox attribute.
func parseViewBox(e *Element) (gfx.Rect, bool) {
	v, ok := e.attr("viewBox")
	if !ok {
		return gfx.Rect{}, false
	}
	n, ok := parseNumbers(v)
	if !ok || len(n) != 4 || n[2] <= 0 || n[3] <= 0 {
		return gfx.Rect{}, false
	}
	return gfx.Rect{X: n[0], Y: n[1], W: n[2], H: n[3]}, true
}

// viewBoxDisables reports a viewBox without a width or height, which
// keeps the element from being drawn. One that is negative is an error, as
// if there were none.
func viewBoxDisables(e *Element) bool {
	v, ok := e.attr("viewBox")
	if !ok {
		return false
	}
	n, ok := parseNumbers(v)
	return ok && len(n) == 4 && n[2] >= 0 && n[3] >= 0 && (n[2] == 0 || n[3] == 0)
}

// aspect is a parsed preserveAspectRatio.
type aspect struct {
	alignX, alignY float64 // 0, 0.5 or 1; -1 for none
	slice          bool
}

func parseAspect(e *Element) aspect {
	a := aspect{alignX: 0.5, alignY: 0.5}
	v, ok := e.attr("preserveAspectRatio")
	if !ok {
		return a
	}
	f := strings.Fields(v)
	if len(f) > 0 && f[0] == "defer" {
		f = f[1:]
	}
	if len(f) == 0 || len(f) > 2 {
		return a
	}
	if f[0] == "none" {
		a.alignX, a.alignY = -1, -1
	} else if len(f[0]) == 8 && f[0][0] == 'x' && f[0][4] == 'Y' {
		pos := map[string]float64{"Min": 0, "Mid": 0.5, "Max": 1}
		x, ok1 := pos[f[0][1:4]]
		y, ok2 := pos[f[0][5:8]]
		if !ok1 || !ok2 {
			return aspect{alignX: 0.5, alignY: 0.5}
		}
		a.alignX, a.alignY = x, y
	} else {
		return a
	}
	if len(f) == 2 {
		switch f[1] {
		case "slice":
			a.slice = true
		case "meet":
		default:
			return aspect{alignX: 0.5, alignY: 0.5}
		}
	}
	return a
}

// viewBoxTransform maps a viewBox into a w by h viewport.
func viewBoxTransform(vb gfx.Rect, a aspect, w, h float64) gfx.Affine {
	sx, sy := w/vb.W, h/vb.H
	if a.alignX < 0 {
		return gfx.Translate(-vb.X, -vb.Y).Then(gfx.Scale(sx, sy))
	}
	s := math.Min(sx, sy)
	if a.slice {
		s = math.Max(sx, sy)
	}
	tx := -vb.X*s + (w-vb.W*s)*a.alignX
	ty := -vb.Y*s + (h-vb.H*s)*a.alignY
	return gfx.Affine{A: s, D: s, E: tx, F: ty}
}

// nestedSVG resolves an inner <svg>: a new viewport, clipped unless
// overflow is visible.
func (c *conv) nestedSVG(e *Element, s *cascade.Style, out *Group) {
	x := c.geom(e, s, "x", axisX, 0)
	y := c.geom(e, s, "y", axisY, 0)
	w := c.geom(e, s, "width", axisX, c.viewport().W)
	h := c.geom(e, s, "height", axisY, c.viewport().H)
	if w <= 0 || h <= 0 {
		return
	}
	c.viewportGroup(e, s, out, x, y, w, h, nil)
}

// viewportGroup resolves the children of an element that establishes a
// viewport (svg, or a symbol through use) at x, y, w, h.
func (c *conv) viewportGroup(e *Element, s *cascade.Style, out *Group, x, y, w, h float64, extra *gfx.Affine) {
	outer := c.group(e, s)
	if extra != nil {
		outer.Transform = outer.Transform.Then(*extra)
	}
	ov := ident(s, "overflow-x")
	if ov != "visible" && ov != "auto" {
		clip := &ClipPath{Transform: gfx.Identity, Root: &Group{Transform: gfx.Identity, Opacity: 1}}
		clip.Root.Children = []Node{&Path{Data: gfx.NewPath().Rect(gfx.Rect{X: x, Y: y, W: w, H: h}), Fill: &Fill{Paint: Color{gfx.RGB(0, 0, 0)}, Opacity: 1}}}
		if outer.ClipPath != nil {
			// Keep the element's own clip-path outside the viewport clip.
			wrap := &Group{Transform: gfx.Identity, Opacity: 1, ClipPath: clip}
			outer.Children = append(outer.Children, wrap)
			c.viewportContent(e, s, wrap, x, y, w, h)
			c.attach(out, outer)
			return
		}
		outer.ClipPath = clip
	}
	c.viewportContent(e, s, outer, x, y, w, h)
	c.attach(out, outer)
}

func (c *conv) viewportContent(e *Element, s *cascade.Style, g *Group, x, y, w, h float64) {
	if viewBoxDisables(e) {
		return
	}
	inner := &Group{Transform: gfx.Translate(x, y), Opacity: 1}
	vp := gfx.Rect{W: w, H: h}
	if vb, ok := parseViewBox(e); ok {
		inner.Transform = viewBoxTransform(vb, parseAspect(e), w, h).Then(gfx.Translate(x, y))
		vp = vb
	}
	c.vp = append(c.vp, vp)
	c.children(e, s, inner)
	c.vp = c.vp[:len(c.vp)-1]
	c.attach(g, inner)
}

// use instantiates the element a <use> references.
func (c *conv) use(e *Element, s *cascade.Style, out *Group) {
	href, _ := e.href()
	ref := c.lookup(href)
	if ref == nil || c.active[ref] || ref == e || c.isAncestor(ref, e) {
		return
	}
	c.active[e] = true
	c.active[ref] = true
	defer func() { delete(c.active, ref); delete(c.active, e) }()
	x := c.geom(e, s, "x", axisX, 0)
	y := c.geom(e, s, "y", axisY, 0)
	g := c.group(e, s)
	g.Transform = gfx.Translate(x, y).Then(g.Transform)
	c.pending[g] = c.pending[g].after(gfx.Translate(x, y))
	build := func(g *Group) {
		switch {
		case ref.is("symbol"):
			c.spendRepeat(ref)
			rs := c.st.style(ref, s)
			if hiddenSymbol(rs) {
				return
			}
			w := c.length(e, "width", s, axisX, 0)
			h := c.length(e, "height", s, axisY, 0)
			if _, ok := e.attr("width"); !ok {
				w = c.length(ref, "width", rs, axisX, c.viewport().W)
			}
			if _, ok := e.attr("height"); !ok {
				h = c.length(ref, "height", rs, axisY, c.viewport().H)
			}
			if w <= 0 || h <= 0 {
				return
			}
			sx := c.length(ref, "x", rs, axisX, 0)
			sy := c.length(ref, "y", rs, axisY, 0)
			// SVG 2 lets symbol have a transform; like resvg and SVG 1.1,
			// it is ignored.
			c.symbol(ref, rs, g, sx, sy, w, h, gfx.Identity)
		case ref.is("svg"):
			// A referenced svg takes the use's width and height.
			c.spendRepeat(ref)
			rs := c.st.style(ref, s)
			if ident(rs, "display") == "none" {
				return
			}
			w := c.geom(ref, rs, "width", axisX, c.viewport().W)
			h := c.geom(ref, rs, "height", axisY, c.viewport().H)
			if v, ok := e.attr("width"); ok {
				if f, ok := c.attrLength(v, s, axisX); ok {
					w = f
				}
			}
			if v, ok := e.attr("height"); ok {
				if f, ok := c.attrLength(v, s, axisY); ok {
					h = f
				}
			}
			if w <= 0 || h <= 0 {
				return
			}
			rx := c.geom(ref, rs, "x", axisX, 0)
			ry := c.geom(ref, rs, "y", axisY, 0)
			c.viewportGroup(ref, rs, g, rx, ry, w, h, nil)
		default:
			c.element(ref, s, g)
		}
	}
	// The use element is the context element for context-fill and
	// context-stroke in its content. Their paint servers need its bounding
	// box, which is only known once the content is built.
	content := &Group{Transform: gfx.Identity, Opacity: 1}
	ctx := &paintContext{path: &Path{}, s: s}
	c.inContext(ctx, func() *Group {
		build(content)
		return content
	}, func(*Group) {
		ctx.path.Data = gfx.NewPath().Rect(groupBounds(content))
		c.paint(ctx.path, e, s)
	})
	g.Children = append(g.Children, content.Children...)
	c.attach(out, g)
}

// hiddenSymbol reports whether the document gives a symbol display: none.
// The user agent style sheet does so for all of them, but not where use
// draws one.
func hiddenSymbol(s *cascade.Style) bool {
	for _, d := range s.Declarations("display") {
		if d.Origin != cascade.UserAgent {
			v := css.TrimWhitespace(d.Value)
			return len(v) == 1 && v[0].Type == css.Ident && strings.EqualFold(v[0].Value, "none")
		}
	}
	return false
}

// symbol resolves a symbol instantiated by use.
func (c *conv) symbol(ref *Element, rs *cascade.Style, out *Group, x, y, w, h float64, t gfx.Affine) {
	g := &Group{ID: ref.ID(), Transform: t, Opacity: 1}
	c.effects(g, ref, rs)
	ov := ident(rs, "overflow-x")
	if ov != "visible" && ov != "auto" {
		g.ClipPath = &ClipPath{Transform: gfx.Identity, Root: &Group{Transform: gfx.Identity, Opacity: 1, Children: []Node{
			&Path{Data: gfx.NewPath().Rect(gfx.Rect{X: x, Y: y, W: w, H: h}), Fill: &Fill{Paint: Color{gfx.RGB(0, 0, 0)}, Opacity: 1}},
		}}}
	}
	c.viewportContent(ref, rs, g, x, y, w, h)
	c.attach(out, g)
}

// lookup finds the element an IRI (#id) or url(#id) references.
func (c *conv) lookup(href string) *Element {
	href = strings.TrimSpace(href)
	if i := strings.IndexByte(href, '#'); i >= 0 {
		href = href[i+1:]
	} else {
		return nil
	}
	if e, ok := c.ids[href]; ok {
		return e
	}
	if strings.IndexByte(href, '%') >= 0 {
		return c.ids[string(url.PercentDecode(href))]
	}
	return nil
}

// isAncestor reports whether a is an ancestor of e.
func isAncestor(a, e *Element) bool {
	for p := e.parent; p != nil; p = p.parent {
		if p == a {
			return true
		}
	}
	return false
}

// isAncestor is the package function in constant time: the document's
// elements are numbered in order once, on the first call.
func (c *conv) isAncestor(a, e *Element) bool {
	if c.order == nil {
		c.order = map[*Element][2]int32{}
		n := int32(0)
		type frame struct {
			e, next *Element // next is the child to go on with
		}
		stack := []frame{{c.root, childFrom(c.root.first)}}
		c.order[c.root] = [2]int32{n, 0}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if ch := f.next; ch != nil {
				f.next = ch.nextElement()
				n++
				c.order[ch] = [2]int32{n, 0}
				stack = append(stack, frame{ch, childFrom(ch.first)})
				continue
			}
			o := c.order[f.e]
			o[1] = n
			c.order[f.e] = o
			stack = stack[:len(stack)-1]
		}
	}
	oa, ok1 := c.order[a]
	oe, ok2 := c.order[e]
	if !ok1 || !ok2 {
		return isAncestor(a, e)
	}
	return a != e && oa[0] < oe[0] && oe[0] <= oa[1]
}
