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

// Children returns an iterator over the child elements. The loop may edit the
// tree: it goes on with the children that were there at its start and still
// are.
func (e *Element) Children() iter.Seq[*Element] {
	return func(yield func(*Element) bool) {
		for _, c := range e.childList() {
			if c.parent == e && !yield(c) {
				return
			}
		}
	}
}

func (e *Element) childList() []*Element {
	if e.children == 0 {
		return nil
	}
	list := make([]*Element, 0, e.children)
	for c := range e.kids() {
		list = append(list, c)
	}
	return list
}

// kids is Children for a tree that nobody edits meanwhile.
func (e *Element) kids() iter.Seq[*Element] {
	return func(yield func(*Element) bool) {
		for it := e.first; it != nil; it = it.next {
			if it.child != nil && !yield(it.child) {
				return
			}
		}
	}
}

// Content returns an iterator over the child elements and the text between
// them, in document order. The loop may edit the tree, as with Children.
func (e *Element) Content() iter.Seq[Content] {
	return func(yield func(Content) bool) {
		var list []Content
		for it := e.first; it != nil; it = it.next {
			list = append(list, Content{Text: it.text, Child: it.child})
		}
		for _, c := range list {
			if (c.Child == nil || c.Child.parent == e) && !yield(c) {
				return
			}
		}
	}
}

// All returns an iterator over the descendants of e (not e itself) in
// document order. The loop may edit the tree: each element's children are
// those that were there when the loop came to it and still are. So an
// element that the loop removes is still followed by its children, and what
// it adds there isn't visited.
func (e *Element) All() iter.Seq[*Element] {
	return func(yield func(*Element) bool) {
		type frame struct {
			e    *Element
			rest []*Element
		}
		stack := []frame{{e, e.childList()}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if len(f.rest) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			c := f.rest[0]
			f.rest = f.rest[1:]
			if c.parent != f.e {
				continue
			}
			next := frame{c, c.childList()}
			if !yield(c) {
				return
			}
			stack = append(stack, next)
		}
	}
}

// AppendChild adds c as the last child of e. It panics if c has a parent
// already, or if e is c or inside it.
func (e *Element) AppendChild(c *Element) { e.insertChild("AppendChild", c, nil) }

// InsertBefore adds c as a child of e in front of its child ref, or as the
// last one if ref is nil. It panics where AppendChild does, and if ref isn't
// a child of e.
func (e *Element) InsertBefore(c, ref *Element) {
	if ref == nil {
		e.insertChild("InsertBefore", c, nil)
		return
	}
	if ref.parent != e {
		panic("svg: InsertBefore called with a reference that is not a child")
	}
	e.insertChild("InsertBefore", c, &ref.at)
}

func (e *Element) insertChild(method string, c *Element, before *item) {
	if c.parent != nil {
		panic("svg: " + method + " called with an element that has a parent")
	}
	if c == e || c.children > 0 {
		for p := e; p != nil; p = p.parent {
			if p == c {
				panic("svg: " + method + " called with the element itself or one around it")
			}
		}
	}
	c.parent = e
	c.at.child = c
	e.children++
	e.insert(&c.at, before)
}

// insert puts it in front of before, or last if that is nil.
func (e *Element) insert(it, before *item) {
	it.next, it.prev = before, e.last
	if before != nil {
		it.prev = before.prev
		before.prev = it
	} else {
		e.last = it
	}
	if it.prev != nil {
		it.prev.next = it
	} else {
		e.first = it
	}
}

// RemoveChild removes c, a child of e, which can then be added elsewhere. It
// panics if c isn't a child of e.
func (e *Element) RemoveChild(c *Element) {
	if c.parent != e {
		panic("svg: RemoveChild called with an element that is not a child")
	}
	it := &c.at
	if it.prev != nil {
		it.prev.next = it.next
	} else {
		e.first = it.next
	}
	if it.next != nil {
		it.next.prev = it.prev
	} else {
		e.last = it.prev
	}
	e.children--
	c.parent, c.at = nil, item{}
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
		e.insert(&item{text: text}, nil)
	}
}

// SetText replaces what e holds, its children included, by text, which may
// be "".
func (e *Element) SetText(text string) {
	for _, c := range e.childList() {
		e.RemoveChild(c)
	}
	e.first, e.last = nil, nil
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
		for it := j.from.first; it != nil; it = it.next {
			if it.child == nil {
				j.to.AppendText(it.text)
				continue
			}
			n := clone(it.child)
			j.to.AppendChild(n)
			todo = append(todo, job{it.child, n})
		}
	}
	return root
}
