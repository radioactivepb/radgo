package selector

import (
	"strings"

	"git.radon.win/radon/radlib-go/v2/unicode/bidi"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// HTMLElement adapts a web/html element node to [Element]. Make one
// with [HTML] or HTMLElement{node}; matchers hand it back to hooks as an
// Element, so e.(selector.HTMLElement).Node gets the node.
//
// It implements [StateMatcher] with the static parts of the HTML
// Standard's pseudo-class definitions, from attributes alone: :link and
// :any-link, :checked (including the default selected option), :default,
// :indeterminate, :enabled and :disabled (with disabled fieldsets),
// :required and :optional, :read-only and :read-write, :placeholder-shown,
// :open, :defined, :root, and :dir() with dir=auto. Dynamic
// state (:hover, :focus, :target, :visited, constraint validation) never
// matches unless a [Context.PseudoClass] hook says so.
type HTMLElement struct{ Node *html.Node }

// HTML returns n as an Element. n must be an element node.
func HTML(n *html.Node) Element { return HTMLElement{n} }

func elem(n *html.Node) Element {
	if n == nil || n.Type != html.ElementNode {
		return nil
	}
	return HTMLElement{n}
}

// Parent implements Element.
func (e HTMLElement) Parent() Element { return elem(e.Node.Parent) }

// FirstChild implements Element.
func (e HTMLElement) FirstChild() Element { return elem(nextElem(e.Node.FirstChild)) }

// NextSibling implements Element.
func (e HTMLElement) NextSibling() Element { return elem(nextElem(e.Node.NextSibling)) }

// PrevSibling implements Element.
func (e HTMLElement) PrevSibling() Element {
	n := e.Node.PrevSibling
	for n != nil && n.Type != html.ElementNode {
		n = n.PrevSibling
	}
	return elem(n)
}

func nextElem(n *html.Node) *html.Node {
	for n != nil && n.Type != html.ElementNode {
		n = n.NextSibling
	}
	return n
}

// LocalName implements Element.
func (e HTMLElement) LocalName() string { return e.Node.Data }

// Namespace implements Element.
func (e HTMLElement) Namespace() string { return e.Node.Namespace }

// EachAttr implements Element.
func (e HTMLElement) EachAttr(fn func(namespace, name, value string) bool) {
	for _, a := range e.Node.Attr {
		if !fn(a.Namespace, a.Key, a.Val) {
			return
		}
	}
}

// IsEmpty implements Element.
func (e HTMLElement) IsEmpty() bool {
	for c := e.Node.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.ElementNode:
			return false
		case html.TextNode:
			if c.Data != "" {
				return false
			}
		}
	}
	return true
}

// HTMLContext returns the matching context for nodes of n's document:
// HTML rules on, and quirks mode taken from the document.
func HTMLContext(n *html.Node) *Context {
	ctx := &Context{HTML: true}
	for p := n; p != nil; p = p.Parent {
		if p.Type == html.DocumentNode {
			ctx.Quirks = p.Mode == html.Quirks
		}
	}
	return ctx
}

// QueryAll parses a selector string and returns the matching descendants of root
// (a document, fragment or element) in document order, as
// querySelectorAll does.
func QueryAll(root *html.Node, selector string) ([]*html.Node, error) {
	l, err := Parse(selector, nil)
	if err != nil {
		return nil, err
	}
	return l.QueryAll(root), nil
}

// Query is QueryAll returning only the first match, or nil.
func Query(root *html.Node, selector string) (*html.Node, error) {
	l, err := Parse(selector, nil)
	if err != nil {
		return nil, err
	}
	return l.Query(root), nil
}

// QueryAll returns the descendants of root (a document, fragment or
// element) that match the list, in document order. Template contents
// are not searched. :scope is root when root is an element.
func (l List) QueryAll(root *html.Node) []*html.Node {
	var out []*html.Node
	l.query(root, func(n *html.Node) bool {
		out = append(out, n)
		return true
	})
	return out
}

// Query returns the first descendant of root that matches, or nil.
func (l List) Query(root *html.Node) *html.Node {
	var out *html.Node
	l.query(root, func(n *html.Node) bool {
		out = n
		return false
	})
	return out
}

// MatchNode reports whether the element node n matches the list, with
// [HTMLContext] rules.
func (l List) MatchNode(n *html.Node) bool {
	return n.Type == html.ElementNode && l.Match(HTML(n), HTMLContext(n))
}

func (l List) query(root *html.Node, fn func(*html.Node) bool) {
	ctx := HTMLContext(root)
	if root.Type == html.ElementNode {
		ctx.Scope = HTML(root)
	}
	var visit func(n *html.Node) bool
	visit = func(n *html.Node) bool {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			if l.Match(HTML(c), ctx) && !fn(c) {
				return false
			}
			if !visit(c) {
				return false
			}
		}
		return true
	}
	visit(root)
}

// MatchPseudoClass implements [StateMatcher] with the HTML Standard's
// static pseudo-class rules.
func (e HTMLElement) MatchPseudoClass(s *Simple, ctx *Context) (match, known bool) {
	n := e.Node
	if s.Name == "root" {
		return n.Parent != nil && n.Parent.Type == html.DocumentNode, true
	}
	if s.Name == "dir" {
		return htmlDir(n) == strings.ToLower(s.Raw[0].Value), true
	}
	if s.Name == "defined" {
		return n.Namespace != html.HTMLNS || !strings.Contains(n.Data, "-"), true
	}
	if n.Namespace != html.HTMLNS {
		return false, false
	}
	switch s.Name {
	case "link", "any-link":
		_, href := n.Attrib("href")
		return href && n.IsHTML("a", "area"), true
	case "visited", "local-link":
		return false, true
	case "checked":
		return isChecked(n), true
	case "default":
		return isDefault(n), true
	case "indeterminate":
		return isIndeterminate(n), true
	case "disabled":
		return canDisable(n) && isDisabled(n), true
	case "enabled":
		return canDisable(n) && !isDisabled(n), true
	case "required", "optional":
		if n.IsHTML("button") {
			return s.Name == "optional", true // as in Chrome
		}
		if !n.IsHTML("input", "select", "textarea") {
			return false, true
		}
		_, req := n.Attrib("required")
		return req == (s.Name == "required"), true
	case "read-write", "read-only":
		return isReadWrite(n) == (s.Name == "read-write"), true
	case "placeholder-shown":
		if _, ok := n.Attrib("placeholder"); !ok {
			return false, true
		}
		if n.IsHTML("textarea") {
			return n.Text() == "", true
		}
		if n.IsHTML("input") && textInput(n) {
			v, _ := n.Attrib("value")
			return v == "", true
		}
		return false, true
	case "open":
		_, open := n.Attrib("open")
		return open && n.IsHTML("details", "dialog"), true
	}
	return false, false
}

func inputType(n *html.Node) string {
	t, _ := n.Attrib("type")
	return strings.ToLower(t)
}

// textInput reports whether an input's type takes typed text (the
// types where readonly and placeholder apply).
func textInput(n *html.Node) bool {
	switch inputType(n) {
	case "", "text", "search", "url", "tel", "email", "password", "date", "month",
		"week", "time", "datetime-local", "number":
		return true
	}
	switch inputType(n) {
	case "hidden", "checkbox", "radio", "file", "submit", "image", "reset", "button",
		"range", "color":
		return false
	}
	return true // unknown types are text
}

func isChecked(n *html.Node) bool {
	switch {
	case n.IsHTML("input"):
		t := inputType(n)
		_, c := n.Attrib("checked")
		return c && (t == "checkbox" || t == "radio")
	case n.IsHTML("option"):
		return optionSelected(n)
	}
	return false
}

// optionSelected computes an option's selectedness from attributes: in
// a single-choice select the last option marked selected wins, and with
// none the first enabled option is selected.
func optionSelected(n *html.Node) bool {
	sel := n.Parent
	if sel != nil && sel.IsHTML("optgroup") {
		sel = sel.Parent
	}
	_, selected := n.Attrib("selected")
	if sel == nil || !sel.IsHTML("select") {
		return selected
	}
	_, multiple := sel.Attrib("multiple")
	size := 1
	if v, ok := sel.Attrib("size"); ok {
		size = atoiDefault(v, 1)
	}
	if multiple {
		return selected
	}
	var last, first *html.Node
	eachOption(sel, func(o *html.Node) {
		if _, ok := o.Attrib("selected"); ok {
			last = o
		}
		if first == nil && !isDisabled(o) {
			first = o
		}
	})
	if last != nil {
		return last == n
	}
	return size <= 1 && first == n
}

func eachOption(sel *html.Node, fn func(*html.Node)) {
	for c := sel.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.IsHTML("option"):
			fn(c)
		case c.IsHTML("optgroup"):
			for o := c.FirstChild; o != nil; o = o.NextSibling {
				if o.IsHTML("option") {
					fn(o)
				}
			}
		}
	}
}

func atoiDefault(s string, def int) int {
	s = strings.TrimSpace(s)
	n, ok := 0, false
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && n < 1<<20; i++ {
		n, ok = n*10+int(s[i]-'0'), true
	}
	if !ok || n == 0 {
		return def
	}
	return n
}

func isDefault(n *html.Node) bool {
	switch {
	case n.IsHTML("option"):
		_, ok := n.Attrib("selected")
		return ok
	case n.IsHTML("input"):
		t := inputType(n)
		if t == "checkbox" || t == "radio" {
			_, ok := n.Attrib("checked")
			return ok
		}
	}
	if !isSubmitButton(n) {
		return false
	}
	// The form's default button is its first submit button in tree order.
	form := n.Parent
	for form != nil && !form.IsHTML("form") {
		form = form.Parent
	}
	if form == nil {
		return false
	}
	var first *html.Node
	form.Descendants(func(d *html.Node) bool {
		if first == nil && d.Type == html.ElementNode && isSubmitButton(d) {
			first = d
		}
		return first == nil
	})
	return first == n
}

func isSubmitButton(n *html.Node) bool {
	switch {
	case n.IsHTML("button"):
		t := inputType(n)
		return t == "" || t == "submit" || t != "reset" && t != "button"
	case n.IsHTML("input"):
		t := inputType(n)
		return t == "submit" || t == "image"
	}
	return false
}

func isIndeterminate(n *html.Node) bool {
	switch {
	case n.IsHTML("progress"):
		_, ok := n.Attrib("value")
		return !ok
	case n.IsHTML("input") && inputType(n) == "radio":
		if _, ok := n.Attrib("checked"); ok {
			return false
		}
		name, ok := n.Attrib("name")
		if !ok || name == "" {
			return true
		}
		// No radio button in the same group is checked.
		root := n
		for root.Parent != nil && !root.IsHTML("form") {
			root = root.Parent
		}
		checked := false
		root.Descendants(func(d *html.Node) bool {
			if d.IsHTML("input") && inputType(d) == "radio" {
				if v, _ := d.Attrib("name"); v == name {
					if _, ok := d.Attrib("checked"); ok {
						checked = true
					}
				}
			}
			return !checked
		})
		return !checked
	}
	return false
}

// canDisable reports whether :enabled and :disabled apply to n.
func canDisable(n *html.Node) bool {
	return n.IsHTML("button", "input", "select", "textarea", "optgroup", "option", "fieldset")
}

func isDisabled(n *html.Node) bool {
	if _, ok := n.Attrib("disabled"); ok && canDisable(n) {
		return true
	}
	if n.IsHTML("option") {
		p := n.Parent
		if p != nil && p.IsHTML("optgroup") {
			_, ok := p.Attrib("disabled")
			return ok
		}
		return false
	}
	if n.IsHTML("optgroup") {
		return false
	}
	// A disabled fieldset disables the controls inside it, except those
	// in its first legend.
	child := n
	for p := n.Parent; p != nil; child, p = p, p.Parent {
		if !p.IsHTML("fieldset") {
			continue
		}
		if _, ok := p.Attrib("disabled"); !ok {
			continue
		}
		if child.IsHTML("legend") && firstLegend(p) == child {
			continue
		}
		return true
	}
	return false
}

func firstLegend(fieldset *html.Node) *html.Node {
	for c := fieldset.FirstChild; c != nil; c = c.NextSibling {
		if c.IsHTML("legend") {
			return c
		}
	}
	return nil
}

func isReadWrite(n *html.Node) bool {
	switch {
	case n.IsHTML("input"):
		_, ro := n.Attrib("readonly")
		return textInput(n) && !ro && !isDisabled(n)
	case n.IsHTML("textarea"):
		_, ro := n.Attrib("readonly")
		return !ro && !isDisabled(n)
	}
	// Editing hosts and their contents.
	for p := n; p != nil && p.Type == html.ElementNode; p = p.Parent {
		if v, ok := p.Attrib("contenteditable"); ok {
			switch strings.ToLower(v) {
			case "", "true", "plaintext-only":
				return true
			case "false":
				return false
			}
		}
	}
	return false
}

// htmlDir computes an element's directionality ("ltr" or "rtl") per the
// HTML Standard, including dir=auto from the first strong character.
func htmlDir(n *html.Node) string {
	for ; n != nil && n.Type == html.ElementNode; n = n.Parent {
		v := ""
		if n.Namespace == html.HTMLNS {
			v, _ = n.Attrib("dir")
			v = strings.ToLower(v)
		}
		switch v {
		case "ltr", "rtl":
			return v
		case "auto":
		default:
			if !n.IsHTML("bdi") {
				continue
			}
		}
		// dir=auto (and bdi) with no strong character is ltr.
		if d := autoDir(n); d != "" {
			return d
		}
		return "ltr"
	}
	return "ltr"
}

// autoDir finds the first strong character in n's text, skipping
// elements that set their own direction; "" if there is none.
func autoDir(n *html.Node) string {
	if n.IsHTML("textarea") || n.IsHTML("input") {
		v, _ := n.Attrib("value")
		if n.IsHTML("textarea") {
			v = n.Text()
		}
		return strongDir(v)
	}
	var d string
	var visit func(*html.Node) bool
	visit = func(p *html.Node) bool {
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.TextNode:
				if d = strongDir(c.Data); d != "" {
					return false
				}
			case html.ElementNode:
				if c.IsHTML("bdi", "script", "style", "textarea") {
					continue
				}
				if v, ok := c.Attrib("dir"); ok && c.Namespace == html.HTMLNS {
					switch strings.ToLower(v) {
					case "ltr", "rtl", "auto":
						continue
					}
				}
				if !visit(c) {
					return false
				}
			}
		}
		return true
	}
	visit(n)
	return d
}

func strongDir(s string) string {
	for _, r := range s {
		switch bidi.LookupClass(r) {
		case bidi.L:
			return "ltr"
		case bidi.R, bidi.AL:
			return "rtl"
		}
	}
	return ""
}
