package textenc

import (
	"embed"
	"sort"
	"sync"
)

//go:embed data/*.bin
var dataFS embed.FS

// index is a WHATWG encoding index: pointer -> code point (0 = null).
type index struct {
	once sync.Once
	name string
	cps  []rune
	rev  map[rune]int // code point -> first pointer
}

var indexes = map[string]*index{}
var indexMu sync.Mutex

func getIndex(name string) *index {
	indexMu.Lock()
	defer indexMu.Unlock()
	ix, ok := indexes[name]
	if !ok {
		ix = &index{name: name}
		indexes[name] = ix
	}
	ix.once.Do(func() {
		b, err := dataFS.ReadFile("data/" + name + ".bin")
		if err != nil {
			panic("textenc: missing index " + name)
		}
		if name == "big5" {
			ix.cps = make([]rune, len(b)/3)
			for i := range ix.cps {
				ix.cps[i] = rune(b[3*i])<<16 | rune(b[3*i+1])<<8 | rune(b[3*i+2])
			}
		} else {
			ix.cps = make([]rune, len(b)/2)
			for i := range ix.cps {
				ix.cps[i] = rune(b[2*i])<<8 | rune(b[2*i+1])
			}
		}
	})
	return ix
}

// codePoint returns the code point for pointer, or -1 when null.
func (ix *index) codePoint(p int) rune {
	if p < 0 || p >= len(ix.cps) || ix.cps[p] == 0 {
		return -1
	}
	return ix.cps[p]
}

var revMu sync.Mutex

// pointer returns the first pointer for cp, or -1.
func (ix *index) pointer(cp rune) int {
	revMu.Lock()
	if ix.rev == nil {
		ix.rev = make(map[rune]int, len(ix.cps))
		for p := len(ix.cps) - 1; p >= 0; p-- {
			if c := ix.cps[p]; c != 0 {
				ix.rev[c] = p
			}
		}
	}
	revMu.Unlock()
	if p, ok := ix.rev[cp]; ok {
		return p
	}
	return -1
}

// gb18030 ranges.
var (
	rangesOnce sync.Once
	ranges     [][2]uint32 // (pointer, code point), sorted by both
)

func loadRanges() {
	rangesOnce.Do(func() {
		b, err := dataFS.ReadFile("data/gb18030-ranges.bin")
		if err != nil {
			panic("textenc: missing gb18030 ranges")
		}
		ranges = make([][2]uint32, len(b)/8)
		g := func(i int) uint32 {
			return uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
		}
		for i := range ranges {
			ranges[i] = [2]uint32{g(8 * i), g(8*i + 4)}
		}
	})
}

func gbRangesCodePoint(p uint32) rune {
	if p > 39419 && p < 189000 || p > 1237575 {
		return -1
	}
	if p == 7457 {
		return 0xE7C7
	}
	if p >= 189000 {
		return rune(0x10000 + p - 189000)
	}
	loadRanges()
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i][0] > p }) - 1
	return rune(ranges[i][1] + p - ranges[i][0])
}

func gbRangesPointer(cp rune) uint32 {
	if cp == 0xE7C7 {
		return 7457
	}
	if cp >= 0x10000 {
		return 189000 + uint32(cp) - 0x10000
	}
	loadRanges()
	c := uint32(cp)
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i][1] > c }) - 1
	return ranges[i][0] + c - ranges[i][1]
}
