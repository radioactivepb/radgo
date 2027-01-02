package codec

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// The filters for groups of edges do the same as those in Go, and nothing to
// samples of pieces that are not filtered.
func TestEdges(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const stride = 64
	for n := range 6000 {
		f := EdgeFilter(n % 3)
		bitDepth := 8 + 2*(n/3%3)
		e := NewEdgeDepth(bitDepth)
		up := bitDepth - 8
		top := 1<<bitDepth - 1
		pix := make([]uint16, 40*stride+ReadMargin)
		// Blocks with steps small enough for the wide filters, or noise.
		base, rough := r.IntN(top), 1+r.IntN(1<<r.IntN(bitDepth+1))
		for i := range pix {
			v := base + r.IntN(rough)
			if i%stride >= 16 || i/stride >= 16 {
				v += r.IntN(8 << up)
			}
			pix[i] = uint16(min(top, v))
		}
		edges := make([]Edge, 2*EdgeGroup)
		for i := range edges {
			lvl := r.IntN(64)
			width := r.IntN(4)
			if f == AV1Chroma {
				width = min(width, 2)
			}
			if width != 0 {
				limit := max(1, lvl>>r.IntN(3))
				edges[i] = NewEdge(width, limit<<up, (2*(lvl+2)+limit)<<up, lvl>>4<<up)
			}
		}
		for _, along := range []int{1, stride} {
			got, want := slices.Clone(pix), slices.Clone(pix)
			const pos = 8*stride + 16
			var step int
			if along == 1 {
				step = stride
				f.Above(got, pos, stride, edges[:EdgeGroup*2], &e)
			} else {
				step = 1
				f.Left(got, pos, stride, edges[:EdgeGroup], &e)
			}
			count := 2
			if along != 1 {
				count = 1
			}
			for g := range count {
				f.slow(want, pos+g*wordLanes*along, step, along, (*edgeGroup)(edges[g*EdgeGroup:]), &e)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("filter %d, %d bits, along %d: sample %d, %d is %d, not %d; edges %x", f, bitDepth, along, i%stride, i/stride, got[i], want[i], edges)
				}
			}
		}
	}
}
