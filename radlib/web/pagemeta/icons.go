package pagemeta

import "strings"

// BestIcon picks the icon to show at px by px device pixels (for
// example 16 for a 16-pixel favicon at scale 1, 32 at scale 2). It
// prefers, in order: an icon with exactly that size; a scalable one
// (sizes="any"); the smallest one larger than px; the largest one
// smaller than px; one with no declared size; the /favicon.ico
// fallback. Ties go to the icon listed first. A non-square size counts
// as its larger side. Manifest icons whose purpose does not include
// "any" (maskable or monochrome only) are skipped, since they are meant
// to be cropped or tinted. ok is false when there is no icon.
func (p *Page) BestIcon(px int) (icon Icon, ok bool) {
	const (
		exact = iota
		scalable
		larger
		smaller
		unsized
		fallback
	)
	bestRank, bestDist := fallback+1, 0
	for _, ic := range p.Icons {
		if ic.Rel == "manifest" && ic.Purpose != "" && !hasToken(ic.Purpose, "any") {
			continue
		}
		rank, dist := unsized, 0
		switch {
		case ic.Rel == "fallback":
			rank = fallback
		case ic.Scalable:
			rank = scalable
		}
		for _, s := range ic.Sizes {
			side := max(s.Width, s.Height)
			r, d := exact, 0
			switch {
			case side > px:
				r, d = larger, side-px
			case side < px:
				r, d = smaller, px-side
			}
			if r < rank || r == rank && d < dist {
				rank, dist = r, d
			}
		}
		if rank < bestRank || rank == bestRank && dist < bestDist {
			icon, ok, bestRank, bestDist = ic, true, rank, dist
		}
	}
	return icon, ok
}

func hasToken(list, tok string) bool {
	for _, f := range strings.Fields(list) {
		if f == tok {
			return true
		}
	}
	return false
}
