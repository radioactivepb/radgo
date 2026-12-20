package selector_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

func ExampleQueryAll() {
	doc := html.ParseString(`<ul><li>one<li class=done>two<li>three</ul>`)
	items, err := selector.QueryAll(doc, "li:not(.done)")
	if err != nil {
		panic(err)
	}
	for _, n := range items {
		fmt.Println(n.Text())
	}
	// Output:
	// one
	// three
}

func ExampleParse() {
	l, err := selector.Parse("article > p:first-of-type, .note::BEFORE", nil)
	if err != nil {
		panic(err)
	}
	for _, c := range l {
		fmt.Printf("%v %v %q\n", c, c.Specificity(), c.PseudoElement)
	}
	// Output:
	// article > p:first-of-type (0,1,2) ""
	// .note::before (0,1,1) "before"
}

// Selectors in nested style rules are relative to the parent rule.
func ExampleOptions_nesting() {
	parent := selector.MustParse(".card")
	l, err := selector.Parse("> h2, &:hover", &selector.Options{Parent: parent})
	if err != nil {
		panic(err)
	}
	fmt.Println(l)
	// Output: & > h2, &:hover
}

// A Context hook supplies dynamic state such as :hover.
func ExampleContext() {
	doc := html.ParseString(`<button id=a>A</button><button id=b>B</button>`)
	hovered := selector.MustParse("button#b").QueryAll(doc)[0]

	ctx := selector.HTMLContext(doc)
	ctx.PseudoClass = func(e selector.Element, s *selector.Simple) (match, known bool) {
		if s.Name == "hover" {
			return e.(selector.HTMLElement).Node == hovered, true
		}
		return false, false
	}
	l := selector.MustParse("button:hover")
	for _, n := range selector.MustParse("button").QueryAll(doc) {
		fmt.Println(n.Text(), l.Match(selector.HTML(n), ctx))
	}
	// Output:
	// A false
	// B true
}

// widget is a small custom tree: any tree can be matched by
// implementing Element.
type widget struct {
	kind     string
	classes  string
	parent   *widget
	children []*widget
}

func (w *widget) el() selector.Element {
	if w == nil {
		return nil // a nil interface, not a typed nil
	}
	return w
}

func (w *widget) sibling(d int) selector.Element {
	if w.parent == nil {
		return nil
	}
	for i, c := range w.parent.children {
		if c == w && i+d >= 0 && i+d < len(w.parent.children) {
			return w.parent.children[i+d]
		}
	}
	return nil
}

func (w *widget) Parent() selector.Element { return w.parent.el() }
func (w *widget) FirstChild() selector.Element {
	if len(w.children) == 0 {
		return nil
	}
	return w.children[0]
}
func (w *widget) PrevSibling() selector.Element { return w.sibling(-1) }
func (w *widget) NextSibling() selector.Element { return w.sibling(+1) }
func (w *widget) LocalName() string             { return w.kind }
func (w *widget) Namespace() string             { return "" }
func (w *widget) IsEmpty() bool                 { return len(w.children) == 0 }
func (w *widget) EachAttr(fn func(ns, name, value string) bool) {
	fn("", "class", w.classes)
}

func ExampleElement() {
	root := &widget{kind: "window"}
	add := func(p *widget, kind, classes string) *widget {
		w := &widget{kind: kind, classes: classes, parent: p}
		p.children = append(p.children, w)
		return w
	}
	bar := add(root, "toolbar", "")
	add(bar, "button", "primary")
	add(bar, "button", "")
	add(root, "button", "primary")

	var found []string
	selector.MustParse("toolbar > button.primary, toolbar > :last-child").Select(root, nil, func(e selector.Element) bool {
		w := e.(*widget)
		found = append(found, w.kind+"."+strings.ReplaceAll(w.classes, " ", "."))
		return true
	})
	fmt.Println(found)
	// Output: [button.primary button.]
}
