package video

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// Interlaced frames hold two pictures, called fields. One is shown at a time,
// and the rows of the other are made up, in each plane, of
//
//	9/16 of the two rows next to it, and -1/16 of the next two of the field,
//	4/16 of what the row itself has, and -2/16 of the other field's next two.
//
// The first line is a cubic interpolation and would do alone. The second adds
// the fine detail that the other field saw in this place: what doesn't move
// stays sharp and doesn't flicker. Where something moves the rows of the other
// field are wrong, but all of them in the same way, and the three cancel out.
// So nothing has to find out what moves. The numbers come from comparing many
// with films whose missing rows were known; see TestDeinterlaceQuality.
//
// The shaders of radui/gfx/gpu do the same.

// fewestRows is how many rows a plane needs, so that there are three on one
// side of each.
const fewestRows = 6

// rows returns which rows the frame shows: 0 for all, 1 for the even ones, 2
// for the odd ones.
func (f *Frame) rows() int {
	if !f.Interlaced || !f.Format.Valid() {
		return 0
	}
	if _, n := f.Format.PlaneSize(f.Format.Planes()-1, f.Width, f.Height); n < fewestRows {
		return 0
	}
	if f.TopFirst != f.Later {
		return 1
	}
	return 2
}

// Split makes an interlaced frame two, one for each of its pictures, for video
// that moves as smoothly as it was filmed. f keeps the earlier one and the first
// half of its Duration, and the frame returned has the later one and the rest.
// Each has to be released. They share the samples, also on the graphics card.
//
// Of a frame that isn't interlaced, or was split, it returns nil. Call it before
// others have the frame.
func (f *Frame) Split() *Frame {
	if !f.Interlaced || f.Later || f.whole != nil {
		return nil
	}
	half := f.Duration / 2
	g := &Frame{
		Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
		Format: f.Format, Planes: f.Planes, Stride: f.Stride, Color: f.Color, Chroma: f.Chroma,
		Time: f.Time + half, Duration: f.Duration - half,
		Interlaced: true, TopFirst: f.TopFirst, Later: true, whole: f,
	}
	f.Duration = half
	f.Retain()
	g.OnRelease = func(*Frame) { f.Release() }
	if f.OnLoad != nil {
		g.OnLoad = func(g *Frame) error {
			err := f.Load()
			g.Planes, g.Stride = f.Planes, f.Stride
			return err
		}
	}
	return g
}

// beside returns the row d away from y of a plane of h rows, or the one as far
// away on the other side if there is none.
func beside(y, d, h int) int {
	if k := y + d; k >= 0 && k < h {
		return k
	}
	return y - d
}

// madeUp is how many bits after the point the rows have that fillRow makes of
// samples with this layout: as many as 16 bits have room for. Those of P010 end
// in zeros, so that nothing is lost.
func madeUp(f Format) uint {
	if f == P010 {
		return 0
	}
	return 4
}

// fillRow makes up row y of q, for dst, which has the samples of a row from the
// first to the last, with bits after the point.
func (q *plane) fillRow(dst []uint16, y int, bits uint) {
	row := func(d int) []byte { return q.pix[beside(y, d, q.h)*q.stride:] }
	a, b, c, d, e, g, h := row(-1), row(1), row(-3), row(3), row(0), row(-2), row(2)
	n := len(dst)
	if q.wide {
		r := [7][]uint16{wide(a, n), wide(b, n), wide(c, n), wide(d, n), wide(e, n), wide(g, n), wide(h, n)}
		done := 0
		if vectors {
			done = codec.FillWords(dst, &r, 4-bits)
		}
		fill(dst, &r, done, 1<<16-1, 4-bits)
		return
	}
	r := [7][]byte{a[:n], b[:n], c[:n], d[:n], e[:n], g[:n], h[:n]}
	done := 0
	if vectors { // bits is 4 here
		done = codec.FillBytes(dst, &r)
	}
	fill(dst, &r, done, 1<<8-1, 4-bits)
}

// fill makes up dst from the sample done on.
func fill[T byte | uint16](dst []uint16, r *[7][]T, done int, most int32, down uint) {
	n := len(dst)
	a, b, c, d, e, g, h := r[0][:n], r[1][:n], r[2][:n], r[3][:n], r[4][:n], r[5][:n], r[6][:n]
	// What is above the samples of 12 bits has to stay within 16 as well.
	most = min(most<<4, (1<<16-1)<<down)
	for x := done; x < n; x++ {
		v := 9*(int32(a[x])+int32(b[x])) - int32(c[x]) - int32(d[x]) + 4*int32(e[x]) - 2*(int32(g[x])+int32(h[x]))
		dst[x] = uint16(min(max(v, 0), most) >> down)
	}
}
