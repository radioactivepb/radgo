package collate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

//go:embed data/root.txt.gz
var rootGz []byte

// CE layout (ICU's 64-bit collation elements):
//
//	bits 63..32 primary weight (up to four bytes, left-aligned)
//	bits 31..16 secondary weight
//	bits 15..14 case bits
//	bits 13..8  tertiary weight, first byte (six bits)
//	bits  7..6  quaternary bits
//	bits  5..0  tertiary weight, second byte
const (
	levelSeparatorByte = 1
	mergeSeparatorByte = 2
	trailWeightByte    = 0xff

	commonByte        = 5
	commonWeight16    = 0x0500
	commonSecTerCE    = 0x05000500
	beforeWeight16    = 0x0100
	onlyTertiaryMask  = 0x3f3f
	caseMask          = 0xc000
	quaternaryMask    = 0xc0
	caseAndQuatMask   = caseMask | quaternaryMask
	mergeSeparatorPri = 0x02000000

	unassignedImplicitByte = 0xfe
	firstUnassignedPrimary = 0xfe040200
	firstTrailingPrimary   = 0xff020200
	maxPrimary             = 0xffff0000

	noCEPrimary  = 1
	noCEWeight16 = 0x0100
	noCE         = 0x101000100

	maxExpansion = 31
)

func makeCE(p uint32) uint64 { return uint64(p)<<32 | commonSecTerCE }

func makeCE4(p, s, t uint32, q int) uint64 {
	return uint64(p)<<32 | uint64(s)<<16 | uint64(t) | uint64(q)<<6
}

// mapping is what one code point maps to: default CEs, and contextual
// mappings (prefixes and contraction suffixes) that start with it.
type mapping struct {
	ces []uint64
	// ctx is sorted by prefix length, then by prefix, then by suffix
	// (the order of ICU's ConditionalCE32 lists).
	ctx []context

	// groups is built from ctx by contextGroups; nil when ctx changed.
	groups []*ctxGroup
}

type context struct {
	prefix []rune // in text order
	suffix []rune
	ces    []uint64
}

type scriptGroup struct {
	start uint32 // top 16 bits of the group's first primary
	codes []string
}

type rootData struct {
	m            map[rune]*mapping
	han          [][2]rune // Unified_Ideograph ranges in implicit-weight order
	hanStart     []int     // index of the first ideograph of each range
	hanCount     int
	compressible [256]bool
	digits       map[rune]int
	groups       []scriptGroup
	elements     []uint32
}

var (
	rootOnce sync.Once
	root     *rootData
)

func getRoot() *rootData {
	rootOnce.Do(loadRoot)
	return root
}

const hanBasePrimary = 0x81020200 // FractionalUCA: HAN first primary

func parseHex(s string) uint64 {
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		panic("collate: bad root data " + strconv.Quote(s))
	}
	return v
}

func parseRunes(s string) []rune {
	if s == "" {
		return nil
	}
	fs := strings.Fields(s)
	rs := make([]rune, len(fs))
	for i, f := range fs {
		rs[i] = rune(parseHex(f))
	}
	return rs
}

func loadRoot() {
	zr, err := gzip.NewReader(bytes.NewReader(rootGz))
	if err != nil {
		panic(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		panic(err)
	}
	r := &rootData{m: map[rune]*mapping{}, digits: map[rune]int{}}
	var all []uint64 // every root CE, for the root elements table
	type pending struct {
		key  string
		ces  string
		line int
	}
	var lines []pending
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<16), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		tab := strings.IndexByte(line, '\t')
		key, val := line[:tab], line[tab+1:]
		switch key {
		case "H":
			for _, f := range strings.Fields(val) {
				lo, hi := f, f
				if i := strings.Index(f, ".."); i >= 0 {
					lo, hi = f[:i], f[i+2:]
				}
				r.han = append(r.han, [2]rune{rune(parseHex(lo)), rune(parseHex(hi))})
			}
		case "C":
			for _, f := range strings.Fields(val) {
				r.compressible[parseHex(f)] = true
			}
		case "N":
			for _, f := range strings.Fields(val) {
				i := strings.IndexByte(f, ':')
				r.digits[rune(parseHex(f[:i]))] = int(f[i+1] - '0')
			}
		case "G":
			i := strings.IndexByte(val, '\t')
			start := uint32(parseHex(val[:i]))
			code := val[i+1:]
			if n := len(r.groups); n > 0 && r.groups[n-1].start == start {
				r.groups[n-1].codes = append(r.groups[n-1].codes, code)
			} else {
				r.groups = append(r.groups, scriptGroup{start: start, codes: []string{code}})
			}
		default:
			lines = append(lines, pending{key, val, 0})
		}
	}
	n := 0
	for _, h := range r.han {
		r.hanStart = append(r.hanStart, n)
		n += int(h[1]-h[0]) + 1
	}
	r.hanCount = n
	for _, p := range lines {
		fs := strings.Fields(p.ces)
		ces := make([]uint64, len(fs))
		for i, f := range fs {
			if f[0] == 'U' {
				slash := strings.IndexByte(f, '/')
				cp := rune(parseHex(f[1:slash]))
				t := parseHex(f[slash+1:])
				ces[i] = uint64(r.hanPrimary(cp))<<32 | t // t: secondary<<16 | tertiary
			} else {
				ces[i] = parseHex(f)
			}
		}
		all = append(all, ces...)
		if p.key == "-" {
			continue
		}
		bar := strings.IndexByte(p.key, '|')
		prefix := parseRunes(p.key[:bar])
		str := parseRunes(p.key[bar+1:])
		m := r.m[str[0]]
		if m == nil {
			m = &mapping{}
			r.m[str[0]] = m
		}
		if len(prefix) == 0 && len(str) == 1 {
			m.ces = ces
		} else {
			m.ctx = append(m.ctx, context{prefix: prefix, suffix: str[1:], ces: ces})
		}
	}
	for c, m := range r.m {
		sortContexts(m.ctx)
		if len(m.ctx) > 0 {
			m.contextGroups(c, r) // build now: the root is shared
		}
	}
	r.buildElements(all)
	root = r
}

func compareRunes(a, b []rune) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return len(a) - len(b)
}

func sortContexts(ctx []context) {
	sort.SliceStable(ctx, func(i, j int) bool {
		a, b := ctx[i], ctx[j]
		if len(a.prefix) != len(b.prefix) {
			return len(a.prefix) < len(b.prefix)
		}
		if c := compareRunes(a.prefix, b.prefix); c != 0 {
			return c < 0
		}
		return compareRunes(a.suffix, b.suffix) < 0
	})
}

// hanIndex returns the position of c in the implicit Han order, or -1.
func (r *rootData) hanIndex(c rune) int {
	for i, h := range r.han {
		if h[0] <= c && c <= h[1] {
			return r.hanStart[i] + int(c-h[0])
		}
	}
	return -1
}

func (r *rootData) hanPrimary(c rune) uint32 {
	i := r.hanIndex(c)
	if i < 0 {
		return unassignedPrimary(c)
	}
	return incThreeBytePrimaryByOffset(hanBasePrimary, false, i+1)
}

// implicitCE is the CE of a code point without a mapping.
func (r *rootData) implicitCE(c rune) uint64 {
	if i := r.hanIndex(c); i >= 0 {
		return makeCE(incThreeBytePrimaryByOffset(hanBasePrimary, false, i+1))
	}
	return makeCE(unassignedPrimary(c))
}

func unassignedPrimary(c rune) uint32 {
	c++ // gap before U+0000
	p := uint32(2 + (c%18)*14)
	c /= 18
	p |= uint32(2+c%254) << 8
	c /= 254
	p |= uint32(4+c%251) << 16
	return p | unassignedImplicitByte<<24
}

func incTwoBytePrimaryByOffset(base uint32, compressible bool, offset int) uint32 {
	var p uint32
	if compressible {
		offset += int(base>>16&0xff) - 4
		p = uint32(offset%251+4) << 16
		offset /= 251
	} else {
		offset += int(base>>16&0xff) - 2
		p = uint32(offset%254+2) << 16
		offset /= 254
	}
	return p | (base&0xff000000 + uint32(offset)<<24)
}

func incThreeBytePrimaryByOffset(base uint32, compressible bool, offset int) uint32 {
	offset += int(base>>8&0xff) - 2
	p := uint32(offset%254+2) << 8
	offset /= 254
	if compressible {
		offset += int(base>>16&0xff) - 4
		p |= uint32(offset%251+4) << 16
		offset /= 251
	} else {
		offset += int(base>>16&0xff) - 2
		p |= uint32(offset%254+2) << 16
		offset /= 254
	}
	return p | (base&0xff000000 + uint32(offset)<<24)
}

func decTwoBytePrimaryByOneStep(base uint32, compressible bool, step int) uint32 {
	b2 := int(base>>16&0xff) - step
	if compressible {
		if b2 < 4 {
			b2 += 251
			base -= 0x1000000
		}
	} else if b2 < 2 {
		b2 += 254
		base -= 0x1000000
	}
	return base&0xff000000 | uint32(b2)<<16
}

func decThreeBytePrimaryByOneStep(base uint32, compressible bool, step int) uint32 {
	b3 := int(base>>8&0xff) - step
	if b3 >= 2 {
		return base&0xffff0000 | uint32(b3)<<8
	}
	b3 += 254
	b2 := int(base>>16&0xff) - 1
	if compressible {
		if b2 < 4 {
			b2 = 0xfe
			base -= 0x1000000
		}
	} else if b2 < 2 {
		b2 = 0xff
		base -= 0x1000000
	}
	return base&0xff000000 | uint32(b2)<<16 | uint32(b3)<<8
}

func (r *rootData) isCompressible(p uint32) bool { return r.compressible[p>>24] }

// Root elements: ICU's compact table of all root CEs in collation order,
// used by the tailoring builder to find the gaps between root weights.
const (
	ixFirstTertiary = iota
	ixFirstSecondary
	ixFirstPrimary
	ixCommonSecTer
	ixSecTerBoundaries
	ixCount

	primarySentinel = 0xffffff00
	secTerDeltaFlag = 0x80
	primaryStepMask = 0x7f
)

func (r *rootData) buildElements(all []uint64) {
	type st = uint32
	tertiaries := map[st]bool{}
	secondaries := map[st]bool{}
	prim := map[uint32]map[st]bool{}
	for _, ce := range all {
		p := uint32(ce >> 32)
		lower := uint32(ce) & 0xffff3f3f
		switch {
		case ce == 0:
		case p == 0 && lower>>16 == 0:
			tertiaries[lower] = true
		case p == 0:
			secondaries[lower] = true
		case p == mergeSeparatorPri:
		default:
			m := prim[p]
			if m == nil {
				m = map[st]bool{}
				prim[p] = m
			}
			m[lower] = true
		}
	}
	// The implicit Han primaries form one range with step 1.
	hanFirst := incThreeBytePrimaryByOffset(hanBasePrimary, false, 1)
	hanLast := incThreeBytePrimaryByOffset(hanBasePrimary, false, r.hanCount)
	delete(prim, hanFirst)
	for p := range prim {
		if p > hanFirst && p <= hanLast && p>>24 < unassignedImplicitByte {
			delete(prim, p)
		}
	}
	sorted := func(m map[st]bool) []uint32 {
		var s []uint32
		for k := range m {
			s = append(s, k)
		}
		sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
		return s
	}
	e := make([]uint32, ixCount, len(all)/2)
	e[ixFirstTertiary] = uint32(len(e))
	for _, t := range sorted(tertiaries) {
		e = append(e, t|secTerDeltaFlag)
	}
	e[ixFirstSecondary] = uint32(len(e))
	for _, s := range sorted(secondaries) {
		e = append(e, s|secTerDeltaFlag)
	}
	e[ixFirstPrimary] = uint32(len(e))
	e[ixCommonSecTer] = commonSecTerCE
	e[ixSecTerBoundaries] = 0x45<<24 | 0x80<<16 | 0x3c
	var ps []uint32
	for p := range prim {
		ps = append(ps, p)
	}
	ps = append(ps, hanFirst)
	sort.Slice(ps, func(i, j int) bool { return ps[i] < ps[j] })
	for _, p := range ps {
		if p&0xff != 0 {
			panic("collate: four-byte root primary")
		}
		e = append(e, p)
		if p == hanFirst {
			e = append(e, hanLast|1)
			continue
		}
		sts := sorted(prim[p])
		for i, s := range sts {
			if i == 0 && s == commonSecTerCE {
				continue
			}
			e = append(e, s|secTerDeltaFlag)
		}
	}
	e = append(e, primarySentinel)
	r.elements = e
}
