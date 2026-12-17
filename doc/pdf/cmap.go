package pdf

import (
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Limits on what one CMap may hold. A bfrange of 255 codes expands to 255
// map entries, so a few megabytes of "<0000><00ff><0000>" asked for
// gigabytes; real ToUnicode maps hold tens of thousands of entries and a
// few dozen long ranges.
const (
	maxCMapEntries = 1 << 20 // single-code mappings in the maps
	maxCMapRanges  = 2048    // long base-form bfranges, scanned for each code (code to Unicode)
	maxCIDRanges   = 1 << 20 // searched by binary search
	// maxCodespaceRanges bounds codespace ranges, which are scanned for
	// each code (#395); real CMaps declare a few.
	maxCodespaceRanges = 256
	// maxCodeText bounds the text one code maps to, in runes (UTF-16
	// units for a bfrange base). Every use of the code adds it to the
	// page text, so without a bound a small file gives n codes x k
	// characters (#387); real maps give a few (ligatures, decompositions).
	maxCodeText = 32
)

// capCodeText cuts s to at most maxCodeText runes.
func capCodeText(s string) string {
	n := 0
	for i := range s {
		if n == maxCodeText {
			return s[:i]
		}
		n++
	}
	return s
}

type codeRange struct {
	lo, hi []byte
}

type uniRange struct {
	lo, hi uint32
	n      int      // code length in bytes
	base   []uint16 // UTF-16 of lo's mapping; the last unit increments
	list   []string // explicit per-code strings, when given as an array
}

// cidSeg is a stretch of codes of one length that all resolve through one
// cidrange; cid is the CID of lo.
type cidSeg struct {
	n      int
	lo, hi uint32
	cid    uint32
}

type cidRange struct {
	lo, hi uint32
	n      int
	cid    uint32
}

// cmap is a parsed CMap: codespace ranges plus either code-to-Unicode
// (ToUnicode) or code-to-CID (encoding) mappings.
type cmap struct {
	name     string
	vertical bool
	space    []codeRange
	uni      map[uint64]string
	uniR     []uniRange
	cid      map[uint64]uint32
	cidR     []cidRange // sorted by lo; see sortCID
	cidSeg   []cidSeg   // non-overlapping, sorted by (n, lo); see sortCID
	parent   *cmap
}

func codeKey(code uint32, n int) uint64 { return uint64(n)<<32 | uint64(code) }

func bytesCode(b []byte) uint32 {
	var v uint32
	for _, c := range b {
		v = v<<8 | uint32(c)
	}
	return v
}

// next splits the next code off s, returning the code, its length and
// whether it lies in a codespace range.
func (c *cmap) next(s []byte) (uint32, int) {
	for m := c; m != nil; m = m.parent {
		if len(m.space) == 0 {
			continue
		}
		for n := 1; n <= 4 && n <= len(s); n++ {
			for _, r := range m.space {
				if len(r.lo) != n {
					continue
				}
				in := true
				for i := 0; i < n; i++ {
					if s[i] < r.lo[i] || s[i] > r.hi[i] {
						in = false
						break
					}
				}
				if in {
					return bytesCode(s[:n]), n
				}
			}
		}
		// No range matched: take as many bytes as the shortest range
		// whose first byte matches, else one byte (as pdf.js does).
		n := 0
		for _, r := range m.space {
			if s[0] >= r.lo[0] && s[0] <= r.hi[0] && (n == 0 || len(r.lo) < n) {
				n = len(r.lo)
			}
		}
		if n == 0 {
			n = 1
		}
		n = min(n, len(s))
		return bytesCode(s[:n]), n
	}
	n := min(2, len(s))
	return bytesCode(s[:n]), n
}

func (c *cmap) lookupCID(code uint32, n int) (uint32, bool) {
	for m := c; m != nil; m = m.parent {
		if v, ok := m.cid[codeKey(code, n)]; ok {
			return v, true
		}
		// The segment with the greatest (n, lo) at or below (n, code).
		i := sort.Search(len(m.cidSeg), func(i int) bool {
			g := m.cidSeg[i]
			return g.n > n || g.n == n && g.lo > code
		}) - 1
		if i >= 0 {
			if g := m.cidSeg[i]; g.n == n && code <= g.hi {
				return g.cid + code - g.lo, true
			}
		}
	}
	return 0, false
}

func (c *cmap) lookupUni(code uint32, n int) (string, bool) {
	for m := c; m != nil; m = m.parent {
		if v, ok := m.uni[codeKey(code, n)]; ok {
			return v, true
		}
		for _, r := range m.uniR {
			if code < r.lo || code > r.hi || (r.n != n && n != 0) {
				continue
			}
			off := code - r.lo
			if r.list != nil {
				if off < uint32(len(r.list)) {
					return r.list[off], true
				}
				return "", false
			}
			u := append([]uint16(nil), r.base...)
			if len(u) > 0 {
				u[len(u)-1] += uint16(off)
			}
			return string(utf16.Decode(u)), true
		}
	}
	// A ToUnicode map may use a different code length than the font,
	// such as one-byte entries for a one-byte simple font written as
	// two-byte codes; look the bare value up too.
	if n != 0 {
		for m := c; m != nil; m = m.parent {
			for kn := 1; kn <= 4; kn++ {
				if v, ok := m.uni[codeKey(code, kn)]; ok {
					return v, true
				}
			}
		}
	}
	return "", false
}

func utf16Units(b []byte) []uint16 {
	u := make([]uint16, 0, (len(b)+1)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
	}
	if len(b)%2 == 1 {
		u = append(u, uint16(b[len(b)-1]))
	}
	return u
}

// decodeUnicodeDst decodes a bfchar/bfrange destination: UTF-16BE, or a
// single byte; some writers put UTF-8 or Latin-1 there.
func decodeUnicodeDst(b []byte) string {
	if len(b) == 1 {
		return string(rune(b[0]))
	}
	if len(b)%2 == 1 && utf8.Valid(b) {
		return string(b)
	}
	s := string(utf16.Decode(utf16Units(b)))
	return s
}

// parseCMap parses a CMap stream. lookup resolves usecmap names.
func parseCMap(data []byte, lookup func(string) *cmap) *cmap {
	c := &cmap{uni: map[uint64]string{}, cid: map[uint64]uint32{}}
	l := newMemLexer(data)
	var stack []Object
	pop := func() Object {
		if len(stack) == 0 {
			return nil
		}
		o := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return o
	}
	count := 0
	for count < 1<<22 {
		count++
		t := l.token()
		switch t.kind {
		case tEOF:
			goto done
		case tArrayOpen:
			l.unread(t)
			o, err := l.object(0)
			if err != nil {
				goto done
			}
			stack = append(stack, o)
			continue
		case tString:
			stack = append(stack, String(t.s))
			continue
		case tInt:
			stack = append(stack, t.i)
			continue
		case tName:
			stack = append(stack, Name(t.s))
			continue
		case tDictOpen, tDictClose, tReal:
			continue
		case tKeyword:
		default:
			continue
		}
		switch t.s {
		case "usecmap":
			if n, ok := pop().(Name); ok && lookup != nil {
				c.parent = lookup(string(n))
			}
		case "def":
			v := pop()
			k, _ := pop().(Name)
			switch k {
			case "CMapName":
				if n, ok := v.(Name); ok {
					c.name = string(n)
				}
			case "WMode":
				if i, ok := v.(int64); ok && i == 1 {
					c.vertical = true
				}
			}
		case "begincodespacerange", "beginbfchar", "beginbfrange", "begincidrange", "begincidchar", "beginnotdefrange", "beginnotdefchar":
			stack = stack[:0]
		case "endcodespacerange":
			for i := 0; i+1 < len(stack); i += 2 {
				lo, ok1 := stack[i].(String)
				hi, ok2 := stack[i+1].(String)
				if !ok1 || !ok2 || len(lo) != len(hi) || len(lo) < 1 || len(lo) > 4 || len(c.space) >= maxCodespaceRanges {
					continue
				}
				dup := false
				for _, r := range c.space {
					if string(r.lo) == string(lo) && string(r.hi) == string(hi) {
						dup = true
						break
					}
				}
				if !dup {
					c.space = append(c.space, codeRange{[]byte(lo), []byte(hi)})
				}
			}
			stack = stack[:0]
		case "endbfchar":
			for i := 0; i+1 < len(stack); i += 2 {
				src, ok := stack[i].(String)
				if !ok || len(src) == 0 || len(src) > 4 {
					continue
				}
				var dst string
				switch v := stack[i+1].(type) {
				case String:
					dst = decodeUnicodeDst([]byte(v))
				case Name:
					dst = glyphUnicode(string(v))
				}
				if len(c.uni) < maxCMapEntries {
					c.uni[codeKey(bytesCode([]byte(src)), len(src))] = capCodeText(dst)
				}
			}
			stack = stack[:0]
		case "endbfrange":
			for i := 0; i+2 < len(stack); i += 3 {
				lo, ok1 := stack[i].(String)
				hi, ok2 := stack[i+1].(String)
				if !ok1 || !ok2 || len(lo) == 0 || len(lo) > 4 || len(hi) != len(lo) {
					continue
				}
				r := uniRange{lo: bytesCode([]byte(lo)), hi: bytesCode([]byte(hi)), n: len(lo)}
				if r.hi < r.lo {
					continue
				}
				switch v := stack[i+2].(type) {
				case String:
					r.base = utf16Units([]byte(v))
					if len(v) == 1 {
						r.base = []uint16{uint16(v[0])}
					}
					if len(r.base) > maxCodeText {
						r.base = r.base[:maxCodeText]
					}
				case Array:
					for _, e := range v {
						s, _ := e.(String)
						r.list = append(r.list, capCodeText(decodeUnicodeDst([]byte(s))))
					}
				default:
					continue
				}
				if r.list != nil {
					// Expand array ranges into the map: each code has
					// its own string in the file, so the cost is bounded
					// by the file's bytes. Codes past the array map to
					// nothing.
					for k, dst := range r.list {
						if uint32(k) > r.hi-r.lo || len(c.uni) >= maxCMapEntries {
							break
						}
						c.uni[codeKey(r.lo+uint32(k), r.n)] = dst
					}
					continue
				}
				if r.hi-r.lo < 256 {
					// Expand small ranges into the map for speed.
					if len(c.uni)+int(r.hi-r.lo)+1 > maxCMapEntries {
						continue
					}
					for code := r.lo; code <= r.hi; code++ {
						u := append([]uint16(nil), r.base...)
						if len(u) > 0 {
							u[len(u)-1] += uint16(code - r.lo)
						}
						c.uni[codeKey(code, r.n)] = string(utf16.Decode(u))
					}
					continue
				}
				if len(c.uniR) < maxCMapRanges {
					c.uniR = append(c.uniR, r)
				}
			}
			stack = stack[:0]
		case "endcidchar":
			for i := 0; i+1 < len(stack); i += 2 {
				src, ok := stack[i].(String)
				cid, ok2 := stack[i+1].(int64)
				if ok && ok2 && len(src) > 0 && len(src) <= 4 && cid >= 0 && len(c.cid) < maxCMapEntries {
					c.cid[codeKey(bytesCode([]byte(src)), len(src))] = uint32(cid)
				}
			}
			stack = stack[:0]
		case "endcidrange":
			for i := 0; i+2 < len(stack); i += 3 {
				lo, ok1 := stack[i].(String)
				hi, ok2 := stack[i+1].(String)
				cid, ok3 := stack[i+2].(int64)
				if ok1 && ok2 && ok3 && len(lo) > 0 && len(lo) <= 4 && len(hi) == len(lo) && cid >= 0 {
					r := cidRange{bytesCode([]byte(lo)), bytesCode([]byte(hi)), len(lo), uint32(cid)}
					if r.hi >= r.lo && len(c.cidR) < maxCIDRanges {
						c.cidR = append(c.cidR, r)
					}
				}
			}
			stack = stack[:0]
		case "endnotdefrange", "endnotdefchar":
			stack = stack[:0]
		default:
			if len(stack) > 1<<16 {
				stack = stack[:0]
			}
		}
	}
done:
	c.sortCID()
	return c
}

// sortCID orders the CID ranges by their first code and flattens them,
// per code length, into non-overlapping segments for binary search. Where
// ranges nest or overlap, the one starting last (the later one in the
// stream among equal starts) answers, so a lookup costs O(log ranges)
// however the ranges are laid out.
func (c *cmap) sortCID() {
	sort.SliceStable(c.cidR, func(i, j int) bool {
		a, b := c.cidR[i], c.cidR[j]
		if a.n != b.n {
			return a.n < b.n
		}
		return a.lo < b.lo
	})
	c.cidSeg = c.cidSeg[:0]
	var stack []cidRange // active ranges; the top has the greatest start
	var pos uint64       // first code not yet emitted
	emit := func(to uint64, r cidRange) {
		if pos <= to {
			c.cidSeg = append(c.cidSeg, cidSeg{r.n, uint32(pos), uint32(to), r.cid + uint32(pos) - r.lo})
			pos = to + 1
		}
	}
	flush := func(below uint64) { // finish ranges ending before below
		for len(stack) > 0 && uint64(stack[len(stack)-1].hi) < below {
			r := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			emit(uint64(r.hi), r)
		}
	}
	for i, r := range c.cidR {
		if i > 0 && c.cidR[i-1].n != r.n {
			flush(1 << 40)
			pos = 0
		}
		flush(uint64(r.lo))
		if len(stack) > 0 && r.lo > 0 {
			emit(uint64(r.lo)-1, stack[len(stack)-1])
		}
		pos = max(pos, uint64(r.lo))
		stack = append(stack, r)
	}
	flush(1 << 40)
}

// identityCMap is Identity-H / Identity-V: two-byte codes equal to CIDs.
func identityCMap(vertical bool) *cmap {
	name := "Identity-H"
	if vertical {
		name = "Identity-V"
	}
	c := &cmap{
		name:     name,
		vertical: vertical,
		space:    []codeRange{{[]byte{0, 0}, []byte{0xff, 0xff}}},
		cidR:     []cidRange{{0, 0xffff, 2, 0}},
	}
	c.sortCID()
	return c
}

// legacyCMap describes a predefined CJK CMap by the byte encoding its
// codes use, so text can be decoded without Adobe's CMap files.
type legacyCMap struct {
	textenc  string // WHATWG encoding label; "utf-16be" for UCS2/UTF16
	vertical bool
	space    []codeRange
}

func predefinedCMap(name string) *legacyCMap {
	v := strings.HasSuffix(name, "-V")
	two := []codeRange{{[]byte{0, 0}, []byte{0xff, 0xff}}}
	switch {
	case strings.Contains(name, "UCS2") || strings.Contains(name, "UTF16"):
		return &legacyCMap{"utf-16be", v, two}
	case strings.Contains(name, "RKSJ"):
		return &legacyCMap{"shift_jis", v, []codeRange{
			{[]byte{0x00}, []byte{0x80}}, {[]byte{0xa0}, []byte{0xdf}},
			{[]byte{0x81, 0x40}, []byte{0x9f, 0xfc}}, {[]byte{0xe0, 0x40}, []byte{0xfc, 0xfc}},
		}}
	case strings.HasPrefix(name, "EUC-") || strings.HasPrefix(name, "Ext-") && strings.Contains(name, "EUC") || name == "H" || name == "V":
		return &legacyCMap{"euc-jp", v, []codeRange{
			{[]byte{0x00}, []byte{0x80}}, {[]byte{0x8e, 0xa0}, []byte{0x8e, 0xdf}},
			{[]byte{0xa1, 0xa1}, []byte{0xfe, 0xfe}},
		}}
	case strings.HasPrefix(name, "GB") || strings.HasPrefix(name, "UniGB"):
		return &legacyCMap{"gb18030", v, []codeRange{
			{[]byte{0x00}, []byte{0x80}}, {[]byte{0x81, 0x40}, []byte{0xfe, 0xfe}},
		}}
	case strings.HasPrefix(name, "B5") || strings.HasPrefix(name, "ETen") || strings.HasPrefix(name, "HKscs") || strings.HasPrefix(name, "ETHK"):
		return &legacyCMap{"big5", v, []codeRange{
			{[]byte{0x00}, []byte{0x80}}, {[]byte{0xa1, 0x40}, []byte{0xfe, 0xfe}},
		}}
	case strings.HasPrefix(name, "KSC"):
		return &legacyCMap{"euc-kr", v, []codeRange{
			{[]byte{0x00}, []byte{0x80}}, {[]byte{0x81, 0x41}, []byte{0xfe, 0xfe}},
		}}
	}
	return nil
}
