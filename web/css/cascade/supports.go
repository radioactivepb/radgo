package cascade

import (
	"errors"
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/property"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
)

// errSupports reports an @supports condition that does not parse.
var errSupports = errors.New("cascade: invalid @supports condition")

// supportsCond is a parsed <supports-condition>.
type supportsCond struct {
	op       string // "not", "and", "or", "" for a leaf
	children []*supportsCond
	// Leaves: decl for (property: value), fn for selector(), font-tech(),
	// font-format() and at-rule(); a leaf with neither is
	// <general-enclosed>, which is false.
	decl *css.Declaration
	fn   string
	args []css.Value
}

// parseSupports parses a <supports-condition>.
func parseSupports(vs []css.Value) (*supportsCond, error) {
	items := splitSpace(vs)
	if len(items) == 0 {
		return nil, errSupports
	}
	if isIdent(items[0], "not") {
		if len(items) != 2 {
			return nil, errSupports
		}
		c, err := supportsInParens(items[1])
		if err != nil {
			return nil, err
		}
		return &supportsCond{op: "not", children: []*supportsCond{c}}, nil
	}
	first, err := supportsInParens(items[0])
	if err != nil {
		return nil, err
	}
	if len(items) == 1 {
		return first, nil
	}
	if len(items)%2 == 0 || items[1].Type != css.Ident {
		return nil, errSupports
	}
	op := strings.ToLower(items[1].Value)
	if op != "and" && op != "or" {
		return nil, errSupports
	}
	out := &supportsCond{op: op, children: []*supportsCond{first}}
	for i := 1; i < len(items); i += 2 {
		if !isIdent(items[i], op) {
			return nil, errSupports
		}
		c, err := supportsInParens(items[i+1])
		if err != nil {
			return nil, err
		}
		out.children = append(out.children, c)
	}
	return out, nil
}

// supportsInParens parses a <supports-in-parens>.
func supportsInParens(v css.Value) (*supportsCond, error) {
	switch {
	case v.IsBlock(css.LeftParen):
		inner := trim(v.Children)
		if c, err := parseSupports(inner); err == nil {
			return c, nil
		}
		if d, err := declFromValues(inner); err == nil {
			return &supportsCond{decl: &d}, nil
		}
		return &supportsCond{}, nil // general-enclosed
	case v.Type == css.Function:
		name := strings.ToLower(v.Value)
		switch name {
		case "selector", "font-tech", "font-format", "at-rule":
			return &supportsCond{fn: name, args: trim(v.Children)}, nil
		}
		return &supportsCond{}, nil
	}
	return nil, errSupports
}

// declFromValues parses "name: value" from component values.
func declFromValues(vs []css.Value) (css.Declaration, error) {
	vs = trim(vs)
	if len(vs) < 2 || vs[0].Type != css.Ident {
		return css.Declaration{}, errSupports
	}
	return css.ParseDeclaration(css.Serialize(vs))
}

// supports evaluates a condition.
func (k *compiler) supports(c *supportsCond) bool {
	switch c.op {
	case "not":
		return !k.supports(c.children[0])
	case "and":
		for _, ch := range c.children {
			if !k.supports(ch) {
				return false
			}
		}
		return true
	case "or":
		for _, ch := range c.children {
			if k.supports(ch) {
				return true
			}
		}
		return false
	}
	switch {
	case c.decl != nil:
		return k.declSupported(*c.decl)
	case c.fn == "selector":
		l, err := selector.ParseValues(c.args, &selector.Options{Namespaces: k.namespaces, DefaultNamespace: k.defaultNS})
		return err == nil && len(l) == 1
	case c.fn == "at-rule":
		if len(c.args) != 1 || c.args[0].Type != css.AtKeyword {
			return false
		}
		return knownAtRules[strings.ToLower(c.args[0].Value)]
	case c.fn != "":
		if k.c.Supports != nil {
			return k.c.Supports(c.fn, c.args)
		}
		return false
	}
	return false
}

// declSupported reports whether a declaration would be accepted.
func (k *compiler) declSupported(d css.Declaration) bool {
	if d.IsCustomProperty() {
		return true
	}
	name := strings.ToLower(d.Name)
	if name == "all" {
		_, ok := property.IsWideKeyword(d.Value)
		return ok || hasSubstitution(d.Value)
	}
	if k.reg.Lookup(name) == nil {
		return false
	}
	return hasSubstitution(d.Value) || k.reg.Valid(name, d.Value)
}

// knownAtRules are the at-rules at-rule() reports as supported.
var knownAtRules = map[string]bool{
	"charset": true, "import": true, "namespace": true, "media": true,
	"supports": true, "layer": true, "property": true, "font-face": true,
	"keyframes": true, "page": true, "counter-style": true,
	"font-feature-values": true, "font-palette-values": true,
	"container": true, "scope": true, "starting-style": true,
	"position-try": true, "view-transition": true,
}

// splitSpace drops whitespace from values.
func splitSpace(vs []css.Value) []css.Value {
	var out []css.Value
	for _, v := range vs {
		if v.Type == css.Whitespace {
			continue
		}
		out = append(out, v)
	}
	return out
}

// isIdent reports whether v is the ident name, ASCII case-insensitively.
func isIdent(v css.Value, name string) bool {
	return v.Type == css.Ident && strings.EqualFold(v.Value, name)
}
