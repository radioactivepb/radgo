package a11y

import (
	"slices"
	"unicode/utf8"
)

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
