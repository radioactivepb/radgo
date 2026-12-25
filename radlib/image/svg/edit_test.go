package svg

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"
	"testing"
)

const editDoc = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><style>g > rect:last-child { fill: #0f0 }</style><g>a<rect id="r1"/>b<rect id="r2"><title>t</title></rect>c</g></svg>`

func editTree(t *testing.T) (root, g *Element) {
	t.Helper()
	root, err := ParseElement(strings.NewReader(editDoc))
	if err != nil {
		t.Fatal(err)
	}
	return root, kid(root, 1)
}

// kid returns the i-th child of e.
func kid(e *Element, i int) *Element { return e.childList()[i] }

// outline writes what e holds, and checks the links between its elements.
func outline(t *testing.T, e *Element) string {
	t.Helper()
	var b strings.Builder
	var prev *item
	n := 0
	for it := e.first; it != nil; it = it.next {
		if it.prev != prev {
			t.Errorf("piece %d has a wrong link back", n)
		}
		prev = it
		if it.child == nil {
			b.WriteString(it.text)
			continue
		}
		if it.child.parent != e || it != &it.child.at {
			t.Errorf("child %s isn't linked right", it.child.ID())
		}
		fmt.Fprintf(&b, "<%s>", it.child.ID())
		n++
	}
	if e.last != prev || e.children != n {
		t.Errorf("%d children counted, %d there, or a wrong end", e.children, n)
	}
	return b.String()
}

func TestEditChildren(t *testing.T) {
	_, g := editTree(t)
	is := func(want string) {
		t.Helper()
		if got := outline(t, g); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	is("a<r1>b<r2>c")
	n := &Element{Space: NS, Name: "rect"}
	n.SetAttrib("", "id", "n")
	r2 := kid(g, 1)
	g.InsertBefore(n, r2)
	is("a<r1>b<n><r2>c")
	r2.Remove()
	is("a<r1>b<n>c")
	if r2.ParentElement() != nil || r2.PrevSibling() != nil {
		t.Error("a removed element has a parent or a sibling")
	}
	r2.Remove() // no parent: nothing to do
	g.InsertBefore(r2, kid(g, 0))
	is("a<r2><r1>b<n>c")
	g.RemoveChild(n)
	g.AppendText("d")
	g.AppendChild(n)
	is("a<r2><r1>bcd<n>")
	if got := g.TextContent(); got != "atbcd" {
		t.Errorf("text %q", got)
	}
	g.SetText("x")
	is("x")
	if n.ParentElement() != nil {
		t.Error("SetText left a parent")
	}
	g.SetText("")
	if !g.IsEmpty() {
		t.Error("not empty")
	}
}

func TestEditPanics(t *testing.T) {
	root, g := editTree(t)
	r1 := kid(g, 0)
	free := &Element{}
	for name, f := range map[string]func(){
		"a child with a parent":  func() { root.AppendChild(r1) },
		"itself":                 func() { free.AppendChild(free) },
		"what is around it":      func() { r1.AppendChild(root) },
		"before a stranger":      func() { root.InsertBefore(free, r1) },
		"removing no child":      func() { root.RemoveChild(r1) },
		"with a parent, before":  func() { root.InsertBefore(r1, g) },
		"what is around, before": func() { g.InsertBefore(root, r1) },
	} {
		func() {
			defer func() {
				if s, _ := recover().(string); !strings.HasPrefix(s, "svg: ") {
					t.Errorf("%s: panic %q", name, s)
				}
			}()
			f()
		}()
	}
	if s := outline(t, g) + outline(t, root); s != "a<r1>b<r2>c<><>" {
		t.Errorf("changed by a call that panicked: %s", s)
	}
}

func TestEditAttribs(t *testing.T) {
	e := &Element{Space: NS, Name: "use"}
	e.SetAttrib("", "href", "#a")
	e.SetAttrib(XLinkNS, "href", "#b")
	e.SetAttrib("", "href", "#c")
	list := func() (l []string) {
		e.EachAttr(func(space, name, value string) bool { l = append(l, space+" "+name+"="+value); return true })
		return l
	}
	if l := list(); !slices.Equal(l, []string{" href=#c", XLinkNS + " href=#b"}) {
		t.Error(l)
	}
	seen := 0
	e.EachAttr(func(space, name, _ string) bool { e.RemoveAttrib(space, name); seen++; return true })
	if l := list(); seen != 2 || l != nil {
		t.Errorf("%d seen, left %v", seen, l)
	}
}

// Loops go on with what was there at their start.
func TestEditInLoops(t *testing.T) {
	_, g := editTree(t)
	for c := range g.Children() {
		c.Remove()
		g.AppendChild(c)
	}
	if s := outline(t, g); s != "abc<r1><r2>" {
		t.Error(s)
	}
	n := 0
	for c := range g.Children() {
		c.SetText("")
		kid(g, g.children-1).Remove() // the second is gone before its turn
		n++
	}
	if n != 1 || outline(t, g) != "abc<r1>" {
		t.Errorf("%d visited, left %s", n, outline(t, g))
	}
	g.AppendChild(&Element{})
	for c := range g.Content() {
		if c.Child != nil {
			g.InsertBefore(&Element{}, c.Child)
			g.RemoveChild(c.Child)
		}
	}
	if s := outline(t, g); s != "abc<><>" {
		t.Error(s)
	}

	root, _ := editTree(t)
	var names []string
	for e := range root.All() {
		names = append(names, e.Name)
		if e.ID() != "" {
			e.Remove()
		}
	}
	if s := strings.Join(names, " "); s != "style g rect rect title" {
		t.Error(s)
	}
	for e := range root.All() {
		if e.Name == "g" {
			break
		}
	}
	if s := outline(t, kid(root, 1)); s != "abc" {
		t.Error(s)
	}
	n = 0
	for e := range root.All() {
		e.AppendChild(&Element{}) // not visited, or this wouldn't end
		n++
	}
	if n != 2 {
		t.Errorf("%d visited, want 2", n)
	}
}

// Taking apart a large file takes no longer per element than a small one:
// this took minutes when each removal copied the list.
func TestEditLarge(t *testing.T) {
	const n = 200_000
	root, err := ParseElement(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg">` + strings.Repeat("<g/>", n) + `</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	last := root.last.child
	for range n {
		root.InsertBefore(&Element{}, last)
	}
	for e := range root.All() {
		e.Remove()
	}
	if !root.IsEmpty() || root.children != 0 {
		t.Errorf("%d children left", root.children)
	}
}

func TestEditClone(t *testing.T) {
	root, g := editTree(t)
	c := g.Clone()
	if c.ParentElement() != nil || outline(t, c) != outline(t, g) || c.TextContent() != "abtc" {
		t.Errorf("the copy holds %s", outline(t, c))
	}
	kid(c, 0).SetAttrib("", "id", "other")
	kid(c, 1).Remove()
	if s := outline(t, g); s != "a<r1>b<r2>c" {
		t.Errorf("an edit of the copy changed the original: %s", s)
	}
	if outline(t, root.Clone()) != outline(t, root) {
		t.Error("the copy of the root differs")
	}
}

// An element that a program adds is styled as one that was parsed.
func TestEditBuild(t *testing.T) {
	root, g := editTree(t)
	g.SetText("")
	r := &Element{Space: NS, Name: "rect"}
	r.SetAttrib("", "width", "10")
	r.SetAttrib("", "height", "10")
	g.AppendChild(r)
	pixel := func() color.Color {
		doc, err := Build(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		return doc.Rasterize(10, 10).At(5, 5)
	}
	if c := pixel(); c != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("%v, want the rule's green", c)
	}
	g.AppendChild(&Element{Space: NS, Name: "title"})
	if c := pixel(); c != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("%v, want black: it isn't the last child any more", c)
	}
}

// One tree can be built, and one document drawn, by several goroutines.
func TestConcurrent(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="60" height="60">
<style>.a { fill: url(#p); filter: blur(1px) }</style>
<defs><pattern id="p" width="5" height="5" patternUnits="userSpaceOnUse"><circle cx="2" cy="2" r="2" fill="red"/></pattern>
<linearGradient id="l"><stop stop-color="blue"/><stop offset="1" stop-color="red"/></linearGradient>
<radialGradient id="e" gradientTransform="scale(1 .5)"><stop stop-color="blue"/><stop offset="1"/></radialGradient>
<mask id="m"><rect width="60" height="60" fill="url(#l)"/></mask>
<clipPath id="c"><circle cx="30" cy="30" r="25"/><text y="50" font-size="40">x</text></clipPath>
<marker id="k" markerWidth="4" markerHeight="4"><path d="M0 0h4v4z"/></marker>
<filter id="f"><feImage xlink:href="#q"/><feTurbulence baseFrequency=".1" result="t"/><feComposite in2="SourceGraphic" operator="in"/></filter></defs>
<g mask="url(#m)" clip-path="url(#c)"><rect id="q" class="a" width="40" height="40"/><rect mask="url(#m)" x="9" width="40" height="40" fill="url(#e)"/></g>
<path d="M1 1L50 9" stroke="url(#l)" stroke-dasharray="3" marker-end="url(#k)"/><text y="20" filter="url(#f)">text</text>
<image width="20" height="20" href="data:image/svg+xml,&lt;svg xmlns='http://www.w3.org/2000/svg'>&lt;rect width='9' height='9' mask='url(%23m)'/>&lt;/svg>"/>
<image x="30" width="20" height="20" href="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="/></svg>`
	root, err := ParseElement(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Build(root, &Options{Fonts: testFonts(t)})
	if err != nil {
		t.Fatal(err)
	}
	want := doc.Rasterize(80, 80).Pix
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if !slices.Equal(doc.Rasterize(80, 80).Pix, want) {
				t.Error("another picture of the same document")
			}
		}()
		go func() {
			defer wg.Done()
			d, err := Build(root, &Options{Fonts: testFonts(t)})
			if err != nil || !slices.Equal(d.Rasterize(80, 80).Pix, want) {
				t.Errorf("another picture of the same tree, error %v", err)
			}
		}()
	}
	wg.Wait()
}
