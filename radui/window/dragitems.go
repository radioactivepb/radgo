package window

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file plans the pasteboard items of a drag out of a macOS window.
// It has no build tag so its tests run everywhere; dnd_darwin.go builds
// the NSPasteboardItems from the plan.

// Pasteboard types (UTIs) of a URL.
const (
	utiFileURL = "public.file-url"
	utiURL     = "public.url"
)

// dragItem is one pasteboard item of a drag.
type dragItem struct {
	// url is one URI of the drag's text/uri-list, "" for none.
	url string
	// data is what StartDrag was given in its other types, by MIME
	// type. Only the first item has it.
	data map[string][]byte
}

// dragItems splits the data given to StartDrag into pasteboard items. A
// pasteboard holds one URL per item, so every URI of a text/uri-list
// gets an item of its own: written as one value, the whole list with its
// line ends is no URL any app can open, and several files could never
// arrive (#266). The other types go on the first item. The result is
// empty when there is nothing to drag.
func dragItems(data map[string][]byte) []dragItem {
	rest := map[string][]byte{}
	var uris []string
	seen := map[string]bool{}
	for mime, bs := range data {
		if isURIList(mime) {
			// The list may be given under two spellings of the type.
			for _, u := range uriListURIs(bs) {
				if !seen[u] {
					seen[u] = true
					uris = append(uris, u)
				}
			}
		} else {
			rest[mime] = bs
		}
	}
	if len(uris) == 0 {
		if len(rest) == 0 {
			return nil
		}
		return []dragItem{{data: rest}}
	}
	items := make([]dragItem, len(uris))
	for i, u := range uris {
		items[i].url = u
	}
	items[0].data = rest
	return items
}

// dragImage picks the image among the types a drag offers: the one shown
// under the pointer, and written to a file when the drag has no file of
// its own. PNG goes first, then the other types in alphabetical order.
// "" when there is none.
func dragImage(data map[string][]byte) string {
	best := ""
	for mime, bs := range data {
		base, _, _ := strings.Cut(strings.ToLower(mime), ";")
		base = strings.TrimSpace(base)
		if len(bs) == 0 || !strings.HasPrefix(base, "image/") {
			continue
		}
		if base == "image/png" {
			return mime
		}
		if best == "" || mime < best {
			best = mime
		}
	}
	return best
}

// byCanonicalName returns the types of data in a fixed order, the usual
// names of plain text first: of several names for one type, the first that
// is there counts.
func byCanonicalName(data map[string][]byte) []string {
	return slices.SortedFunc(maps.Keys(data), func(a, b string) int {
		rank := func(m string) int {
			switch {
			case m == "text/plain;charset=utf-8":
				return 0
			case strings.HasPrefix(m, "text/plain"):
				return 1
			case m == "UTF8_STRING":
				return 2
			}
			return 3 // STRING and TEXT may not be UTF-8
		}
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
	})
}

// dragLine is the text shown under the pointer for an item with no
// picture of its own: the first line of its plain text that is not blank,
// or its link, cut short. "" when it has neither.
func dragLine(it dragItem) string {
	const most = 40 // characters
	text := it.url
	for _, mime := range byCanonicalName(it.data) {
		base, _, _ := strings.Cut(strings.ToLower(mime), ";")
		if strings.TrimSpace(base) == "text/plain" && utf8.Valid(it.data[mime]) {
			text = string(it.data[mime])
			break
		}
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line))
	n := 0
	for i := range line {
		if n++; n > most {
			return strings.TrimSpace(line[:i]) + "…"
		}
	}
	return line
}

// dragPictureSize fits a picture of w by h points into the space a
// picture under the pointer may take. It never makes one larger.
func dragPictureSize(w, h float64) (float64, float64) {
	const most = 160
	k := min(1, most/max(w, h))
	return max(1, w*k), max(1, h*k)
}

// isURIList reports whether mime is text/uri-list, with or without
// parameters.
func isURIList(mime string) bool {
	base, _, _ := strings.Cut(mime, ";")
	return strings.EqualFold(strings.TrimSpace(base), "text/uri-list")
}

// uriListURIs returns the URIs of a text/uri-list (RFC 2483): one per
// line, lines ending in CRLF (a bare LF is taken too), lines that start
// with "#" being comments.
func uriListURIs(list []byte) []string {
	var out []string
	for line := range strings.SplitSeq(string(list), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		out = append(out, line)
	}
	return out
}

// urlPasteboardType is the pasteboard type a URI is written as: a file
// URL for "file:", which Finder and other apps take as a file, and a
// plain URL for every other scheme.
func urlPasteboardType(uri string) string {
	if len(uri) >= 5 && strings.EqualFold(uri[:5], "file:") {
		return utiFileURL
	}
	return utiURL
}
