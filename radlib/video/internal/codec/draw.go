package codec

// The rows that video.Frame.Draw makes on its way from the samples of a frame
// to the pixels of a screen. radlib/video has them in Go and says what each
// one computes. Here they are in vector code, for where HaveDraw is true; the
// results are the same to the last bit.
//
// Rows of sums have 32 bits an element. Where a function takes blocks, it
// reads and writes 8 elements for each, so the rows need room for whole ones.

// Column is what a point in a pixel is mixed of: the samples A and B, the
// second weighing W of 256.
type Column struct {
	A, B int32
	W    uint32
}

// pick has the columns of 8 points for vector code: four from the 16 bytes at
// each of from, which are shuffled into pairs of samples.
type pick struct {
	from    [2]int32
	shuffle [32]uint8
	weight  [16]uint16
}

// Picks are the columns of a row for ScaleRow.
type Picks struct {
	blocks []pick
	need   int // bytes of a row of samples
	words  bool
}

// Set makes p the columns cols of a row of n samples, of which each step-th
// one counts, with 16 bits each if words is set. It reports false if they are
// too far apart for vector code, or the row is too short.
func (p *Picks) Set(cols []Column, n, step int, words bool) bool {
	size := 1
	if words {
		size = 2
	}
	p.need, p.words = n*size, words
	blocks := (len(cols) + 7) / 8
	if p.need < 16 || blocks == 0 {
		return false
	}
	if cap(p.blocks) < blocks {
		p.blocks = make([]pick, blocks)
	}
	p.blocks = p.blocks[:blocks]
	for i := range p.blocks {
		b := &p.blocks[i]
		for half := range 2 {
			var four [4]Column // the last one goes on to the end of the block
			lo, hi := int(^uint(0)>>1), 0
			for k := range four {
				c := cols[min(8*i+4*half+k, len(cols)-1)]
				four[k] = c
				lo, hi = min(lo, int(c.A), int(c.B)), max(hi, int(c.A), int(c.B))
			}
			from := min(lo*step*size, p.need-16)
			if lo < 0 || (hi*step+1)*size > from+16 {
				return false
			}
			b.from[half] = int32(from)
			for k, c := range four {
				to := b.shuffle[16*half+4*k:][:4]
				x, y := int(c.A)*step*size-from, int(c.B)*step*size-from
				// 0x80 stands for a zero, as the upper half of a byte.
				to[0], to[1], to[2], to[3] = uint8(x), 0x80, uint8(y), 0x80
				if words {
					to[1], to[3] = uint8(x+1), uint8(y+1)
				}
				b.weight[8*half+2*k], b.weight[8*half+2*k+1] = uint16(256-c.W), uint16(c.W)
			}
		}
	}
	return true
}

// Colours has the numbers of ShowRow, each as often as a vector has room for.
type Colours struct {
	luma, redCr, greenCb, greenCr, blueCb [8]int32
	red, green, blue                      [4]int64
	flip                                  [8]uint32
}

// Set takes the rows for red, green and blue, each with what luma, Cb and Cr
// are multiplied by and what is added. It reports false if ShowRow can't work
// with them: luma has to count the same for all three, and red to have no Cb
// and blue no Cr.
func (c *Colours) Set(k *[3][4]int64) bool {
	if k[0][0] != k[1][0] || k[0][0] != k[2][0] || k[0][1] != 0 || k[2][2] != 0 {
		return false
	}
	for _, r := range k {
		for _, v := range r[:3] {
			if int64(int32(v)) != v {
				return false
			}
		}
	}
	for i := range 8 {
		c.luma[i], c.redCr[i], c.blueCb[i] = int32(k[0][0]), int32(k[0][2]), int32(k[2][1])
		c.greenCb[i], c.greenCr[i] = int32(k[1][1]), int32(k[1][2])
		c.flip[i] = 1 << 31
	}
	// The products are of signed numbers, so 1<<31 is taken from each sum
	// before, and what that is worth is added again.
	for i := range 4 {
		for j, to := range []*[4]int64{&c.red, &c.green, &c.blue} {
			to[i] = k[j][3] + (k[j][0]+k[j][1]+k[j][2])<<31
		}
	}
	return true
}

// Steps is a table of 1024 entries, each with what the next one is more. It is
// that of internal/yuv.
type Steps [1024][2]float32

// Tones has the numbers of ToneRow.
type Tones struct {
	m                    [3][4][8]float32
	gamut                [3][3][8]float32
	top, one, half, high [8]float32
	low                  [8]uint32
	light, gain, shown   *Steps
}

// Set takes what the sums are multiplied by and what is added to have coded
// values from 0 to 1023, and the tables of yuv.Tables.
func (c *Tones) Set(m *[3][4]float32, gamut *[3][3]float32, light, gain, shown *Steps) {
	for i := range 8 {
		for j := range 3 {
			for k := range 4 {
				c.m[j][k][i] = m[j][k]
			}
			for k := range 3 {
				c.gamut[j][k][i] = gamut[j][k]
			}
		}
		c.top[i], c.one[i], c.half[i], c.high[i], c.low[i] = 1023, 1, 0.5, 1<<16, 1<<16-1
	}
	c.light, c.gain, c.shown = light, gain, shown
}
