package theora

// The specification counts rows from the bottom. Here the rows of blocks do
// so too, as the order of blocks in a packet and their prediction depend on it.
// The rows of samples in memory count from the top, as everywhere else.

// layout is where the blocks of a frame are. It depends on the headers only.
type layout struct {
	planes [3]planeLayout
	// macroblocks are in the order of the stream, with the column and the row,
	// in macroblocks.
	macroblocks [][2]uint16
	columns     int // of macroblocks
}

// planeLayout is the part of a plane. A block has a number for its place in
// arrays that have a border of one block at the left, right and bottom, so
// that every block has the neighbours that its prediction looks at.
type planeLayout struct {
	columns, rows int // of blocks
	step          int // from a block to the one above it
	// blocks has the number of each block, in the order of the stream. supers
	// has for each superblock where its blocks end there.
	blocks []int32
	supers []int32
}

// place returns the number of a block.
func (p *planeLayout) place(column, row int) int { return (row+1)*p.step + column + 1 }

// hilbert is the order of the blocks in a superblock: column and row (2.3).
var hilbert = [16][2]uint8{
	{0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 2}, {0, 3}, {1, 3}, {1, 2},
	{2, 2}, {2, 3}, {3, 3}, {3, 2}, {3, 1}, {2, 1}, {2, 0}, {3, 0},
}

// hilbertMacro is that of the macroblocks (2.4).
var hilbertMacro = [4][2]uint8{{0, 0}, {0, 1}, {1, 1}, {1, 0}}

func newLayout(in *info) *layout {
	l := &layout{columns: in.codedWidth / 16}
	subX, subY := in.subsampling()
	for i := range l.planes {
		p := &l.planes[i]
		p.columns, p.rows = in.codedWidth/8, in.codedHeight/8
		if i > 0 {
			p.columns, p.rows = p.columns>>subX, p.rows>>subY
		}
		p.step = p.columns + 2
		p.blocks = make([]int32, 0, p.columns*p.rows)
		p.supers = make([]int32, 0, ((p.columns+3)/4)*((p.rows+3)/4))
		for y := 0; y < p.rows; y += 4 {
			for x := 0; x < p.columns; x += 4 {
				for _, at := range hilbert {
					if c, r := x+int(at[0]), y+int(at[1]); c < p.columns && r < p.rows {
						p.blocks = append(p.blocks, int32(p.place(c, r)))
					}
				}
				p.supers = append(p.supers, int32(len(p.blocks)))
			}
		}
	}
	w, h := in.codedWidth/16, in.codedHeight/16
	l.macroblocks = make([][2]uint16, 0, w*h)
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			for _, at := range hilbertMacro {
				if c, r := x+int(at[0]), y+int(at[1]); c < w && r < h {
					l.macroblocks = append(l.macroblocks, [2]uint16{uint16(c), uint16(r)})
				}
			}
		}
	}
	return l
}
