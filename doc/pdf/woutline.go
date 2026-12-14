package pdf

// OutlineItem is an entry in a document's outline (the bookmarks a
// viewer shows beside the pages), usually one per heading. Make
// top-level entries with Writer.AddOutline and nested ones with Add. An
// OutlineItem belongs to its Writer and is used from the Writer's
// goroutine.
type OutlineItem struct {
	// Title is the text shown for the entry.
	Title string
	// Dest is where the entry leads.
	Dest Dest
	// Closed shows the entry collapsed, hiding its children, when the
	// document opens.
	Closed bool

	w        *Writer
	children []*OutlineItem
}

// AddOutline adds a top-level outline entry. Entries appear in the order
// they are added.
func (w *Writer) AddOutline(title string, dest Dest) *OutlineItem {
	return w.outline.Add(title, dest)
}

// Add adds a child entry under o and returns it.
func (o *OutlineItem) Add(title string, dest Dest) *OutlineItem {
	c := &OutlineItem{Title: title, Dest: dest, w: o.w}
	o.children = append(o.children, c)
	return c
}

// visible counts the descendants shown when o is open.
func (o *OutlineItem) visible() int {
	n := 0
	for _, c := range o.children {
		n++
		if !c.Closed {
			n += c.visible()
		}
	}
	return n
}

// writeOutline writes the outline tree and returns the root's reference,
// or nil when there are no entries.
func (w *Writer) writeOutline() Object {
	if len(w.outline.children) == 0 {
		return nil
	}
	root := w.alloc()
	first, last := w.writeOutlineKids(w.outline, root)
	w.writeObject(root, Dict{"Type": Name("Outlines"), "First": first, "Last": last, "Count": w.outline.visible()})
	return root
}

func (w *Writer) writeOutlineKids(o *OutlineItem, parent Ref) (first, last Ref) {
	refs := make([]Ref, len(o.children))
	for i := range refs {
		refs[i] = w.alloc()
	}
	for i, c := range o.children {
		d := Dict{"Title": textString(c.Title), "Parent": parent}
		if c.Dest.Page != nil && c.Dest.Page.w == w {
			d["Dest"] = c.Dest.array()
		}
		if i > 0 {
			d["Prev"] = refs[i-1]
		}
		if i+1 < len(refs) {
			d["Next"] = refs[i+1]
		}
		if len(c.children) > 0 {
			f, l := w.writeOutlineKids(c, refs[i])
			d["First"], d["Last"] = f, l
			// A closed entry's count is negated: the number of entries
			// opening it would show.
			n := c.visible()
			if c.Closed {
				n = -n
			}
			d["Count"] = n
		}
		w.writeObject(refs[i], d)
	}
	return refs[0], refs[len(refs)-1]
}
