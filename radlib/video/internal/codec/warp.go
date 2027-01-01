package codec

// WarpFilterCount is the number of filters that AV1 warps with.
const WarpFilterCount = 193

// WarpParams says how Warp filters a block. The vector code knows where its
// fields are.
//
// A position picks the filter Filters[position>>10]. The first pass starts at
// X and goes on by Alpha from one column to the next and by Beta from one row
// to the next; the second pass does the same with Y, Gamma and Delta.
type WarpParams struct {
	Filters *[WarpFilterCount][8]int16

	X, Alpha, Beta  int32
	Y, Gamma, Delta int32

	Round0, Shift0 int32 // of the first pass
	Round1, Shift1 int32 // of the second
	Lo, Hi         int32 // the bounds of a sample, within 16 bits
}

// warpGo is the two passes of AV1's warp filter (7.11.3.5) over one block of
// 8x8 samples. The first filters 15 rows of 15 samples from src along the
// rows, the second what that gives down the columns:
//
//	im[y][x]  = (sum of f[k]*src[y*ss+x+k] + Round0) >> Shift0
//	dst[y][x] = clip(Lo, Hi, (sum of g[k]*im[y+k][x] + Round1) >> Shift1)
//
// where f and g are the filters of the positions of each sample, and im holds
// signed 16-bit numbers.
func warpGo(dst []uint16, ds int, src []uint16, ss int, p *WarpParams) {
	var im [15][8]int32
	shift0, shift1 := uint(p.Shift0)&31, uint(p.Shift1)&31
	for y := range im {
		row := src[y*ss:][:15]
		pos := p.X + int32(y)*p.Beta
		for x := range im[y] {
			f := &p.Filters[pos>>10]
			pos += p.Alpha
			q := row[x:][:8]
			s := int32(f[0])*int32(q[0]) + int32(f[1])*int32(q[1]) + int32(f[2])*int32(q[2]) + int32(f[3])*int32(q[3]) +
				int32(f[4])*int32(q[4]) + int32(f[5])*int32(q[5]) + int32(f[6])*int32(q[6]) + int32(f[7])*int32(q[7])
			im[y][x] = (s + p.Round0) >> shift0
		}
	}
	for y := range 8 {
		d := dst[y*ds:][:8]
		pos := p.Y + int32(y)*p.Delta
		for x := range d {
			f := &p.Filters[pos>>10]
			pos += p.Gamma
			s := int32(0)
			for k := range f {
				s += int32(f[k]) * im[y+k][x]
			}
			d[x] = uint16(max(p.Lo, min(p.Hi, (s+p.Round1)>>shift1)))
		}
	}
}

// warpInTable reports whether every position of a pass picks a filter that
// there is: the positions are pos + x*col + y*row for 8 columns and the given
// number of rows. Vector code has no bounds checks of its own.
func warpInTable(pos, col, row int32, rows int) bool {
	c, r := 7*int64(col), int64(rows-1)*int64(row)
	lo := int64(pos) + min(0, c) + min(0, r)
	hi := int64(pos) + max(0, c) + max(0, r)
	return lo >= 0 && hi < WarpFilterCount<<10
}

func (p *WarpParams) inTable() bool {
	return warpInTable(p.X, p.Alpha, p.Beta, 15) && warpInTable(p.Y, p.Gamma, p.Delta, 8)
}
