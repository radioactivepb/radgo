package svg

import (
	"iter"
	"slices"
)

// SetAttrib sets the attribute with the given local name and namespace (""
// for none), adding it if needed.
func (e *Element) SetAttrib(space, name, value string) {
	for i := range e.attrs {
		if a := &e.attrs[i]; a.name == name && a.space == space {
			a.value = value
			return
		}
	}
	e.attrs = append(e.attrs, attribute{space, name, value})
}

// RemoveAttrib removes the attribute with the given local name and
// namespace, if there is one.
func (e *Element) RemoveAttrib(space, name string) {
	gone := func(a attribute) bool { return a.name == name && a.space == space }
	if slices.ContainsFunc(e.attrs, gone) {
		e.attrs = slices.DeleteFunc(slices.Clone(e.attrs), gone) // EachAttr may be reading them
	}
}

// Children returns an iterator over the child elements. The loop may edit
// the element: it goes on with the children that were there at its start.
func (e *Element) Children() iter.Seq[*Element] {
	return func(yield func(*Element) bool) {
		for _, c := range e.children {
			if !yield(c) {
				return
			}
		}
	}
}

// Content returns an iterator over the child elements and the text between
// them, in document order. The loop may edit the element, as with Children.
func (e *Element) Content() iter.Seq[Content] {
	return func(yield func(Content) bool) {
		for _, c := range e.content {
			if !yield(c) {
				return
			}
		}
	}
}

// All returns an iterator over the descendants of e (not e itself) in
// document order. The loop may remove the element that it is given; that
// element's children are still visited.
func (e *Element) All() iter.Seq[*Element] {
	return func(yield func(*Element) bool) {
		rest := [][]*Element{e.children}
		for len(rest) > 0 {
			l := &rest[len(rest)-1]
			if len(*l) == 0 {
				rest = rest[:len(rest)-1]
				continue
			}
			c := (*l)[0]
			*l = (*l)[1:]
			if !yield(c) {
				return
			}
			rest = append(rest, c.children)
		}
	}
}

// AppendChild adds c as the last child of e. It panics if c has a parent
// already, or if e is c or inside it.
func (e *Element) AppendChild(c *Element) {
	e.attach("AppendChild", c)
	c.index = len(e.children)
	e.children = append(e.children, c)
	e.content = append(e.content, Content{Child: c})
}

// InsertBefore adds c as a child of e in front of its child ref, or as the
// last one if ref is nil. It panics where AppendChild does, and if ref isn't
// a child of e.
func (e *Element) InsertBefore(c, ref *Element) {
	if ref == nil {
		e.AppendChild(c)
		return
	}
	if ref.parent != e {
		panic("svg: InsertBefore called with a reference that is not a child")
	}
	e.attach("InsertBefore", c)
	// The lists are copied, so that a loop over them isn't disturbed.
	i := e.contentIndex(ref)
	e.content = slices.Concat(e.content[:i], []Content{{Child: c}}, e.content[i:])
	e.children = slices.Concat(e.children[:ref.index], []*Element{c}, e.children[ref.index:])
	e.number(ref.index)
}

// attach makes e the parent of c.
func (e *Element) attach(method string, c *Element) {
	if c.parent != nil {
		panic("svg: " + method + " called with an element that has a parent")
	}
	if c == e || len(c.children) > 0 {
		for p := e; p != nil; p = p.parent {
			if p == c {
				panic("svg: " + method + " called with the element itself or one around it")
			}
		}
	}
	c.parent = e
}

// number numbers the children from the i-th on.
func (e *Element) number(i int) {
	for ; i < len(e.children); i++ {
		e.children[i].index = i
	}
}

func (e *Element) contentIndex(c *Element) int {
	return slices.IndexFunc(e.content, func(x Content) bool { return x.Child == c })
}

// RemoveChild removes c, a child of e, which can then be added elsewhere. It
// panics if c isn't a child of e.
func (e *Element) RemoveChild(c *Element) {
	if c.parent != e {
		panic("svg: RemoveChild called with an element that is not a child")
	}
	i := e.contentIndex(c)
	e.content = slices.Concat(e.content[:i], e.content[i+1:])
	i = c.index
	e.children = slices.Concat(e.children[:i], e.children[i+1:])
	e.number(i)
	c.parent, c.index = nil, 0
}

// Remove removes e from its parent, if it has one.
func (e *Element) Remove() {
	if e.parent != nil {
		e.parent.RemoveChild(e)
	}
}

// AppendText adds text after what e holds.
func (e *Element) AppendText(text string) {
	if text != "" {
		e.content = append(e.content, Content{Text: text})
	}
}

// SetText replaces what e holds, its children included, by text, which may
// be "".
func (e *Element) SetText(text string) {
	for _, c := range e.children {
		c.parent, c.index = nil, 0
	}
	e.children, e.content = nil, nil
	e.AppendText(text)
}

// Clone returns a copy of e, with all that it holds and without a parent.
func (e *Element) Clone() *Element {
	type job struct{ from, to *Element }
	clone := func(e *Element) *Element {
		return &Element{Space: e.Space, Name: e.Name, attrs: slices.Clone(e.attrs), sheets: e.sheets}
	}
	root := clone(e)
	todo := []job{{e, root}}
	for len(todo) > 0 {
		j := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, c := range j.from.content {
			if c.Child == nil {
				j.to.AppendText(c.Text)
				continue
			}
			n := clone(c.Child)
			j.to.AppendChild(n)
			todo = append(todo, job{c.Child, n})
		}
	}
	return root
}
