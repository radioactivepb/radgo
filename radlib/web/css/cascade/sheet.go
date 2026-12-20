package cascade

import (
	"context"
	"net/url"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/property"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
)

// Origin is the cascade origin of a style sheet: who wrote it.
type Origin uint8

// The cascade origins, from lowest to highest precedence for normal
// declarations (important declarations rank in the reverse order).
const (
	UserAgent Origin = iota // the browser's default styles
	User                    // the user's own style sheets
	Author                  // the document's style sheets and style attributes
)

// String returns "user-agent", "user" or "author".
func (o Origin) String() string {
	switch o {
	case UserAgent:
		return "user-agent"
	case User:
		return "user"
	case Author:
		return "author"
	}
	return "origin(" + itoa(int(o)) + ")"
}

// A Sheet is a style sheet taking part in a [Cascade].
//
// The fields are read when the sheet is added; after changing them,
// call [Cascade.Update].
type Sheet struct {
	// Origin is the sheet's cascade origin.
	Origin Origin
	// Rules are the sheet's parsed rules.
	Rules []*css.Rule
	// Media restricts the whole sheet, as the media attribute of
	// <link> or <style> does. Empty means all media.
	Media media.List
	// URL is the sheet's address, the base for @import URLs. It may be
	// empty.
	URL string
	// Disabled sheets take no part in the cascade.
	Disabled bool
	// Hints makes the sheet's declarations presentational hints, like
	// [Options.Hints]: author-level declarations with zero specificity
	// that lose to every other author rule. Origin is then ignored. It
	// suits hints that CSS selectors can express, such as the HTML
	// Standard's ([UserAgentSheets]).
	Hints bool
}

// NewSheet parses src as a style sheet of the given origin.
func NewSheet(src string, origin Origin) *Sheet {
	return &Sheet{Origin: origin, Rules: css.ParseStylesheet(src)}
}

// A Loader fetches the style sheet that an @import rule names. url is
// already resolved against the importing sheet's URL. The returned
// sheet's Rules are used; its Origin and Media are ignored, since an
// imported sheet takes the importing sheet's origin and the @import
// rule's media. Return an error to skip the import.
type Loader func(url string) (*Sheet, error)

// A LoaderContext is a [Loader] that can be cancelled: it fetches the
// style sheet that an @import rule (or, for [DocumentSheetsContext], a
// <link rel=stylesheet>) names, and should return promptly with an
// error once ctx is done. The url and the returned sheet are treated
// as for Loader.
type LoaderContext func(ctx context.Context, url string) (*Sheet, error)

// maxImportDepth bounds chains of @import.
const maxImportDepth = 16

// DefaultMaxImports is the limit on @import rules loaded for one added
// sheet when Cascade.MaxImports is zero.
const DefaultMaxImports = 1000

// nodeKind tells compiled rules apart.
type nodeKind uint8

const (
	nStyle    nodeKind = iota // a style rule's own declarations
	nGroup                    // @media, @supports, @layer {}, @import: children apply when the condition holds
	nLayerDef                 // @layer a, b; statement
	nAt                       // any other at-rule, kept for AtRules
	nProperty                 // @property
)

// node is a compiled rule. Compiling resolves everything that does not
// depend on the environment: selectors (with nesting), declaration
// validity and shorthand expansion, @supports, imports. Building the
// index then walks the nodes with the current media environment.
type node struct {
	kind     nodeKind
	sel      selector.List
	decls    []decl
	children []*node
	media    media.List // nGroup: condition (empty = always)
	layer    *layerName // nGroup: the block or import is a layer
	layers   [][]string // nLayerDef
	rule     *css.Rule
	sheet    *Sheet
}

// layerName names a layer: a dotted path, or anonymous.
type layerName struct {
	path []string // nil and anon for an anonymous layer
	anon bool
}

// decl is a compiled declaration for one longhand or custom property.
type decl struct {
	name      string // canonical longhand name, or custom property name
	value     []css.Value
	important bool
	// shorthand is set when the value holds var() and was declared on a
	// shorthand: value is then the shorthand's whole value, expanded
	// after substitution (pending-substitution value).
	shorthand string
	sub       bool // value contains var() or env()
	src       *css.Declaration
}

// compiler compiles a sheet's rules.
type compiler struct {
	ctx        context.Context
	c          *Cascade
	reg        *property.Registry
	namespaces map[string]string
	defaultNS  string
	depth      int
	seen       []string // import chain, for cycle detection
	imports    int      // imports left to load; negative: no limit
}

// compileSheet compiles a sheet's rules into nodes. ok is false when
// ctx was done before the compile finished, so imports may be missing.
func (c *Cascade) compileSheet(ctx context.Context, s *Sheet) (nodes []*node, ok bool) {
	k := &compiler{ctx: ctx, c: c, reg: c.reg, imports: c.MaxImports}
	if k.imports == 0 {
		k.imports = DefaultMaxImports
	}
	if s.URL != "" {
		k.seen = []string{s.URL}
	}
	nodes = k.sheet(s, s, s.URL)
	return nodes, ctx.Err() == nil
}

// load fetches an imported sheet through ImportLoader or Loader.
func (k *compiler) load(abs string) (*Sheet, error) {
	if err := k.ctx.Err(); err != nil {
		return nil, err
	}
	if k.c.ImportLoader != nil {
		return k.c.ImportLoader(k.ctx, abs)
	}
	return k.c.Loader(abs)
}

// sheet compiles top-level rules. src is the sheet whose rules these
// are (the imported one for imports); owner is the sheet added to the
// cascade.
func (k *compiler) sheet(src, owner *Sheet, base string) []*node {
	saveNS, saveDef := k.namespaces, k.defaultNS
	k.namespaces, k.defaultNS = nil, ""
	defer func() { k.namespaces, k.defaultNS = saveNS, saveDef }()
	var out []*node
	// @import and @namespace are honoured only before other rules
	// (@charset and @layer statements aside).
	importsOK, nsOK := true, true
	for _, r := range src.Rules {
		if r.Kind == css.AtRule {
			name := strings.ToLower(r.Name)
			switch name {
			case "charset":
				continue
			case "import":
				if importsOK && !r.HasBlock {
					if n := k.importRule(r, owner, base); n != nil {
						out = append(out, n)
					}
				}
				continue
			case "namespace":
				importsOK = false
				if nsOK && !r.HasBlock {
					k.namespaceRule(r)
				}
				continue
			case "layer":
				if !r.HasBlock {
					if n := k.layerStatement(r, owner); n != nil {
						out = append(out, n)
					}
					continue
				}
			}
		}
		importsOK, nsOK = false, false
		out = append(out, k.rule(r, nil, owner)...)
	}
	return out
}

// importRule compiles @import url layer? supports()? media?.
func (k *compiler) importRule(r *css.Rule, owner *Sheet, base string) *node {
	vs := trim(r.Prelude)
	if len(vs) == 0 || k.c.Loader == nil && k.c.ImportLoader == nil || k.depth >= maxImportDepth {
		return nil
	}
	var href string
	switch {
	case vs[0].Type == css.String || vs[0].Type == css.URL:
		href = vs[0].Value
	case vs[0].IsFunction("url") && len(trim(vs[0].Children)) == 1 && trim(vs[0].Children)[0].Type == css.String:
		href = trim(vs[0].Children)[0].Value
	default:
		return nil
	}
	vs = trim(vs[1:])
	n := &node{kind: nGroup, rule: r, sheet: owner}
	if len(vs) > 0 && vs[0].Type == css.Ident && strings.EqualFold(vs[0].Value, "layer") {
		n.layer = &layerName{anon: true}
		vs = trim(vs[1:])
	} else if len(vs) > 0 && vs[0].IsFunction("layer") {
		path, ok := parseLayerName(trim(vs[0].Children))
		if !ok {
			return nil
		}
		n.layer = &layerName{path: path}
		vs = trim(vs[1:])
	}
	if len(vs) > 0 && vs[0].IsFunction("supports") {
		args := trim(vs[0].Children)
		ok := false
		if c, err := parseSupports(args); err == nil {
			ok = k.supports(c)
		} else if d, err := declFromValues(args); err == nil {
			ok = k.declSupported(d)
		}
		if !ok {
			return nil
		}
		vs = trim(vs[1:])
	}
	if len(vs) > 0 {
		n.media = media.ParseValues(vs)
	}
	abs := href
	if base != "" {
		if b, err := url.Parse(base); err == nil {
			if u, err := b.Parse(href); err == nil {
				abs = u.String()
			}
		}
	}
	for _, s := range k.seen {
		if s == abs {
			return nil
		}
	}
	if k.imports == 0 {
		return nil
	}
	if k.imports > 0 {
		k.imports--
	}
	imp, err := k.load(abs)
	if err != nil || imp == nil {
		return nil
	}
	nbase := imp.URL
	if nbase == "" {
		nbase = abs
	}
	k.depth++
	k.seen = append(k.seen, abs)
	n.children = k.sheet(imp, owner, nbase)
	k.seen = k.seen[:len(k.seen)-1]
	k.depth--
	return n
}

// namespaceRule records @namespace prefix? uri.
func (k *compiler) namespaceRule(r *css.Rule) {
	vs := trim(r.Prelude)
	prefix := ""
	if len(vs) > 0 && vs[0].Type == css.Ident {
		prefix = vs[0].Value
		vs = trim(vs[1:])
	}
	if len(vs) != 1 {
		return
	}
	var uri string
	switch {
	case vs[0].Type == css.String || vs[0].Type == css.URL:
		uri = vs[0].Value
	case vs[0].IsFunction("url") && len(trim(vs[0].Children)) == 1 && trim(vs[0].Children)[0].Type == css.String:
		uri = trim(vs[0].Children)[0].Value
	default:
		return
	}
	if prefix == "" {
		k.defaultNS = uri
		return
	}
	if k.namespaces == nil {
		k.namespaces = map[string]string{}
	}
	k.namespaces[prefix] = uri
}

// layerStatement compiles "@layer a, b.c;".
func (k *compiler) layerStatement(r *css.Rule, owner *Sheet) *node {
	n := &node{kind: nLayerDef, rule: r, sheet: owner}
	for _, part := range css.SplitCommas(r.Prelude) {
		path, ok := parseLayerName(trim(part))
		if !ok {
			return nil
		}
		n.layers = append(n.layers, path)
	}
	if len(n.layers) == 0 {
		return nil
	}
	return n
}

// parseLayerName parses a <layer-name>: idents joined by "." with no
// whitespace.
func parseLayerName(vs []css.Value) ([]string, bool) {
	var path []string
	for i := 0; i < len(vs); i++ {
		if len(path) > 0 {
			if vs[i].Type != css.Delim || vs[i].Value != "." {
				return nil, false
			}
			i++
			if i >= len(vs) {
				return nil, false
			}
		}
		v := vs[i]
		if v.Type != css.Ident {
			return nil, false
		}
		if len(path) == 0 {
			if _, wide := property.IsWideKeyword([]css.Value{v}); wide || strings.EqualFold(v.Value, "default") {
				return nil, false
			}
		}
		path = append(path, v.Value)
	}
	return path, len(path) > 0
}

// rule compiles a rule. parent is the enclosing style rule's selector,
// for nesting.
func (k *compiler) rule(r *css.Rule, parent selector.List, owner *Sheet) []*node {
	switch r.Kind {
	case css.QualifiedRule:
		sel, err := selector.ParseValues(r.Prelude, &selector.Options{
			Namespaces:       k.namespaces,
			DefaultNamespace: k.defaultNS,
			Parent:           parent,
			Relative:         parent != nil,
		})
		if err != nil {
			return nil
		}
		out := []*node{{kind: nStyle, sel: sel, decls: k.decls(r.Decls), rule: r, sheet: owner}}
		for _, c := range r.Rules {
			out = append(out, k.rule(c, sel, owner)...)
		}
		return out
	case css.NestedDeclarations:
		if parent == nil {
			return nil
		}
		sel, err := selector.Parse("&", &selector.Options{Parent: parent})
		if err != nil {
			return nil
		}
		return []*node{{kind: nStyle, sel: sel, decls: k.decls(r.Decls), rule: r, sheet: owner}}
	}
	name := strings.ToLower(r.Name)
	switch name {
	case "media", "supports", "layer":
		if !r.HasBlock {
			return nil
		}
		n := &node{kind: nGroup, rule: r, sheet: owner}
		switch name {
		case "media":
			n.media = media.ParseValues(r.Prelude)
		case "supports":
			c, err := parseSupports(trim(r.Prelude))
			if err != nil || !k.supports(c) {
				return nil
			}
		case "layer":
			vs := trim(r.Prelude)
			if len(vs) == 0 {
				n.layer = &layerName{anon: true}
			} else {
				path, ok := parseLayerName(vs)
				if !ok {
					return nil
				}
				n.layer = &layerName{path: path}
			}
		}
		if parent != nil && len(r.Decls) > 0 {
			// Declarations directly inside a nested group rule apply
			// to the parent selector.
			n.children = append(n.children, k.rule(&css.Rule{Kind: css.NestedDeclarations, Decls: r.Decls, Pos: r.Pos}, parent, owner)...)
		}
		for _, c := range r.Rules {
			n.children = append(n.children, k.rule(c, parent, owner)...)
		}
		return []*node{n}
	case "property":
		if parent != nil {
			return nil
		}
		return []*node{{kind: nProperty, rule: r, sheet: owner}}
	case "import", "namespace", "charset":
		return nil
	case "container", "scope", "starting-style":
		// Not applied yet; kept so callers can see them.
		return []*node{{kind: nAt, rule: r, sheet: owner}}
	}
	if parent != nil {
		return nil
	}
	return []*node{{kind: nAt, rule: r, sheet: owner}}
}

// decls compiles a declaration list: unknown properties and invalid
// values are dropped, shorthands are expanded to longhands, and values
// with var() are kept for substitution at computed-value time.
func (k *compiler) decls(ds []css.Declaration) []decl {
	var out []decl
	for i := range ds {
		out = k.decl(out, &ds[i])
	}
	return out
}

func (k *compiler) decl(out []decl, d *css.Declaration) []decl {
	if d.IsCustomProperty() {
		return append(out, decl{name: d.Name, value: d.Value, important: d.Important, sub: hasSubstitution(d.Value), src: d})
	}
	name := strings.ToLower(d.Name)
	if name == "all" {
		kw, ok := property.IsWideKeyword(d.Value)
		if !ok {
			if !hasSubstitution(d.Value) {
				return out
			}
		}
		for _, l := range k.c.allLonghands() {
			dd := decl{name: l, important: d.Important, src: d}
			if ok {
				dd.value = keywordValue(kw)
			} else {
				dd.value, dd.shorthand, dd.sub = d.Value, "all", true
			}
			out = append(out, dd)
		}
		return out
	}
	p := k.reg.Lookup(name)
	if p == nil {
		return out
	}
	sub := hasSubstitution(d.Value)
	if !p.IsShorthand() {
		if !sub && !k.reg.Valid(p.Name, d.Value) {
			return out
		}
		return append(out, decl{name: p.Name, value: d.Value, important: d.Important, sub: sub, src: d})
	}
	if sub {
		for _, l := range p.Longhands {
			out = append(out, decl{name: l, value: d.Value, important: d.Important, shorthand: p.Name, sub: true, src: d})
		}
		return out
	}
	vals, ok := k.reg.Expand(p.Name, d.Value)
	if !ok {
		return out
	}
	for i, l := range p.Longhands {
		out = append(out, decl{name: l, value: vals[i], important: d.Important, src: d})
	}
	return out
}

// keywordValue returns a one-ident value.
func keywordValue(kw string) []css.Value {
	return []css.Value{{Token: css.Token{Type: css.Ident, Value: kw}}}
}

// trim drops leading and trailing whitespace.
func trim(vs []css.Value) []css.Value { return css.TrimWhitespace(vs) }

// itoa formats a small int.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
