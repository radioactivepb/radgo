package svg

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"image"
	_ "image/gif" // <image> formats
	_ "image/jpeg"
	_ "image/png"
	"io"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	_ "git.radon.win/radon/radgo/radlib/image/webp"
	"git.radon.win/radon/radgo/radlib/net/dataurl"
	"git.radon.win/radon/radgo/radlib/net/url"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Limits on what an <image> may reference.
const (
	maxImagePixels = 1 << 26 // a decoded raster image, 256 MB as RGBA
	maxImageBytes  = 64 << 20
	maxImageDepth  = 8 // SVG images inside SVG images
)

// imageBudget is what all the <image> content of a document, nested
// SVG images included, may still take: maxImagePixels decoded pixels
// and maxImageBytes of image data (after gzip) in total, so that many
// small, highly compressed images cannot each take the per-image limit
// (#389).
type imageBudget struct {
	pixels, bytes int64
}

// spend takes n from *left, reporting false (and taking nothing) when
// it would go below zero.
func spend(left *int64, n int64) bool {
	if n > *left {
		return false
	}
	*left -= n
	return true
}

// nesting is the state an SVG <image>'s document shares with the
// documents that reference it.
type nesting struct {
	budget *int
	img    *imageBudget
	chars  *int       // text characters left
	tc     *textCache // fonts, outlines and text path limits, shared
	depth  int        // how many SVG images enclose this one
	w, h   float64    // the size of a document that has none
}

// loaded is a resolved <image> reference.
type loaded struct {
	raster image.Image
	svg    *Document
	// cost is what drawing svg again takes from the node budget.
	cost int

	// data is the source of an SVG image, whose tree is made for each
	// view of it. free means that it has no size of its own.
	data        []byte
	free, shown bool
}

// treeCost counts the nodes a rendering of g goes through, with nested
// SVG images each time they are drawn, and one more for every 64
// segments or dashes of a path, a clip path drawn on the canvas included.
func treeCost(g *Group) int {
	n := 1
	if g.ClipPath != nil && simpleClip(g.ClipPath) {
		n += int(measure(g.ClipPath.Root.Children[0].(*Path).Data).segs) / 64
	}
	for _, ch := range g.Children {
		switch ch := ch.(type) {
		case *Group:
			n += treeCost(ch)
		case *Path:
			s := measure(ch.Data)
			n += 1 + int(s.segs)/64
			if ch.Stroke != nil {
				n += int(s.dashes(ch.Stroke)) / 64
			}
			if ch.Markers != nil {
				n += treeCost(ch.Markers)
			}
		case *Glyph:
			n++
		case *Image:
			n++
			if ch.src != nil {
				n += ch.src.cost
			}
		}
		if n > maxTreeCost {
			return maxTreeCost
		}
	}
	return n
}

// maxTreeCost keeps sums of costs far from overflowing.
const maxTreeCost = 1 << 28

// image resolves an <image> element.
func (c *conv) image(e *Element, s *cascade.Style, out *Group) {
	if v := ident(s, "visibility"); v == "hidden" || v == "collapse" {
		return
	}
	href, ok := e.href()
	if !ok {
		return
	}
	w, wOK := c.geomLength(e, s, "width", axisX)
	h, hOK := c.geomLength(e, s, "height", axisY)
	// An SVG image without a size of its own takes that of the element,
	// and the size that CSS has for such cases where there is none.
	freeW, freeH := 300.0, 150.0
	if wOK {
		freeW = w
	}
	if hOK {
		freeH = h
	}
	src := c.loadImage(strings.TrimSpace(href), freeW, freeH)
	if src == nil {
		return
	}
	if src.free {
		w, h, wOK, hOK = freeW, freeH, true, true
	}
	var iw, ih float64
	if src.svg != nil {
		iw, ih = src.svg.Width, src.svg.Height
	} else {
		b := src.raster.Bounds()
		iw, ih = float64(b.Dx()), float64(b.Dy())
	}
	if iw <= 0 || ih <= 0 {
		return
	}
	x := c.geom(e, s, "x", axisX, 0)
	y := c.geom(e, s, "y", axisY, 0)
	switch {
	case !wOK && !hOK:
		w, h = iw, ih
	case !wOK:
		w = h * iw / ih
	case !hOK:
		h = w * ih / iw
	}
	if w <= 0 || h <= 0 {
		return
	}
	box := gfx.Rect{X: x, Y: y, W: w, H: h}
	par := parseAspect(e)
	m := viewBoxTransform(gfx.Rect{W: iw, H: ih}, par, w, h)
	im := &Image{
		ID:   e.ID(),
		Box:  box,
		View: gfx.Rect{X: x + m.E, Y: y + m.F, W: iw * m.A, H: ih * m.D},
		SVG:  src.svg, Raster: src.raster,
		src: src,
	}
	if par.slice {
		im.Clip = box
	}
	if src.raster != nil {
		switch strings.ToLower(ident(s, "image-rendering")) {
		case "pixelated", "crisp-edges", "optimizespeed":
			im.Pixelated = true
		}
	}
	g := c.group(e, s)
	g.Children = append(g.Children, im)
	if !c.finish(g) {
		return
	}
	if !g.needsLayer() && g.Transform == gfx.Identity {
		out.Children = append(out.Children, im)
		return
	}
	out.Children = append(out.Children, g)
}

// resolveURL resolves a reference against the document's address.
func (c *conv) resolveURL(ref string) string { return c.opts.resolveURL(ref) }

func (o *Options) resolveURL(ref string) string {
	if o.BaseURL == "" {
		return ref
	}
	base, err := url.Parse(o.BaseURL)
	if err != nil {
		return ref
	}
	u, err := url.ParseRef(ref, base)
	if err != nil {
		return ref
	}
	return u.StringNoFragment()
}

// loadImage fetches and decodes an image, caching it by URL. An SVG image
// without a size of its own is made w by h. It returns nil for anything
// that fails to load or decode.
func (c *conv) loadImage(ref string, w, h float64) *loaded {
	ref, view, _ := strings.Cut(ref, "#")
	u := c.resolveURL(ref)
	im, ok := c.images[u]
	if !ok {
		if c.images == nil {
			c.images = map[string]*loaded{}
		}
		c.images[u] = nil // a reference to itself while loading fails
		im = c.decodeImage(u)
		c.images[u] = im
	}
	if im == nil || im.raster != nil {
		return im
	}
	k := svgView{u: u, view: view}
	if im.free {
		k.w, k.h = w, h
	}
	if v, ok := c.views[k]; ok {
		// The tree is shared, but drawn again.
		if v != nil && !c.spendN(v.cost) {
			return nil
		}
		return v
	}
	if c.views == nil {
		c.views = map[svgView]*loaded{}
	}
	c.views[k] = nil
	// The first reading was paid for when the image was loaded.
	if im.shown && !spend(&c.img.bytes, int64(len(im.data))) {
		return nil
	}
	im.shown = true
	v := c.svgImage(im, k)
	c.views[k] = v
	return v
}

// An svgView is one way to show an SVG image: the part that the fragment
// of its address names, and the size for a document without one.
type svgView struct {
	u, view string
	w, h    float64
}

var errNoLoad = errors.New("svg: no Load function")

// fetch gets a resource: from Load, or out of a data: URL, which says what
// type it has.
func (o *Options) fetch(u string) (data []byte, mime string, err error) {
	if strings.HasPrefix(strings.ToLower(u), "data:") {
		d, err := dataurl.Parse(u)
		if err != nil {
			return nil, "", err
		}
		return d.Body, d.MIMEType.Essence(), nil
	}
	if o.Load == nil {
		return nil, "", errNoLoad
	}
	data, err = o.Load(u)
	return data, "", err
}

func (c *conv) decodeImage(u string) *loaded {
	data, mime, err := c.opts.fetch(u)
	if err != nil {
		return nil
	}
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		// svgz
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		// Read at most what is left of the budget, plus one byte to
		// tell a document that would go over it.
		data, err = io.ReadAll(io.LimitReader(zr, c.img.bytes+1))
		if err != nil || !spend(&c.img.bytes, int64(len(data))) {
			return nil
		}
		return svgSource(data)
	}
	if !spend(&c.img.bytes, int64(len(data))) {
		return nil
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || !spend(&c.img.pixels, int64(cfg.Width)*int64(cfg.Height)) {
			return nil
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		return &loaded{raster: img}
	}
	if mime == "image/svg+xml" || looksLikeSVG(data) {
		return svgSource(data)
	}
	return nil
}

// looksLikeSVG sniffs an SVG document with no MIME type.
func looksLikeSVG(data []byte) bool {
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	return bytes.Contains(head, []byte("<svg"))
}

// svgSource reads what has to be known about an SVG image before it is
// drawn.
func svgSource(data []byte) *loaded {
	root, err := parseXML(bytes.NewReader(data))
	if err != nil || !root.is("svg") {
		return nil
	}
	free := false
	if _, ok := root.attr("viewBox"); !ok {
		for _, name := range []string{"width", "height"} {
			if v, ok := root.attr(name); !ok || strings.HasSuffix(strings.TrimSpace(v), "%") {
				free = true
			}
		}
	}
	return &loaded{data: data, free: free}
}

// svgImage resolves an SVG document used as an image. Like a browser's
// SVG-in-<img>, it gets no style sheets from the referencing document
// and loads nothing but data: URLs, which also keeps a document from
// showing itself.
func (c *conv) svgImage(im *loaded, k svgView) *loaded {
	n := c.opts.nest
	if n == nil {
		n = &nesting{budget: c.budget, img: c.img, chars: c.textChars, tc: c.textCache()}
	}
	if n.depth >= maxImageDepth {
		return nil
	}
	w, h := k.w, k.h
	if !(w > 0) || !(h > 0) {
		w, h = 100, 100
	}
	sub := &Options{
		BaseURL:   k.u,
		Languages: c.opts.Languages,
		Fonts:     c.opts.Fonts,
		nest:      &nesting{budget: n.budget, img: n.img, chars: n.chars, tc: n.tc, depth: n.depth + 1, w: w, h: h},
	}
	if strings.HasPrefix(strings.ToLower(k.u), "data:") {
		sub.BaseURL = ""
	}
	root, err := parseXML(bytes.NewReader(im.data))
	if err != nil {
		return nil
	}
	if k.view != "" {
		setView(root, k.view)
	}
	doc, err := Build(root, sub)
	if err != nil {
		return nil
	}
	return &loaded{svg: doc, cost: treeCost(doc.Root), free: im.free}
}

// setView shows the part of a document that the fragment of its address
// names: a <view> element, or svgView(viewBox(...)).
func setView(root *Element, view string) {
	view = string(url.PercentDecode(view))
	set := func(name, value string) {
		for i, a := range root.Attr {
			if a.Name.Space == "" && a.Name.Local == name {
				root.Attr = slices.Delete(root.Attr, i, i+1)
				break
			}
		}
		root.Attr = append(root.Attr, xml.Attr{Name: xml.Name{Local: name}, Value: value})
	}
	attrs := []string{"viewBox", "preserveAspectRatio"}
	if list, ok := strings.CutPrefix(view, "svgView("); ok {
		for _, part := range strings.Split(strings.TrimSuffix(list, ")"), ";") {
			name, value, _ := strings.Cut(strings.TrimSpace(part), "(")
			if slices.Contains(attrs, name) {
				set(name, strings.TrimSuffix(value, ")"))
			}
		}
		return
	}
	var find func(e *Element) *Element
	find = func(e *Element) *Element {
		if e.ID() == view {
			return e
		}
		for _, ch := range e.Children {
			if f := find(ch); f != nil {
				return f
			}
		}
		return nil
	}
	if v := find(root); v.is("view") {
		for _, name := range attrs {
			if value, ok := v.attr(name); ok {
				set(name, value)
			}
		}
	}
}
