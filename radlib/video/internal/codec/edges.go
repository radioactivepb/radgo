package codec

// Edge is a piece of an edge between blocks, 4 samples along: how wide a
// filter it may have and how strong. The zero Edge isn't filtered.
type Edge uint64

// NewEdge returns an edge for filters of a width: 1 is the narrow one, 2 a wide
// one and 3, in some planes, a wider one. The limits are for the bit depth.
func NewEdge(width, limit, blimit, thresh int) Edge {
	return Edge(width)<<48 | Edge(thresh)<<32 | Edge(blimit)<<16 | Edge(limit)
}

// Width is the width that an Edge was made with.
func (e Edge) Width() int { return int(e >> 48) }

// EdgeDepth is what the filters need to know about the bit depth.
type EdgeDepth struct {
	one     int16 // the largest difference in a flat region
	lo, hi  int16 // of signed samples
	largest int16
}

func NewEdgeDepth(bitDepth int) EdgeDepth {
	return EdgeDepth{1 << (bitDepth - 8), -1 << (bitDepth - 1), 1<<(bitDepth-1) - 1, 1<<bitDepth - 1}
}

// EdgeFilter is the filters of a standard for one sort of planes.
type EdgeFilter uint8

const (
	AV1Luma EdgeFilter = iota
	AV1Chroma
	VP9Edges
)

// edgeSizes are the widths in the numbers of deblockGo.
var edgeSizes = [...][4]uint8{AV1Luma: {0, 5, 8, 14}, AV1Chroma: {0, 5, 7, 7}, VP9Edges: {0, 4, 8, 16}}

// EdgeGroup is how many pieces of an edge are filtered at once. The number of
// those that Above and Left are given is a multiple of it.
const EdgeGroup = wordLanes / 4

type edgeGroup [EdgeGroup]Edge

// widest is the largest width in a group, 0 if none is filtered.
func (g *edgeGroup) widest() int {
	var most Edge
	for _, e := range g {
		most = max(most, e)
	}
	return most.Width()
}

// Above filters the horizontal edge above the samples from pix[pos] on, in
// pieces from left to right. Samples beside the edges that are filtered may be
// written as they were, up to the end of a group of pieces.
func (f EdgeFilter) Above(pix []uint16, pos, stride int, edges []Edge, e *EdgeDepth) {
	for ; len(edges) >= EdgeGroup; edges, pos = edges[EdgeGroup:], pos+wordLanes {
		g := (*edgeGroup)(edges)
		width := g.widest()
		if width == 0 {
			continue
		}
		if !hasVectors {
			f.slow(pix, pos, stride, 1, g, e)
			continue
		}
		reach := 4
		if width > 2 {
			reach = 8
		}
		_, _ = pix[pos-reach*stride], pix[pos+(reach-1)*stride+wordLanes-1]
		switch f {
		case AV1Luma:
			av1LumaEdgeH(&pix[pos], 2*stride, &g[0], e)
		case AV1Chroma:
			av1ChromaEdgeH(&pix[pos], 2*stride, &g[0], e)
		case VP9Edges:
			vp9EdgeH(&pix[pos], 2*stride, &g[0], e)
		}
	}
}

// Left is Above for the vertical edge left of the samples from pix[pos] on,
// with its pieces from top to bottom.
func (f EdgeFilter) Left(pix []uint16, pos, stride int, edges []Edge, e *EdgeDepth) {
	for ; len(edges) >= EdgeGroup; edges, pos = edges[EdgeGroup:], pos+wordLanes*stride {
		g := (*edgeGroup)(edges)
		width := g.widest()
		if width == 0 {
			continue
		}
		if !hasVectors {
			f.slow(pix, pos, 1, stride, g, e)
			continue
		}
		reach := 4
		if width > 2 {
			reach = 8
		}
		_, _ = pix[pos-reach], pix[pos+(wordLanes-1)*stride+reach-1]
		switch f {
		case AV1Luma:
			av1LumaEdgeV(&pix[pos], 2*stride, &g[0], e)
		case AV1Chroma:
			av1ChromaEdgeV(&pix[pos], 2*stride, &g[0], e)
		case VP9Edges:
			vp9EdgeV(&pix[pos], 2*stride, &g[0], e)
		}
	}
}

func (f EdgeFilter) slow(pix []uint16, pos, step, along int, g *edgeGroup, e *EdgeDepth) {
	var l DeblockLimits
	l.one[0], l.lo[0], l.hi[0], l.top[0] = e.one, e.lo, e.hi, e.largest
	for i, edge := range g {
		if edge != 0 {
			l.Set(0, int16(edge), int16(edge>>16), int16(edge>>32))
			deblockGo(pix, pos+4*i*along, step, along, int(edgeSizes[f][edge.Width()&3]), 4, &l)
		}
	}
}
