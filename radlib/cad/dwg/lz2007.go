package dwg

// The compression of R2007 (ODA spec §5.10 pp. 53-57): another LZ77
// variant. A run of bytes from the compressed data is followed by one or
// more copies from the output, and so on.

// lz7Blocks is the table of §5.10.1 pp. 54-55: how a run of 1 to 32 bytes
// is copied, as blocks of a size from a place in the source. A block of
// more than one byte is copied by its own line of the table.
var lz7Blocks = [33][][2]uint8{
	1:  {{1, 0}},
	2:  {{1, 1}, {1, 0}},
	3:  {{1, 2}, {1, 1}, {1, 0}},
	4:  {{1, 0}, {1, 1}, {1, 2}, {1, 3}},
	5:  {{1, 4}, {4, 0}},
	6:  {{1, 5}, {4, 1}, {1, 0}},
	7:  {{2, 5}, {4, 1}, {1, 0}},
	8:  {{4, 0}, {4, 4}},
	9:  {{1, 8}, {8, 0}},
	10: {{1, 9}, {8, 1}, {1, 0}},
	11: {{2, 9}, {8, 1}, {1, 0}},
	12: {{4, 8}, {8, 0}},
	13: {{1, 12}, {4, 8}, {8, 0}},
	14: {{1, 13}, {4, 9}, {8, 1}, {1, 0}},
	15: {{2, 13}, {4, 9}, {8, 1}, {1, 0}},
	16: {{8, 8}, {8, 0}},
	17: {{8, 9}, {1, 8}, {8, 0}},
	18: {{1, 17}, {16, 1}, {1, 0}},
	19: {{3, 16}, {16, 0}},
	20: {{4, 16}, {16, 0}},
	21: {{1, 20}, {4, 16}, {16, 0}},
	22: {{2, 20}, {4, 16}, {16, 0}},
	23: {{3, 20}, {4, 16}, {16, 0}},
	24: {{8, 16}, {16, 0}},
	25: {{8, 17}, {1, 16}, {16, 0}},
	26: {{1, 25}, {8, 17}, {1, 16}, {16, 0}},
	27: {{2, 25}, {8, 17}, {1, 16}, {16, 0}},
	28: {{4, 24}, {8, 16}, {16, 0}},
	29: {{1, 28}, {4, 24}, {8, 16}, {16, 0}},
	30: {{2, 28}, {4, 24}, {8, 16}, {16, 0}},
	31: {{1, 30}, {4, 26}, {8, 18}, {16, 2}, {2, 0}},
	32: {{16, 16}, {16, 0}},
}

// lz7Order holds, for a run of n bytes, the place in the source of each
// byte of the output.
var lz7Order = func() (o [33][]uint8) {
	for n := 1; n <= 32; n++ {
		for _, b := range lz7Blocks[n] {
			if b[0] == 1 {
				o[n] = append(o[n], b[1])
				continue
			}
			for _, i := range o[b[0]] { // smaller, so made already
				o[n] = append(o[n], b[1]+i)
			}
		}
	}
	return
}()

// lz7Decompress appends what src decompresses to, at most max bytes, to
// dst. Copies reach back only into what this call appended.
func lz7Decompress(dst, src []byte, max int) ([]byte, error) {
	bad := formatErr("compressed data (R2007)")
	if len(src) == 0 {
		return dst, nil
	}
	base, pos := len(dst), 1
	op, length := src[0], 0
	if op>>4 == 2 { // two bytes to pass over, then the length
		if len(src) < 4 {
			return nil, bad
		}
		length, pos = int(src[3]&7), 4
	}
	// instr reads the offset and length of a copy (§5.10.2 p. 56); it
	// leaves the last byte it read in op.
	instr := func() (off, n int, ok bool) {
		need := 2
		if op>>4 == 2 {
			need = 3 + int(op>>3&1)
		} else if op>>4 > 2 {
			need = 1
		}
		if len(src)-pos < need {
			return 0, 0, false
		}
		switch op >> 4 {
		case 0:
			n = int(op&0xf) + 0x13
			off = int(src[pos])
			op = src[pos+1]
			n += int(op>>3) & 0x10
			off += int(op&0x78)<<5 + 1
		case 1:
			n = int(op&0xf) + 3
			off = int(src[pos])
			op = src[pos+1]
			off += int(op&0xf8)<<5 + 1
		case 2:
			off = int(src[pos]) | int(src[pos+1])<<8
			n = int(op & 7)
			if op&8 == 0 {
				op = src[pos+2]
				n += int(op & 0xf8)
			} else {
				off++
				n += int(src[pos+2]) << 3
				op = src[pos+3]
				n += int(op&0xf8)<<8 + 0x100
			}
		default:
			n = int(op >> 4)
			off = int(op & 15)
			op = src[pos]
			off += int(op&0xf8)<<1 + 1
		}
		pos += need
		return off, n, true
	}
	for {
		if length == 0 { // §5.10.1 p. 54
			length = int(op) + 8
			if length == 0x17 {
				if pos >= len(src) {
					return nil, bad
				}
				n := int(src[pos])
				pos++
				length += n
				for more := n == 0xff; more; more = n == 0xffff {
					if len(src)-pos < 2 || length > max {
						return nil, bad
					}
					n = int(src[pos]) | int(src[pos+1])<<8
					pos += 2
					length += n
				}
			}
		}
		if length > len(src)-pos || length > max-(len(dst)-base) {
			return nil, bad
		}
		for length > 0 { // in runs of 32, then the rest
			o := lz7Order[min(length, 32)]
			for _, i := range o {
				dst = append(dst, src[pos+int(i)])
			}
			pos += len(o)
			length -= len(o)
		}
		if pos >= len(src) {
			return dst, nil
		}
		op = src[pos]
		pos++
		for {
			off, n, ok := instr()
			if !ok || off < 1 || off > len(dst)-base || n > max-(len(dst)-base) {
				return nil, bad
			}
			for ; n > 0; n-- { // byte by byte: the two may overlap
				dst = append(dst, dst[len(dst)-off])
			}
			if length = int(op & 7); length != 0 {
				break
			}
			if pos >= len(src) {
				return dst, nil
			}
			op = src[pos]
			pos++
			if op>>4 == 0 {
				break
			}
			if op>>4 == 15 {
				op &= 15
			}
		}
	}
}
