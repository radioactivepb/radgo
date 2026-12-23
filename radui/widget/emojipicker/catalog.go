package emojipicker

import "git.radon.win/radon/radgo/radlib/unicode/emoji"

// section is one titled run of tiles in the grid.
type section struct {
	title  string
	recent bool           // the recent section
	group  *emoji.Group   // the group it shows; nil for recent
	items  []*emoji.Emoji // base emoji; for recent, the exact emoji used
}

// componentGroup is the emoji-test.txt group of skin tone and hair
// components, which pickers leave out.
const componentGroup = "Component"

// pickGroups returns the emoji groups a picker offers, in CLDR order:
// all but the components.
func pickGroups() []*emoji.Group {
	var gs []*emoji.Group
	for _, g := range emoji.Groups() {
		if g.Name() != componentGroup {
			gs = append(gs, g)
		}
	}
	return gs
}

// buildSections returns the grid's sections: the recent emoji that f
// offers, if any, then each group with the base emoji f offers. Empty
// sections are left out. str must be filled.
func buildSections(str *Strings, f *filter, recent []*emoji.Emoji) []section {
	var secs []section
	var rs []*emoji.Emoji
	for _, e := range recent {
		if f.ok(e) {
			rs = append(rs, e)
		}
	}
	if len(rs) > 0 {
		secs = append(secs, section{title: str.Recent, recent: true, items: rs})
	}
	for _, g := range pickGroups() {
		var items []*emoji.Emoji
		for _, e := range g.Emoji() {
			if f.ok(e) {
				items = append(items, e)
			}
		}
		if len(items) > 0 {
			secs = append(secs, section{title: str.group(g.Name()), group: g, items: items})
		}
	}
	return secs
}

// search returns the base emoji that match q in a's locale and that f
// offers, best match first. a must not be nil.
func search(a *emoji.Annotations, q string, f *filter) []*emoji.Emoji {
	var out []*emoji.Emoji
	for _, e := range a.Search(q, 0) {
		if f.ok(e) {
			out = append(out, e)
		}
	}
	return out
}

// variants returns the choices for e's variants popover: e's base, then
// its skin tone variants in CLDR order, those f offers. It returns nil
// when e has no variants f offers.
func variants(e *emoji.Emoji, f *filter) []*emoji.Emoji {
	if e == nil {
		return nil
	}
	b := e.Base()
	var out []*emoji.Emoji
	for _, v := range b.Variants() {
		if f.ok(v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	if f.ok(b) {
		out = append([]*emoji.Emoji{b}, out...)
	}
	return out
}
