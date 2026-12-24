package docscan

import (
	"image"
	"math"
	"slices"
	"sort"
)

// This file follows the long lines of a drawing over the flattened image,
// to a fraction of a pixel, for findBend.

// Following strokes.
const (
	// binsLong is how many points a stroke along the whole of the
	// sheet's longer side gives.
	binsLong = 256
	// strokeMinFrac: strokes shorter than this share of the longer side
	// are not followed. It is 24 mm on an 11x17 sheet.
	strokeMinFrac = 0.055
	// strokeFill: at least this share of a stroke's length has ink that
	// is one line; the rest is crossings and the gaps of dashes.
	strokeFill = 0.7
	// strokeRough: where the middle of a stroke strays from a line over a
	// bin's length by more than this many stroke widths (their root mean
	// square), it is not one stroke that is followed there: the turns of a
	// coil end on, lettering. A wire that goes on from a coil lies to one
	// side of it, and would be taken for bent. Measured on a photo at 25 MP
	// and 3 MP: at most 0.08 and 0.12 along lines, 0.15 to 0.34 in coils.
	strokeRough = 0.13
	// strokeGapSW is the longest gap followed over, in stroke widths.
	strokeGapSW = 16.0
	// strokeMaxSW is the widest line followed.
	strokeMaxSW = 5.0
	// leanFollow is the steepest a stroke may be overall, and leanPiece
	// anywhere along it (rise over run). A fold leans a line by up to 3
	// degrees; the top of a circle is soon steeper.
	leanFollow = 0.06
	leanPiece  = 0.12
	// maxStrokes is the most strokes used along each axis, the longest.
	maxStrokes = 400
)

// longLine is a long line near horizontal or vertical as it lies in the
// flat image: at along t[i] its middle is across c[i], in flat pixels
// (pixel centres are at +0.5).
type longLine struct {
	t, c []float64
	len  float64
}

// followStrokes returns the long strokes of ink that run near the
// horizontal (or the vertical, with vert), longest first. gray, the image
// the ink was made from, places their middle to a fraction of a pixel.
func followStrokes(ink, gray *image.Gray, vert bool, sw float64) []longLine {
	return followWide(ink, gray, vert, sw, 1, int(math.Ceil(strokeMaxSW*sw)))
}

// thickFrac is the widest border, as a share of the longer side, that
// is followed to make sure that it is not bent: 8.6 mm on 11x17.
const thickFrac = 0.02

// thickStrokes returns those too wide for followStrokes, up to thickFrac
// of the sheet: thick borders.
func thickStrokes(ink, gray *image.Gray, vert bool, sw float64) []longLine {
	from := int(math.Ceil(strokeMaxSW*sw)) + 1
	return followWide(ink, gray, vert, sw, from, int(thickFrac*float64(max(ink.Rect.Dx(), ink.Rect.Dy()))))
}

// followWide returns the strokes minRun to maxRun pixels wide.
func followWide(ink, gray *image.Gray, vert bool, sw float64, minRun, maxRun int) []longLine {
	w, h := ink.Rect.Dx(), ink.Rect.Dy()
	nt, nc := w, h // along, across
	if vert {
		nt, nc = h, w
	}
	long := float64(max(w, h))
	bin := long / binsLong
	minLen := strokeMinFrac * long
	gap := int(math.Ceil(strokeGapSW * sw))
	reach := math.Max(1.5, 0.75*sw)
	rough := math.Max(0.3, strokeRough*sw)
	if float64(nt) < minLen || nc < 3 || maxRun < minRun {
		return nil
	}
	grayAt := func(t, c int) float64 {
		if vert {
			t, c = c, t
		}
		return 255 - float64(gray.Pix[c*gray.Stride+t])
	}

	type chain struct {
		first, last int     // along
		at          float64 // across, at last
		width       float64 // running mean
		n           int     // positions with ink
		// The open bin, and the closed ones.
		bin        int
		sumT, sumC float64 // along from first, across from from
		tt, tc, cc float64
		from       float64
		num        int
		t, c       []float64
	}
	flush := func(k *chain) {
		if n := float64(k.num); n > 0 && n >= bin/3 {
			mt, mc := k.sumT/n, k.sumC/n
			tt, tc, cc := k.tt/n-mt*mt, k.tc/n-mt*mc, k.cc/n-mc*mc
			if tt > 0 {
				cc -= tc * tc / tt
			}
			if cc <= rough*rough {
				k.t = append(k.t, float64(k.first)+0.5+mt)
				k.c = append(k.c, k.from+mc)
			}
		}
		k.sumT, k.sumC, k.num = 0, 0, 0
		k.tt, k.tc, k.cc = 0, 0, 0
	}
	var out []longLine
	end := func(k *chain) {
		flush(k)
		L := float64(k.last - k.first + 1)
		if L < minLen || float64(k.n) < strokeFill*L || len(k.t) < 5 {
			return
		}
		n := len(k.t)
		if math.Abs(k.c[n-1]-k.c[0]) > leanFollow*(k.t[n-1]-k.t[0]) {
			return
		}
		for i := 3; i < n; i++ {
			if math.Abs(k.c[i]-k.c[i-3]) > leanPiece*(k.t[i]-k.t[i-3]) {
				return
			}
		}
		out = append(out, longLine{k.t, k.c, L})
		if len(out) >= 4*maxStrokes {
			out = longest(out, 2*maxStrokes)
		}
	}

	// Runs of ink across, position by position along, for a strip of
	// positions at a time, so that walking down columns stays quick.
	var act []*chain
	owner := make([]*chain, nc)
	col := make([]uint8, nc)
	const strip = 32
	buf := make([]uint8, strip*nc)
	for t := range nt {
		if vert {
			copy(col, ink.Pix[t*ink.Stride:t*ink.Stride+nc])
		} else {
			if t%strip == 0 {
				for y := range nc {
					row := ink.Pix[y*ink.Stride+t : y*ink.Stride+min(nt, t+strip)]
					for i, v := range row {
						buf[i*nc+y] = v
					}
				}
			}
			copy(col, buf[t%strip*nc:(t%strip+1)*nc])
		}
		for c := 0; c < nc; {
			if col[c] >= 128 {
				c++
				continue
			}
			c0 := c
			for c < nc && col[c] < 128 {
				c++
			}
			if c-c0 < minRun || c-c0 > maxRun {
				continue
			}
			// The middle of the ink's darkness, one pixel beyond the run.
			s, m := 0.0, 0.0
			for q := max(0, c0-1); q < min(nc, c+1); q++ {
				v := grayAt(t, q)
				s += v
				m += v * (float64(q) + 0.5)
			}
			mid := float64(c0+c) / 2
			if s > 0 {
				mid = m / s
			}
			width := float64(c - c0)
			var k *chain
			best := reach
			for q := max(0, int(mid-reach)); q <= min(nc-1, int(mid+reach)); q++ {
				if o := owner[q]; o != nil && o.last < t {
					if d := math.Abs(o.at - mid); d <= best {
						k, best = o, d
					}
				}
			}
			switch {
			case k == nil:
				k = &chain{first: t, last: t, width: width, from: mid, bin: int(float64(t) / bin)}
				act = append(act, k)
			case k.n > 8 && width > 1.6*k.width+1:
				continue // a crossing, a dot or a corner
			default:
				if o := int(k.at); o >= 0 && o < nc && owner[o] == k {
					owner[o] = nil
				}
			}
			if b := int(float64(t) / bin); b != k.bin {
				flush(k)
				k.bin = b
			}
			k.last, k.at = t, mid
			k.width += (width - k.width) / math.Min(float64(k.n+1), 40)
			k.n++
			dt, dc := float64(t-k.first), mid-k.from
			k.sumT += dt
			k.sumC += dc
			k.tt += dt * dt
			k.tc += dt * dc
			k.cc += dc * dc
			k.num++
			owner[min(nc-1, max(0, int(mid)))] = k
		}
		if t%8 == 7 || t == nt-1 {
			live := act[:0]
			for _, k := range act {
				// A chain another took the place of is lost.
				o := min(nc-1, max(0, int(k.at)))
				if t-k.last <= gap && t < nt-1 && owner[o] == k {
					live = append(live, k)
					continue
				}
				if owner[o] == k {
					owner[o] = nil
				}
				end(k)
			}
			clear(act[len(live):])
			act = live
		}
	}
	return longest(out, maxStrokes)
}

// longest sorts s by length, longest first, and returns at most n.
func longest(s []longLine, n int) []longLine {
	sort.SliceStable(s, func(i, j int) bool { return s[i].len > s[j].len })
	return slices.Clone(s[:min(n, len(s))])
}

// bow is how far a stroke leaves the straight line nearest it, from side to
// side, and the line's lean. Single points far out (a corner, a blot) do not
// count.
func bow(s longLine) (ptp, lean float64) {
	n := len(s.t)
	c, w := make([]float64, n), make([]float64, n)
	for i := range c {
		c[i], w[i] = s.c[i], 1
	}
	l := throughPoints(s.t, c, w)
	for i := range c {
		c[i] -= l.a + l.b*(s.t[i]-l.m)
	}
	// The middle of each five.
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := 2; i < n-2; i++ {
		var five [5]float64
		copy(five[:], c[i-2:i+3])
		slices.Sort(five[:])
		lo, hi = math.Min(lo, five[2]), math.Max(hi, five[2])
	}
	if hi < lo {
		return 0, l.b
	}
	return hi - lo, l.b
}

// axis is the strokes along one axis of the sheet.
type axis struct {
	ss            []longLine
	along, across float64
	held          []longLine // may not come out bent, but not fitted: borders too thick or too near the edges
}

func newAxis(ss []longLine, along, across, sw float64, edges [2]longLine) *axis {
	a := &axis{along: along, across: across}
	// What runs along the very edge may be the edge of the paper itself,
	// and no evidence beside it.
	edge := 0.01 * math.Min(along, across)
	for _, s := range ss {
		if m := s.mid(); m > edge && m < across-edge {
			a.ss = append(a.ss, s)
		} else if !s.liesOn(&edges[0], 2*sw) && !s.liesOn(&edges[1], 2*sw) {
			a.held = append(a.held, s)
		}
	}
	return a
}

func (s *longLine) mid() float64 { return s.c[len(s.c)/2] }

// framed reports whether s runs along an edge of the sheet as a frame does.
func (a *axis) framed(s longLine) bool {
	m := s.mid() / a.across
	return s.len >= frameShare*a.along && (m <= frameZone || m >= 1-frameZone)
}
