package sfnt

import "errors"

// errDesubr reports a charstring the desubroutinizer will not inline: a
// subroutine called with a computed index or one that uses the
// arithmetic operators. The subset then keeps its subroutines.
var errDesubr = errors.New("sfnt: charstring not desubroutinizable")

// desubr inlines the subroutine calls of Type 2 charstrings, so that a
// subset can drop the subroutines, which are often most of a CFF font.
type desubr struct {
	gsubrs, lsubrs cffIndex
	out            []byte
	nStems, nArgs  int
	lastTok        int // offset in out of the operand just before, or -1
	lastVal        int
	ops            int
}

// inline returns charstring cs with its subroutine calls inlined.
func (d *desubr) inline(cs data, lsubrs cffIndex) ([]byte, error) {
	d.lsubrs = lsubrs
	d.out, d.nStems, d.nArgs, d.lastTok, d.ops = nil, 0, 0, -1, 0
	end, err := d.run(cs, 0)
	if err != nil {
		return nil, err
	}
	if !end {
		d.out = append(d.out, 14)
	}
	return d.out, nil
}

func (d *desubr) run(cs data, depth int) (bool, error) {
	if depth > 10 {
		return false, errDesubr
	}
	for i := 0; i < len(cs); {
		d.ops++
		if d.ops > 1<<16 {
			return false, errDesubr
		}
		b0 := cs[i]
		start := i
		i++
		if b0 == 28 || b0 >= 32 {
			val, isInt := 0, true
			switch {
			case b0 == 28:
				val = int(cs.i16(i))
				i += 2
			case b0 <= 246:
				val = int(b0) - 139
			case b0 <= 250:
				val = (int(b0)-247)*256 + int(cs.u8(i)) + 108
				i++
			case b0 <= 254:
				val = -(int(b0)-251)*256 - int(cs.u8(i)) - 108
				i++
			default:
				isInt = false
				i += 4
			}
			if i > len(cs) {
				return false, errDesubr
			}
			d.lastTok = -1
			if isInt {
				d.lastTok, d.lastVal = len(d.out), val
			}
			d.out = append(d.out, cs[start:i]...)
			d.nArgs++
			continue
		}
		switch b0 {
		case 10, 29: // callsubr, callgsubr
			if d.lastTok < 0 {
				return false, errDesubr
			}
			d.out = d.out[:d.lastTok]
			d.nArgs--
			d.lastTok = -1
			subrs := d.lsubrs
			if b0 == 29 {
				subrs = d.gsubrs
			}
			sub := subrs.get(d.lastVal + subrBias(subrs.count))
			if sub == nil {
				return false, errDesubr
			}
			end, err := d.run(sub, depth+1)
			if end || err != nil {
				return end, err
			}
			continue
		case 11: // return
			return false, nil
		case 14: // endchar
			d.out = append(d.out, 14)
			return true, nil
		case 1, 3, 18, 23: // stem hints
			d.nStems += d.nArgs / 2
			d.out = append(d.out, b0)
		case 19, 20: // hintmask, cntrmask
			d.nStems += d.nArgs / 2
			n := (d.nStems + 7) / 8
			if i+n > len(cs) {
				return false, errDesubr
			}
			d.out = append(d.out, cs[start:i+n]...)
			i += n
		case 12:
			if i >= len(cs) {
				return false, errDesubr
			}
			b1 := cs[i]
			i++
			if b1 != 0 && (b1 < 34 || b1 > 37) { // only dotsection and flex
				return false, errDesubr
			}
			d.out = append(d.out, 12, b1)
		default:
			d.out = append(d.out, b0)
		}
		d.nArgs = 0
		d.lastTok = -1
	}
	return false, nil
}
