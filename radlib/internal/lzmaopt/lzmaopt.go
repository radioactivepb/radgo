// Package lzmaopt checks LZMA and LZMA2 encoder options without building
// an encoder, so that compress/lzma, compress/xz and archive/sevenzip
// refuse bad options up front with one set of rules and no allocation
// (issue #197).
package lzmaopt

import (
	"errors"
	"strconv"
)

// MaxDict32 is the largest dictionary the encoder accepts on 32-bit
// platforms. The encoder needs about 9 times the dictionary size, so 32 MiB
// is about 300 MiB, which still fits the 2 GiB address space of windows/386
// with room to spare; 64 MiB (level 9) needs about 580 MiB in a single
// 512 MiB block, which can fail with "out of memory" (#186).
const MaxDict32 = 32 << 20

// LevelDict is the dictionary size of each level, 1 to 9, before the
// 32-bit cap. compress/lzma's level table must agree (tested there).
var LevelDict = [10]uint32{0, 1 << 20, 2 << 20, 4 << 20, 4 << 20, 8 << 20, 8 << 20, 16 << 20, 32 << 20, 64 << 20}

// Errors. ErrProps is compress/lzma's ErrProps.
var (
	ErrProps   = errors.New("lzma: invalid properties")
	errLevel   = errors.New("lzma: level must be 1 to 9")
	errDict32  = errors.New("lzma: dictionary larger than 32 MiB on a 32-bit platform")
	errDictMax = errors.New("lzma: dictionary larger than 1 GiB")
)

// Options are the encoder options to check, as in lzma.WriterOptions.
type Options struct {
	Level      int // 0 means 6
	DictSize   uint32
	LC, LP, PB int
	SetLCLPPB  bool
	LZMA2      bool // also require LC+LP <= 4
}

// Resolved are the encoder settings that Options give.
type Resolved struct {
	Level      int // 1 to 9
	DictSize   uint32
	LC, LP, PB int
}

// Resolve checks o and returns the settings it gives. It does not
// allocate.
func Resolve(o Options) (Resolved, error) {
	lvl := o.Level
	if lvl == 0 {
		lvl = 6
	}
	if lvl < 1 || lvl > 9 {
		return Resolved{}, errLevel
	}
	r := Resolved{Level: lvl, DictSize: LevelDict[lvl], LC: 3, LP: 0, PB: 2}
	if o.SetLCLPPB {
		r.LC, r.LP, r.PB = o.LC, o.LP, o.PB
	}
	if strconv.IntSize == 32 && r.DictSize > MaxDict32 {
		r.DictSize = MaxDict32
	}
	if o.DictSize != 0 {
		r.DictSize = o.DictSize
		if strconv.IntSize == 32 && r.DictSize > MaxDict32 {
			return Resolved{}, errDict32
		}
	}
	if r.DictSize < 4096 {
		r.DictSize = 4096
	}
	if r.DictSize > 1<<30 {
		return Resolved{}, errDictMax
	}
	if r.LC < 0 || r.LC > 8 || r.LP < 0 || r.LP > 4 || r.PB < 0 || r.PB > 4 {
		return Resolved{}, ErrProps
	}
	if o.LZMA2 && r.LC+r.LP > 4 {
		return Resolved{}, ErrProps
	}
	return r, nil
}
