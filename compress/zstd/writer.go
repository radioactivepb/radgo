package zstd

import (
	"encoding/binary"
	"errors"
	"io"
	"math/bits"

	"git.radon.win/radon/radlib-go/hash/xxhash"
)

// WriterOptions configures a Writer. The zero value is level 3 with a
// checksum.
type WriterOptions struct {
	// Level is 1 (fastest) to 22 (smallest), as in the zstd CLI; 0 means 3.
	// Levels 20 to 22 use windows of 32 to 128 MiB, which decoders must
	// be willing to allocate (zstd's default limit is 128 MiB).
	Level int
	// WindowLog overrides the level's window size (1<<WindowLog bytes),
	// from 10 to 27.
	WindowLog int
	// NoChecksum leaves out the XXH64 content checksum.
	NoChecksum bool
	// ContentSize, if positive, is recorded in the frame header; the
	// Writer then fails at Close unless exactly that many bytes were
	// written. Encode always records the size.
	ContentSize int64
	// Dict compresses against a dictionary. Its ID is recorded in the
	// frame unless NoDictID is set (or it is a raw dictionary). Matches
	// reach only the last window's worth of a dictionary longer than the
	// window. A large dictionary grows the match tables so they index all
	// of it, at up to 4 bytes per dictionary byte per table (16 to 32 MiB
	// per table at most); past about 3 MiB, levels 5 and up may no longer
	// reach its oldest part.
	Dict     *Dict
	NoDictID bool
}

type levelParams struct {
	wlog, clog, hlog uint
	slog             int
	mls              int
	nice             int
	strat            int
}

const (
	stratFast = iota
	stratDfast
	stratGreedy
	stratLazy
	stratLazy2
	stratBtLazy2
	stratOpt
)

// Parameters follow libzstd's table for large inputs.
// dictTableLogMax caps how far a dictionary grows the match tables: 1<<22
// entries (16 MiB per table of int32 positions, 32 MiB for a binary
// tree). Levels 5 and up (hash chains and binary trees) then reach all
// of a dictionary up to about 3 MiB; levels 1 to 4 (hash tables only)
// index all of any dictionary, more sparsely past 4 MiB.
const dictTableLogMax = 22

var levelTable = [23]levelParams{
	{},
	{19, 13, 14, 1, 6, 0, stratFast},
	{20, 15, 16, 1, 5, 0, stratFast},
	{21, 16, 17, 1, 5, 0, stratDfast},
	{21, 18, 18, 1, 5, 0, stratDfast},
	{21, 18, 19, 3, 5, 2, stratGreedy},
	{21, 18, 19, 3, 5, 4, stratLazy},
	{21, 19, 20, 4, 5, 8, stratLazy},
	{21, 19, 20, 4, 5, 16, stratLazy2},
	{22, 20, 21, 4, 5, 16, stratLazy2},
	{22, 21, 22, 5, 5, 16, stratLazy2},
	{22, 21, 22, 6, 5, 16, stratLazy2},
	{22, 22, 23, 6, 5, 32, stratLazy2},
	{22, 22, 22, 4, 5, 32, stratBtLazy2},
	{22, 22, 23, 5, 5, 32, stratBtLazy2},
	{22, 23, 23, 6, 5, 32, stratBtLazy2},
	{22, 22, 22, 5, 5, 48, stratOpt},
	{23, 23, 22, 5, 4, 64, stratOpt},
	{23, 23, 22, 6, 3, 64, stratOpt},
	{23, 24, 22, 7, 3, 256, stratOpt},
	{25, 25, 23, 7, 3, 256, stratOpt},
	{26, 26, 24, 7, 3, 512, stratOpt},
	{27, 27, 25, 9, 3, 999, stratOpt},
}

// Writer compresses to a single Zstandard frame.
type Writer struct {
	w   io.Writer
	opt WriterOptions
	p   levelParams

	m       matcher
	bs      blockState
	hist    []byte
	pos     int // hist[:pos] is coded (or dictionary)
	dictLen int
	maxDist int
	bsize   int // block size: 128 KiB, or the window if smaller

	hasFCS bool
	fcs    int64
	single bool

	started bool
	xx      *xxhash.Digest64
	n       int64
	out     []byte
	err     error
	closed  bool

	statHook func(*blockState) // sees each block's sequences (dictionary training)
}

// NewWriter returns a Writer that compresses to w. Close it to finish the
// frame.
func NewWriter(w io.Writer, opt *WriterOptions) (*Writer, error) {
	z := &Writer{}
	if opt != nil {
		z.opt = *opt
	}
	if z.opt.ContentSize > 0 {
		z.hasFCS, z.fcs = true, z.opt.ContentSize
	}
	if err := z.setup(); err != nil {
		return nil, err
	}
	z.Reset(w)
	return z, nil
}

func (z *Writer) setup() error {
	lv := z.opt.Level
	if lv == 0 {
		lv = 3
	}
	if lv < 1 || lv > 22 {
		return errors.New("zstd: level out of range")
	}
	p := levelTable[lv]
	if z.opt.WindowLog != 0 {
		if z.opt.WindowLog < 10 || z.opt.WindowLog > 27 {
			return errors.New("zstd: window log out of range")
		}
		p.wlog = uint(z.opt.WindowLog)
	}
	if z.hasFCS {
		// shrink the window for small inputs, as libzstd does
		need := z.fcs
		if z.opt.Dict != nil {
			need += int64(len(z.opt.Dict.content))
		}
		for p.wlog > 10 && int64(1)<<(p.wlog-1) >= need {
			p.wlog--
		}
	}
	// tables need not be larger than the window (plus dictionary) they index
	dwlog := p.wlog
	if d := z.opt.Dict; d != nil {
		for dwlog < 31 && 1<<dwlog < len(d.content)+1<<p.wlog {
			dwlog++
		}
	}
	lim := dwlog
	if p.strat >= stratBtLazy2 {
		lim++
	}
	p.clog = min(p.clog, lim)
	p.hlog = min(p.hlog, dwlog+1)
	if d := z.opt.Dict; d != nil {
		// grow the tables so they can index the whole dictionary (the
		// part the window reaches), up to dictTableLogMax: a level's own
		// tables may hold far fewer positions than a large dictionary,
		// and then matches into its older part are lost. Hash chains and
		// trees reach back only 1<<clog positions, and a match from the
		// content into the dictionary is about as far as the dictionary
		// is long, plus whatever the content inserted, so cover 1.25
		// times the dictionary.
		n := min(len(d.content), 1<<p.wlog)
		if n > 0 {
			dlog := min(uint(bits.Len(uint(n+n/4))), dictTableLogMax)
			p.clog = max(p.clog, dlog)
			p.hlog = max(p.hlog, dlog)
		}
	}
	p.clog = max(p.clog, 6)
	p.hlog = max(p.hlog, 6)
	z.p = p
	z.maxDist = 1 << p.wlog
	z.bsize = min(maxBlockSize, z.maxDist)
	z.single = z.hasFCS && z.fcs <= int64(z.maxDist)
	switch p.strat {
	case stratFast:
		z.m = newFast(p.hlog, p.mls)
	case stratDfast:
		z.m = newDfast(p.hlog, p.clog, p.mls)
	case stratOpt:
		mls := max(p.mls, 4)
		m := newOpt(p.hlog, p.clog, mls, 1<<p.slog, max(p.nice, 16), max(p.mls, 3))
		m.dict = z.opt.Dict
		z.m = m
	default:
		depth := 1 << p.slog
		lazy := 0
		switch p.strat {
		case stratLazy:
			lazy = 1
		case stratLazy2, stratBtLazy2:
			lazy = 2
		}
		mls := max(p.mls, 4)
		z.m = newLazy(p.hlog, p.clog, mls, depth, lazy, max(p.nice, 16), p.strat >= stratBtLazy2)
	}
	return nil
}

// Reset discards the Writer's state and starts a new frame written to w,
// with the same options.
func (z *Writer) Reset(w io.Writer) {
	z.w = w
	z.err = nil
	z.closed = false
	z.started = false
	z.n = 0
	z.out = z.out[:0]
	z.m.reset()
	z.hist = z.hist[:0]
	d := z.opt.Dict
	if d != nil {
		c := d.content
		if len(c) > z.maxDist {
			c = c[len(c)-z.maxDist:]
		}
		z.hist = append(z.hist, c...)
		z.m.insert(z.hist, len(z.hist))
	}
	z.dictLen = len(z.hist)
	z.pos = len(z.hist)
	z.bs.reset(d)
	if z.opt.NoChecksum {
		z.xx = nil
	} else if z.xx == nil {
		z.xx = xxhash.New64(0)
	} else {
		z.xx.Reset()
	}
}

func (z *Writer) header() {
	z.started = true
	var fhd byte
	if z.xx != nil {
		fhd |= 4
	}
	var dictID uint32
	if d := z.opt.Dict; d != nil && !z.opt.NoDictID {
		dictID = d.id
	}
	dsize := 0
	switch {
	case dictID == 0:
	case dictID < 256:
		fhd |= 1
		dsize = 1
	case dictID < 65536:
		fhd |= 2
		dsize = 2
	default:
		fhd |= 3
		dsize = 4
	}
	fsize := 0
	if z.hasFCS {
		switch {
		case z.single && z.fcs < 256:
			fsize = 1
		case z.fcs >= 256 && z.fcs < 65536+256:
			fhd |= 1 << 6
			fsize = 2
		case z.fcs <= 0xFFFFFFFF:
			fhd |= 2 << 6
			fsize = 4
		default:
			fhd |= 3 << 6
			fsize = 8
		}
	}
	if z.single {
		fhd |= 1 << 5
	}
	z.out = binary.LittleEndian.AppendUint32(z.out, frameMagic)
	z.out = append(z.out, fhd)
	if !z.single {
		z.out = append(z.out, byte(z.p.wlog-10)<<3)
	}
	for i := 0; i < dsize; i++ {
		z.out = append(z.out, byte(dictID>>(8*i)))
	}
	v := uint64(z.fcs)
	if fsize == 2 {
		v -= 256
	}
	for i := 0; i < fsize; i++ {
		z.out = append(z.out, byte(v>>(8*i)))
	}
}

// Write compresses p.
func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	if z.closed {
		return 0, errors.New("zstd: write after close")
	}
	n := len(p)
	if z.xx != nil {
		z.xx.Write(p)
	}
	z.n += int64(n)
	for len(p) > 0 {
		k := min(len(p), z.bsize)
		z.slide()
		z.hist = append(z.hist, p[:k]...)
		p = p[k:]
		for len(z.hist)-z.pos > z.bsize {
			z.block(z.pos+z.bsize, false)
		}
		if len(z.out) >= 1<<20 {
			if err := z.flushOut(); err != nil {
				return n - len(p), err
			}
		}
	}
	return n, nil
}

// slide drops history that no match can reach any more.
func (z *Writer) slide() {
	keep := z.maxDist
	if z.pos-keep < max(keep, 4*maxBlockSize) {
		return
	}
	delta := z.pos - keep
	copy(z.hist, z.hist[delta:])
	z.hist = z.hist[:len(z.hist)-delta]
	z.pos -= delta
	z.dictLen = max(0, z.dictLen-delta)
	z.m.rebase(delta)
}

func (z *Writer) block(end int, last bool) {
	if !z.started {
		z.header()
	}
	start := z.pos
	n := end - start
	saveRep := z.bs.rep
	z.bs.lits = z.bs.lits[:0]
	z.bs.seqs = z.bs.seqs[:0]
	z.m.parse(&z.bs, z.hist, start, end, z.maxDist)
	if z.statHook != nil {
		z.statHook(&z.bs)
	}
	hdrAt := len(z.out)
	z.out = append(z.out, 0, 0, 0)
	var typ, size int
	if body := z.bs.compressBlock(z.out, n); body != nil {
		z.out = body
		typ, size = 2, len(body)-hdrAt-3
		z.bs.commit()
	} else {
		z.bs.rep = saveRep
		z.out = z.out[:hdrAt+3]
		src := z.hist[start:end]
		rle := n > 0
		for _, c := range src {
			if c != src[0] {
				rle = false
				break
			}
		}
		if rle && n > 1 {
			typ, size = 1, n
			z.out = append(z.out, src[0])
		} else {
			typ, size = 0, n
			z.out = append(z.out, src...)
		}
	}
	h := uint32(size)<<3 | uint32(typ)<<1
	if last {
		h |= 1
	}
	z.out[hdrAt], z.out[hdrAt+1], z.out[hdrAt+2] = byte(h), byte(h>>8), byte(h>>16)
	z.pos = end
}

func (z *Writer) flushOut() error {
	if len(z.out) == 0 {
		return nil
	}
	_, err := z.w.Write(z.out)
	z.out = z.out[:0]
	if err != nil {
		z.err = err
	}
	return err
}

// Flush compresses everything written so far and writes it out, so a
// reader can decode it before more data arrives.
func (z *Writer) Flush() error {
	if z.err != nil || z.closed {
		return z.err
	}
	if !z.started {
		z.header()
	}
	for z.pos < len(z.hist) {
		z.block(min(z.pos+z.bsize, len(z.hist)), false)
	}
	return z.flushOut()
}

// Close finishes the frame. It does not close the underlying writer.
func (z *Writer) Close() error {
	if z.err != nil || z.closed {
		return z.err
	}
	z.closed = true
	if z.hasFCS && z.n != z.fcs {
		z.err = errors.New("zstd: wrote a different number of bytes than ContentSize")
		return z.err
	}
	if !z.started {
		z.header()
	}
	if z.pos == len(z.hist) {
		z.out = append(z.out, 1, 0, 0) // empty last raw block
	}
	for z.pos < len(z.hist) {
		end := min(z.pos+z.bsize, len(z.hist))
		z.block(end, end == len(z.hist))
	}
	if z.xx != nil {
		z.out = binary.LittleEndian.AppendUint32(z.out, uint32(z.xx.Sum64()))
	}
	return z.flushOut()
}

type appendWriter struct{ b []byte }

func (a *appendWriter) Write(p []byte) (int, error) {
	a.b = append(a.b, p...)
	return len(p), nil
}

// Encode compresses src to a single frame that records its size.
func Encode(src []byte, opt *WriterOptions) ([]byte, error) {
	var o WriterOptions
	if opt != nil {
		o = *opt
	}
	z := &Writer{opt: o, hasFCS: true, fcs: int64(len(src))}
	if err := z.setup(); err != nil {
		return nil, err
	}
	aw := &appendWriter{b: make([]byte, 0, len(src)/3+64)}
	z.Reset(aw)
	if _, err := z.Write(src); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return aw.b, nil
}
