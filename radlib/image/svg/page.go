package svg

import (
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/cascaded"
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
	cascaded.Adopt(st.c, cas)
	n := st.around.svg
	if e, ok := st.around.parent.(selector.HTMLElement); ok && n == nil {
		n = e.Node
	}
	if n != nil {
		doc := selector.HTMLContext(n)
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
		} else if env != nil {
			st.pageEnv = env
			st.c.SetEnv(st.screen(st.view.W, st.view.H)) // for what is inherited
		}
	}
	if env != nil && env.Width > 0 && env.Height > 0 {
		st.view, window = gfx.Rect{W: env.Width, H: env.Height}, true
	}
	st.page = st.pageStyle(opts.Parent)
	return window
}

// pageStyle returns a style of st's cascade with what an inline SVG inherits
// from the element around it, whose style is s. It has a style for each of
// the elements around the SVG, since the page's cascade may leave values such
// as 2em as they are, which depend on the element that they are said of.
func (st *styler) pageStyle(s *cascade.Style) *cascade.Style {
	var chain []*cascade.Style
	for p := s; p != nil; p = p.Parent() {
		chain = append(chain, p)
	}
	reg, cas := st.c.Registry(), s.Cascade()
	var own *cascade.Style
	for i, p := range slices.Backward(chain) {
		o := cascade.Options{Parent: own}
		names := p.Names()
		if own == nil && (cas.Compute != nil || cas.Registry() != property.Standard()) {
			// The page may have initial values of its own, such as the size of
			// the user's font.
			names = append(names, reg.Names()...)
		}
		for _, name := range names {
			if strings.HasPrefix(name, "--") {
				v, ok := p.Custom(name)
				if !ok {
					v = css.ParseComponentValues("initial")
				}
				o.Inline = append(o.Inline, css.Declaration{Name: name, Value: v})
				continue
			}
			if prop := reg.Lookup(name); prop == nil || !prop.Inherited || prop.IsShorthand() {
				continue
			}
			if v, ok := cascaded.Own(p, name); ok {
				o.Inline = append(o.Inline, css.Declaration{Name: name, Value: v})
			}
		}
		own = st.c.Style(nil, o)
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

// MatchPseudoClass implements selector.StateMatcher: the page's element knows
// whether it is a link, checked or disabled.
func (p pageElement) MatchPseudoClass(s *selector.Simple, ctx *selector.Context) (match, known bool) {
	if m, ok := p.Element.(selector.StateMatcher); ok {
		return m.MatchPseudoClass(s, ctx)
	}
	return false, false
}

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
