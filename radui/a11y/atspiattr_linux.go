package a11y

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// AT-SPI relation numbers.
const (
	relLabelFor   uint32 = 1
	relLabelledBy uint32 = 2
)

// actionNames are t's actions by their AT-SPI names. A link's click is
// "jump", as GTK's and Firefox's links have it: Orca says a link that
// takes no focus and has no jump as static text (#468). A link in a
// text has it also when it can't be followed; doing it then fails.
func (a *Adapter) actionNames(t target) []string {
	if t.root {
		return nil
	}
	var out []string
	for _, ac := range t.n.Actions {
		if ac == Click && t.n.Role == RoleLink {
			out = append(out, "jump")
		} else {
			out = append(out, ac.String())
		}
	}
	if out == nil && t.n.Role == RoleLink {
		if _, _, ok := a.linkOf(t); ok {
			out = []string{"jump"}
		}
	}
	return out
}

// relations are t's relations, as GetRelationSet returns them.
//
// Orca's flat review leaves out an object that is the label for another
// one it shows. A link is marked as the label for the text it is in, so
// that its words are read once, with the text, while object navigation
// still finds the link (#468); in a list item named by its check box,
// for that box. A label is left alone, as Orca does not
// look inside one, and so is a link whose words are not all in the
// text, such as a picture there as U+FFFC.
//
// A check box and the text that names it are related both ways, as a
// label and its control.
func (a *Adapter) relations(t target) []any {
	out := []any{}
	add := func(kind uint32, id uint64) {
		out = append(out, []any{kind, []any{a.ref(t.win, id)}})
	}
	if t.root {
		return out
	}
	switch t.n.Role {
	case RoleLink:
		tx, l, ok := a.linkOf(t)
		if !ok || strings.ContainsRune(tx.Value[l.start:l.end], '\uFFFC') {
			break
		}
		id, p, _ := t.parent()
		if p.Role == RoleLabel && p.Name != "" {
			break
		}
		// Orca drops a list item that has a child of the same name, such
		// as a task's check box, which then stands for the item's text.
		if box, ok := captioned(target{win: t.win, w: t.w, n: p}); ok {
			id = box
		}
		add(relLabelFor, id)
	case RoleCheckBox:
		if id, ok := captionOf(t); ok {
			add(relLabelledBy, id)
		}
	case RoleLabel:
		// A list item is not related to its box: Say All skips the text
		// of a label, and flat review drops the item for its box's name.
		if id, ok := captioned(t); ok {
			add(relLabelFor, id)
		}
	}
	return out
}

// captionOf returns the node whose text names the check box t: the list
// item the box is in, or else the label that follows the box, if its
// text is the box's name.
func captionOf(t target) (uint64, bool) {
	id, p, ok := t.parent()
	if !ok || t.n.Name == "" {
		return 0, false
	}
	if p.Role == RoleListItem && p.Text != nil && p.Text.Value == t.n.Name {
		return id, true
	}
	i := slices.Index(p.Children, t.n.ID)
	if i < 0 || i+1 >= len(p.Children) {
		return 0, false
	}
	n := t.w.tree.Nodes[p.Children[i+1]]
	if n == nil || n.Role != RoleLabel || n.Name != t.n.Name {
		return 0, false
	}
	return n.ID, true
}

// captioned returns the check box that t's text names (captionOf).
func captioned(t target) (uint64, bool) {
	// A list item holds its box, and a label follows its own.
	near := t.n.Children
	if t.n.Role == RoleLabel {
		near = nil
		if _, p, ok := t.parent(); ok {
			if i := slices.Index(p.Children, t.n.ID); i > 0 {
				near = p.Children[i-1 : i]
			}
		}
	}
	for _, c := range near {
		n := t.w.tree.Nodes[c]
		if n == nil || n.Role != RoleCheckBox {
			continue
		}
		box := target{win: t.win, w: t.w, n: n}
		if id, ok := captionOf(box); ok && id == t.n.ID {
			return c, true
		}
	}
	return 0, false
}

// attrs are the AT-SPI text attributes of a run, by ATK's names. Heading
// levels and list and quote blocks have no attribute there.
func (r TextRun) attrs() map[string]any {
	m := map[string]any{}
	if r.Attrs&TextBold != 0 {
		m["weight"] = "700"
	}
	if r.Attrs&TextItalic != 0 {
		m["style"] = "italic"
	}
	if r.Attrs&TextStrikethrough != 0 {
		m["strikethrough"] = "true"
	}
	if r.Attrs&TextCode != 0 {
		m["family-name"] = "monospace"
	}
	if r.Attrs&TextMisspelled != 0 {
		m["invalid"] = "spelling"
	}
	return m
}

// attributeRun returns the attributes at character offset at of tx, and
// the characters they cover.
func attributeRun(tx *Text, at int) (map[string]any, int32, int32) {
	s := tx.Value
	r := textSpan(tx, bytesAt(s, at))
	start := runes(s, r.Start)
	return r.attrs(), int32(start), int32(start + utf8.RuneCountInString(s[r.Start:max(r.Start, r.End)]))
}

// hypertext answers the Hypertext interface of a text with links.
// Its pictures are not listed: for a native program Orca (46.1, 51.0)
// says "link" after every entry, whatever its role, and does not say a
// picture's name for one. A picture's own Hyperlink has its place.
func (a *Adapter) hypertext(t target, member string, vs []any) (string, []any, bool) {
	tx := t.n.Text
	links := textLinks(tx)
	switch member {
	case "GetNLinks":
		return "i", []any{int32(len(links))}, true
	case "GetLink":
		i := int(arg[int32](vs, 0))
		if i < 0 || i >= len(links) {
			return "(so)", []any{a.nullRef()}, true
		}
		return "(so)", []any{a.ref(t.win, links[i].id)}, true
	case "GetLinkIndex":
		at := bytesAt(tx.Value, max(0, int(arg[int32](vs, 0))))
		return "i", []any{int32(slices.IndexFunc(links, func(l textPart) bool { return l.start <= at && at < l.end }))}, true
	}
	return "", nil, false
}

// linkOf returns the place of the link or picture that node t is, in its
// parent's text.
func (a *Adapter) linkOf(t target) (tx *Text, l textPart, ok bool) {
	if t.root || t.n.Role != RoleLink && t.n.Role != RoleImage {
		return nil, l, false
	}
	_, p, found := t.parent()
	if !found || p == nil || p.Text == nil {
		return nil, l, false
	}
	for _, l := range textParts(p.Text) {
		if l.id == t.n.ID {
			return p.Text, l, true
		}
	}
	return nil, l, false
}

// hyperlink answers the Hyperlink interface of a link or picture in a
// text.
func (a *Adapter) hyperlink(t target, member string, vs []any) (string, []any, bool) {
	switch member {
	case "GetObject":
		if arg[int32](vs, 0) != 0 {
			return "(so)", []any{a.nullRef()}, true
		}
		return "(so)", []any{a.ref(t.win, t.n.ID)}, true
	case "GetIndexRange": // what libatspi calls for the two properties
		tx, l, ok := a.linkOf(t)
		if !ok {
			return "", nil, false
		}
		return "ii", []any{int32(runes(tx.Value, l.start)), int32(runes(tx.Value, l.end))}, true
	case "GetURI":
		uri := "" // a picture leads nowhere
		if t.n.Role == RoleLink {
			uri = t.n.Description
		}
		return "s", []any{uri}, true
	case "IsValid":
		return "b", []any{true}, true
	}
	return "", nil, false
}
