package emojipicker

import "git.radon.win/radon/radgo/radlib/unicode/emoji"

// maxEmojiBytes bounds the length of a recent entry worth looking up:
// longer than every RGI emoji in any qualification (the longest is
// under 40 bytes).
const maxEmojiBytes = 64

// recentList is the most-recently-used list, most recent first, of the
// exact emoji picked (skin tone variants included). max is its bound; 0
// turns it off.
type recentList struct {
	max   int
	items []*emoji.Emoji
}

// set replaces the list with list, which is untrusted (an app's
// settings file): only its first max entries are read, each must be
// exactly one RGI emoji (any qualification; components are dropped),
// and repeats are dropped.
func (r *recentList) set(list []string) {
	r.items = r.items[:0]
	if r.max <= 0 {
		return
	}
	seen := map[*emoji.Emoji]bool{}
	for _, s := range list[:min(len(list), r.max)] {
		if len(s) == 0 || len(s) > maxEmojiBytes {
			continue
		}
		e := emoji.Lookup(s)
		if e == nil || seen[e] || isComponent(e) {
			continue
		}
		seen[e] = true
		r.items = append(r.items, e)
	}
}

// add moves e to the front, cutting the list to max. It reports whether
// the list changed.
func (r *recentList) add(e *emoji.Emoji) bool {
	if r.max <= 0 || e == nil || isComponent(e) {
		return false
	}
	if len(r.items) > 0 && r.items[0] == e {
		return false
	}
	out := make([]*emoji.Emoji, 0, min(len(r.items)+1, r.max))
	out = append(out, e)
	for _, x := range r.items {
		if x != e && len(out) < r.max {
			out = append(out, x)
		}
	}
	r.items = out
	return true
}

// strings returns the list as fully-qualified emoji strings, a copy.
func (r *recentList) strings() []string {
	out := make([]string, len(r.items))
	for i, e := range r.items {
		out[i] = e.String()
	}
	return out
}

// isComponent reports whether e is a skin tone or hair component, not
// an emoji to insert on its own.
func isComponent(e *emoji.Emoji) bool {
	g := e.Group()
	return g != nil && g.Name() == componentGroup
}
