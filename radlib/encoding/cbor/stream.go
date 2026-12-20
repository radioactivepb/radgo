package cbor

import "unicode/utf8"

// scanner checks well-formedness like wellFormed, but can be resumed: when
// the data ends too soon it returns ErrUnexpectedEnd and keeps where it
// got to, so a later call with the same data plus more bytes appended
// goes on from there instead of starting again. The stream Decoder uses
// it so that the work for an item is linear in its size (issue #164;
// rescanning from offset 0 after each read was quadratic).
//
// It visits the input in the same order and makes the same checks as
// wellFormed, so for any data it returns the same end and error as
// wellFormed(data, 0, 0, maxDepth), whether it saw that data in one call
// or in several growing prefixes. FuzzScannerChunks checks this.
//
// Each step that can run out of data (an item head, a whole definite
// string, the count check of a definite array or map, an indefinite
// string chunk, a break) is redone from its start on the next call. Those
// steps cost O(1) until all their bytes are there, so the total work is
// linear in the bytes.
type scanner struct {
	off      int
	stack    []scanFrame
	maxDepth int
}

// scanFrame is an open container: an array, map or tag waiting for more
// items, or an indefinite-length string waiting for more chunks.
type scanFrame struct {
	major byte
	indef bool
	left  uint64 // items still to come, for a definite array or map, or a tag
	n     uint64 // items seen, for an indefinite map's key/value check
}

// scan continues the check over data, which must start with the bytes of
// every earlier call. It returns the end of the item, or an error.
func (s *scanner) scan(data []byte) (int, error) {
	for {
		if len(s.stack) > 0 {
			top := &s.stack[len(s.stack)-1]
			switch {
			case top.major == majorBytes || top.major == majorText:
				// Indefinite-length string: the next chunk or the break.
				off := s.off
				if off >= len(data) {
					return 0, ErrUnexpectedEnd
				}
				if data[off] == 0xff {
					s.off = off + 1
					s.pop()
					if end, done := s.finished(); done {
						return end, nil
					}
					continue
				}
				cm, cai, carg, coff, err := head(data, off)
				if err != nil {
					return 0, err
				}
				if cm != top.major || cai == 31 {
					return 0, &SyntaxError{off, "bad chunk in indefinite-length string"}
				}
				if carg > uint64(len(data)-coff) {
					return 0, ErrUnexpectedEnd
				}
				end := coff + int(carg)
				if top.major == majorText && !utf8.Valid(data[coff:end]) {
					return 0, &SyntaxError{coff, "invalid UTF-8 in text string"}
				}
				s.off = end
				continue
			case top.indef:
				if s.off >= len(data) {
					return 0, ErrUnexpectedEnd
				}
				if data[s.off] == 0xff {
					if top.major == majorMap && top.n%2 != 0 {
						return 0, &SyntaxError{s.off, "map with a key but no value"}
					}
					s.off++
					s.pop()
					if end, done := s.finished(); done {
						return end, nil
					}
					continue
				}
			case top.left == 0:
				s.pop()
				if end, done := s.finished(); done {
					return end, nil
				}
				continue
			}
		}

		// An item at depth len(s.stack).
		start := s.off
		if len(s.stack) > s.maxDepth {
			return 0, &SyntaxError{start, "nesting too deep"}
		}
		major, ai, arg, off, err := head(data, start)
		if err != nil {
			return 0, err
		}
		switch major {
		case majorUint, majorNint:
			if ai == 31 {
				return 0, &SyntaxError{start, "indefinite-length integer"}
			}
		case majorBytes, majorText:
			if ai == 31 {
				s.off = off
				s.stack = append(s.stack, scanFrame{major: major, indef: true})
				continue
			}
			if arg > uint64(len(data)-off) {
				return 0, ErrUnexpectedEnd
			}
			end := off + int(arg)
			if major == majorText && !utf8.Valid(data[off:end]) {
				return 0, &SyntaxError{off, "invalid UTF-8 in text string"}
			}
			off = end
		case majorArray, majorMap:
			if ai == 31 {
				s.off = off
				s.stack = append(s.stack, scanFrame{major: major, indef: true})
				continue
			}
			per := uint64(1)
			if major == majorMap {
				per = 2
			}
			// As in wellFormed: each item takes at least one byte.
			if arg > uint64(len(data)-off) || arg*per > uint64(len(data)-off) {
				return 0, ErrUnexpectedEnd
			}
			s.off = off
			s.stack = append(s.stack, scanFrame{major: major, left: arg * per})
			continue
		case majorTag:
			if ai == 31 {
				return 0, &SyntaxError{start, "indefinite-length tag"}
			}
			s.off = off
			s.stack = append(s.stack, scanFrame{major: major, left: 1})
			continue
		case majorSimple:
			switch {
			case ai == 24 && arg < 32:
				return 0, &SyntaxError{start, "two-byte simple value below 32"}
			case ai == 31:
				return 0, &SyntaxError{start, "unexpected break"}
			}
		}
		// A complete item that holds nothing more to scan.
		s.off = off
		if end, done := s.finished(); done {
			return end, nil
		}
	}
}

func (s *scanner) pop() { s.stack = s.stack[:len(s.stack)-1] }

// finished records that an item ended at s.off. It reports whether that
// was the top-level item, and if so its end.
func (s *scanner) finished() (int, bool) {
	if len(s.stack) == 0 {
		return s.off, true
	}
	top := &s.stack[len(s.stack)-1]
	if top.indef {
		top.n++
	} else {
		top.left--
	}
	return 0, false
}
