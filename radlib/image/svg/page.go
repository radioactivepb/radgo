package svg

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
	"git.radon.win/radon/radgo/radlib/web/css/property"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
)

// inPage has the root inherit from opts.Parent and the rules match as in its
// page. It reports whether the page has a window, which vw, vh and media
// queries are then about.
func (st *styler) inPage(opts *Options) (window bool) {
	cas := opts.Parent.Cascade()
	st.around = opts.around
	if st.around == nil {
		st.around = &surroundings{parent: opts.Parent.Element()}
	}
	st.c.Context = cas.Context
	if in := st.around; in.svg != nil {
		doc := selector.HTMLContext(in.svg)
		st.c.Context.HTML, st.c.Context.Quirks = doc.HTML, doc.Quirks
	}
	if ask := cas.Context.PseudoClass; ask != nil {
		st.c.Context.PseudoClass = func(e selector.Element, s *selector.Simple) (match, known bool) {
			if e = st.around.original(e); e == nil {
				return false, false
			}
			return ask(e, s)
		}
	}
	env := opts.Env
	if env == nil {
		if env = cas.Env(); env != nil && env.Width > 0 && env.Height > 0 {
			st.c.SetEnv(env)
		}
	}
	if env != nil && env.Width > 0 && env.Height > 0 {
		st.view, window = gfx.Rect{W: env.Width, H: env.Height}, true
	}
	st.page = st.pageStyle(opts.Parent)
	return window
}

// pageStyle returns a style of st's cascade with what an inline SVG inherits
// from the element around it, whose style is s. What the page's elements
// declare is computed again, since its cascade may leave values such as 2em
// as they are.
func (st *styler) pageStyle(s *cascade.Style) *cascade.Style {
	var chain []*cascade.Style
	for p := s; p != nil; p = p.Parent() {
		chain = append(chain, p)
	}
	var own *cascade.Style
	var custom []string
	for i, p := range slices.Backward(chain) {
		var o cascade.Options
		o.Parent = own
		// A declaration with var() is as written, which can be a shorthand:
		// it comes first, for others to override it.
		var plain, whole []css.Declaration
		for _, name := range p.Names() {
			if prop := st.c.Registry().Lookup(name); prop == nil || !prop.Inherited {
				continue
			}
			d := p.Declared(name)
			switch {
			case d == nil:
			case d.Decl != nil && property.HasVar(d.Value):
				whole = append(whole, css.Declaration{Name: d.Decl.Name, Value: d.Value})
			default:
				plain = append(plain, css.Declaration{Name: name, Value: d.Value})
			}
		}
		o.Inline = append(whole, plain...)
		names := p.CustomNames()
		for _, name := range names {
			if v, ok := p.Custom(name); ok {
				o.Inline = append(o.Inline, css.Declaration{Name: name, Value: v})
			}
		}
		for _, name := range custom {
			if !slices.Contains(names, name) { // it isn't inherited
				o.Inline = append(o.Inline, css.Declaration{Name: name, Value: css.ParseComponentValues("initial")})
			}
		}
		own, custom = st.c.Style(nil, o), names
		if i == len(chain)-1 {
			st.rem = numPx(own.Value("font-size"), 16)
		}
	}
	return own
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

// A pageElement is an element of the page around an inline SVG. From it, the
// SVG is reached as a scopedElement, so that both ways lead to the same.
type pageElement struct {
	selector.Element
	in *surroundings
}

func (in *surroundings) wrap(e selector.Element) selector.Element {
	if e == nil {
		return nil
	}
	if h, ok := e.(selector.HTMLElement); ok && h.Node == in.svg {
		return scopedElement{in.root, in.root, in}
	}
	return pageElement{e, in}
}

func (p pageElement) Parent() selector.Element      { return p.in.wrap(p.Element.Parent()) }
func (p pageElement) FirstChild() selector.Element  { return p.in.wrap(p.Element.FirstChild()) }
func (p pageElement) PrevSibling() selector.Element { return p.in.wrap(p.Element.PrevSibling()) }
func (p pageElement) NextSibling() selector.Element { return p.in.wrap(p.Element.NextSibling()) }

// original returns the page's own element for e, or nil if it has none.
func (in *surroundings) original(e selector.Element) selector.Element {
	switch e := e.(type) {
	case pageElement:
		return e.Element
	case scopedElement:
		if n := in.nodes[e.e]; n != nil && e.around != nil {
			return selector.HTML(n)
		}
		return nil
	case *Element:
		return nil
	}
	return e
}
