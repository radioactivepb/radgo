package brotli

import (
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// issue433Stream synthesizes a Brotli stream whose single meta-block holds only
// commands that insert nothing and copy a dictionary word cut to nothing
// (4-byte word, transform 34 "omit first 4"). Each command costs 14 bits
// and produces no output, so the insert-and-copy block count, which
// starts at 1<<28 when there is one block type, runs out.
type issue433Stream struct {
	acc  uint64
	n    uint
	head bool
	cmds int64
	max  int64 // commands to write
}

func (s *issue433Stream) put(v uint64, n uint) { s.acc |= v << s.n; s.n += n }

func (s *issue433Stream) ReadByte() (byte, error) {
	if !s.head {
		s.head = true
		s.put(0, 1)  // WBITS 16
		s.put(1, 1)  // ISLAST
		s.put(0, 1)  // not empty
		s.put(0, 2)  // MNIBBLES 4
		s.put(0, 16) // MLEN 1
		s.put(0, 3)  // one block type per category
		s.put(0, 6)  // NPOSTFIX, NDIRECT
		s.put(0, 2)  // context mode
		s.put(0, 2)  // NTREES literal, distance
		s.put(1, 2)  // literal code: simple, 1 symbol
		s.put(0, 2)
		s.put(0, 8)
	}
	if s.n < 8 && s.cmds == 0 {
		s.cmds = -1
		s.put(1, 2) // command code: simple, 1 symbol: 130 (insert 0, copy 4, explicit distance)
		s.put(0, 2)
		s.put(130, 10)
		s.put(1, 2) // distance code: simple, 1 symbol: 42 (14 extra bits)
		s.put(0, 2)
		s.put(42, 6)
		s.cmds = 1
	}
	for s.n < 8 {
		if s.cmds > s.max {
			return 0, io.EOF
		}
		s.put(2052, 14) // distance 34817 = word 0 of length 4 with transform 34
		s.cmds++
	}
	b := byte(s.acc)
	s.acc >>= 8
	s.n -= 8
	return b, nil
}

func (s *issue433Stream) Read(p []byte) (int, error) {
	for i := range p {
		b, err := s.ReadByte()
		if err != nil {
			return i, err
		}
		p[i] = b
	}
	return len(p), nil
}

// Issue #433: with one block type the block count starts at 1<<28 and
// was assumed never to run out. Commands that produce no output let it,
// and switchBlock then decoded with the empty block-type code: an index
// panic in the decoder goroutine, which ended the process. The stream
// is 470 MB of synthesized input, so the whole run is not in -short.
func TestIssue433BlockCountRunsOut(t *testing.T) {
	if testing.Short() || testutil.RaceEnabled {
		t.Skip("decodes 470 MB of synthesized input (about half a minute)")
	}
	r := NewReader(&issue433Stream{max: 1<<28 + 16})
	n, err := io.Copy(io.Discard, r)
	// The meta-block never produces its one byte: the stream just ends.
	if n != 0 || err != io.ErrUnexpectedEOF {
		t.Fatalf("n=%d err=%v, want 0 and unexpected EOF", n, err)
	}
}

// The same commands in a short stream decode as before: no output, and
// the stream ends inside the meta-block.
func TestIssue433EmptyCommandsShort(t *testing.T) {
	r := NewReader(&issue433Stream{max: 1000})
	n, err := io.Copy(io.Discard, r)
	if n != 0 || err != io.ErrUnexpectedEOF {
		t.Fatalf("n=%d err=%v, want 0 and unexpected EOF", n, err)
	}
}

// switchBlock with one block type reads nothing and restarts the count,
// in each of the three categories.
func TestIssue433SwitchBlockOneType(t *testing.T) {
	for _, n := range []int{0, 1} {
		d := &decoder{br: bitReader{r: &byteSliceReader{}}}
		c := &blockCat{n: n, prev: 1}
		d.switchBlock(c)
		if c.remaining != 1<<28 || c.cur != 0 || d.br.err != nil {
			t.Errorf("n=%d: remaining %d, cur %d, err %v", n, c.remaining, c.cur, d.br.err)
		}
	}
}

type issue433Panic struct{ n int }

func (p *issue433Panic) ReadByte() (byte, error) {
	if p.n++; p.n > 3 {
		panic("source fault")
	}
	return 0xFF, nil
}
func (p *issue433Panic) Read([]byte) (int, error) { panic("source fault") }

// No panic in the decoder goroutine may end the process: it reaches Read
// as an error matching ErrCorrupt.
func TestIssue433GoroutinePanicIsAnError(t *testing.T) {
	r := NewReader(&issue433Panic{})
	_, err := io.Copy(io.Discard, r)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want one matching ErrCorrupt", err)
	}
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("second Read: %v", err)
	}
}
