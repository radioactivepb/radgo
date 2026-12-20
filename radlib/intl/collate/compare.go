package collate

import (
	"sort"

	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

// Strength is the number of levels compared. It names the UCA levels for
// reference only: no function of this package takes a Strength, and
// Options selects the levels with Intl.Collator's Sensitivity strings
// ("base" is Primary, "accent" Secondary, "case" Primary with the case
// level, "variant" Tertiary).
type Strength int

// The comparison strengths (UCA levels).
const (
	Primary Strength = iota + 1
	Secondary
	Tertiary
	Quaternary
	Identical
)

// CaseFirst selects whether upper or lower case sorts first at the
// tertiary level (or the case level, when it is on). It is for reference
// only: no function of this package takes a CaseFirst; set
// Options.CaseFirst to "upper", "lower" or "false" instead.
type CaseFirst int

// The caseFirst values.
const (
	CaseFirstOff CaseFirst = iota
	CaseFirstLower
	CaseFirstUpper
)

// settings are the attributes that affect comparison (ICU's
// CollationSettings).
type settings struct {
	strength    Strength
	shifted     bool   // alternate=shifted
	variableTop uint32 // last variable primary
	caseFirst   CaseFirst
	caseLevel   bool
	backwards   bool // French secondary
	numeric     bool
	reorder     []string // script reordering codes, as given
	// rank is the position of each script group (an index into
	// rootData.groups) after reordering, or nil without reordering.
	rank []int
}

func defaultSettings(r *rootData) settings {
	s := settings{strength: Tertiary}
	s.variableTop = r.groupTop("punct")
	return s
}

// groupIndex returns the index of the script group that holds primary
// p, -1 below the first group (ignorables and specials) and len(groups)
// for trailing primaries.
func (r *rootData) groupIndex(p uint32) int {
	if p>>24 >= trailWeightByte {
		return len(r.groups)
	}
	top := p >> 16
	i := sort.Search(len(r.groups), func(i int) bool { return r.groups[i].start > top })
	return i - 1
}

// groupTop returns the last primary of the special group with the given
// code (space, punct, symbol or currency).
func (r *rootData) groupTop(code string) uint32 {
	for i, g := range r.groups {
		for _, c := range g.codes {
			if c == code && i+1 < len(r.groups) {
				return r.groups[i+1].start<<16 - 1
			}
		}
	}
	return 0
}

func (r *rootData) findGroup(code string) int {
	switch code {
	case "Hrkt", "Hira":
		code = "Kana"
	case "Hans", "Hant":
		code = "Hani"
	}
	for i, g := range r.groups {
		for _, c := range g.codes {
			if c == code {
				return i
			}
		}
	}
	return -1
}

var specialGroups = []string{"space", "punct", "symbol", "currency", "digit"}

// setReorder computes the group ranks for a list of reorder codes, as
// ICU's CollationData::makeReorderRanges orders them: special groups
// that are not listed keep their place at the start, then the listed
// groups up to "Zzzz" (others), then all groups not listed in their
// usual order, then the groups listed after "Zzzz". Codes must be
// valid; unknown ones are ignored.
func (s *settings) setReorder(r *rootData, codes []string) {
	s.reorder = nil
	s.rank = nil
	if len(codes) == 0 || len(codes) == 1 && codes[0] == "Zzzz" {
		return
	}
	s.reorder = append([]string(nil), codes...)
	n := len(r.groups)
	rank := make([]int, n)
	for i := range rank {
		rank[i] = -1
	}
	next := 0
	place := func(i int) {
		if i >= 0 && rank[i] < 0 {
			rank[i] = next
			next++
		}
	}
	listed := map[int]bool{}
	for _, c := range codes {
		listed[r.findGroup(c)] = true
	}
	for _, sp := range specialGroups {
		if i := r.findGroup(sp); !listed[i] {
			place(i)
		}
	}
	zzzz := len(codes)
	for k, c := range codes {
		if c == "Zzzz" {
			zzzz = k
			break
		}
		place(r.findGroup(c))
	}
	tail := next + n // rank space for the codes after Zzzz
	for i := range rank {
		if rank[i] < 0 && !listedAfter(r, codes[min(zzzz+1, len(codes)):], i) {
			place(i)
		}
	}
	next = tail
	for _, c := range codes[min(zzzz+1, len(codes)):] {
		place(r.findGroup(c))
	}
	s.rank = rank
}

func listedAfter(r *rootData, codes []string, i int) bool {
	for _, c := range codes {
		if r.findGroup(c) == i {
			return true
		}
	}
	return false
}

// reorderKey maps a primary to a value that sorts in reordered script
// order.
func (s *settings) reorderKey(r *rootData, p uint32) uint64 {
	if s.rank == nil {
		return uint64(p)
	}
	i := r.groupIndex(p)
	var k uint64
	switch {
	case i < 0:
		k = 0
	case i >= len(r.groups):
		k = 1 << 20
	default:
		k = uint64(s.rank[i]) + 1
	}
	return k<<32 | uint64(p)
}

// compareCEs compares two CE sequences up to the quaternary level (ICU's
// CollationCompare::compareUpToQuaternary). Both must end with noCE.
// Variable CEs in a and b are modified in place when shifted.
func (s *settings) compareCEs(r *rootData, a, b []uint64) int {
	var variableTop uint32
	if s.shifted {
		variableTop = s.variableTop + 1
	}
	anyVariable := false
	ia, ib := 0, 0
	// fetch returns the next non-ignorable primary, shifting variable CEs.
	fetch := func(ces []uint64, i *int) uint32 {
		for {
			ce := ces[*i]
			*i++
			p := uint32(ce >> 32)
			if p < variableTop && p > mergeSeparatorPri {
				anyVariable = true
				for {
					ces[*i-1] = ce &^ 0xffffffff
					for {
						ce = ces[*i]
						*i++
						p = uint32(ce >> 32)
						if p != 0 {
							break
						}
						ces[*i-1] = 0
					}
					if !(p < variableTop && p > mergeSeparatorPri) {
						break
					}
				}
			}
			if p != 0 {
				return p
			}
		}
	}
	for {
		pa := fetch(a, &ia)
		pb := fetch(b, &ib)
		if pa != pb {
			ka, kb := s.reorderKey(r, pa), s.reorderKey(r, pb)
			if ka < kb {
				return -1
			}
			return 1
		}
		if pa == noCEPrimary {
			break
		}
	}
	if s.strength >= Secondary {
		if c := compareSecondary(a, b, s.backwards); c != 0 {
			return c
		}
	}
	if s.caseLevel {
		ia, ib = 0, 0
		for {
			var ca, la, cb uint32
			if s.strength == Primary {
				for {
					ce := a[ia]
					ia++
					ca = uint32(ce)
					if ce>>32 != 0 && ca != 0 {
						break
					}
				}
				la = ca
				ca &= caseMask
				for {
					ce := b[ib]
					ib++
					cb = uint32(ce)
					if ce>>32 != 0 && cb != 0 {
						break
					}
				}
				cb &= caseMask
			} else {
				for {
					ca = uint32(a[ia])
					ia++
					if ca > 0xffff {
						break
					}
				}
				la = ca
				ca &= caseMask
				for {
					cb = uint32(b[ib])
					ib++
					if cb > 0xffff {
						break
					}
				}
				cb &= caseMask
			}
			if ca != cb {
				if (ca < cb) != (s.caseFirst == CaseFirstUpper) {
					return -1
				}
				return 1
			}
			if la>>16 == noCEWeight16 {
				break
			}
		}
	}
	if s.strength <= Secondary {
		return 0
	}
	mask := uint32(onlyTertiaryMask)
	if !s.caseLevel && s.caseFirst != CaseFirstOff {
		mask = caseMask | onlyTertiaryMask
	}
	upperFirst := !s.caseLevel && s.caseFirst == CaseFirstUpper
	ia, ib = 0, 0
	var anyQuaternaries uint32
	for {
		var la, ta, lb, tb uint32
		for {
			la = uint32(a[ia])
			ia++
			anyQuaternaries |= la
			if ta = la & mask; ta != 0 {
				break
			}
		}
		for {
			lb = uint32(b[ib])
			ib++
			anyQuaternaries |= lb
			if tb = lb & mask; tb != 0 {
				break
			}
		}
		if ta != tb {
			if upperFirst {
				if ta > noCEWeight16 {
					if la > 0xffff {
						ta ^= caseMask
					} else {
						ta += 0x4000
					}
				}
				if tb > noCEWeight16 {
					if lb > 0xffff {
						tb ^= caseMask
					} else {
						tb += 0x4000
					}
				}
			}
			if ta < tb {
				return -1
			}
			return 1
		}
		if ta == noCEWeight16 {
			break
		}
	}
	if s.strength == Tertiary {
		return 0
	}
	if !anyVariable && anyQuaternaries&quaternaryMask == 0 {
		return 0
	}
	quat := func(ces []uint64, i *int) uint32 {
		for {
			ce := ces[*i]
			*i++
			q := uint32(ce) & 0xffff
			if q <= noCEWeight16 {
				q = uint32(ce >> 32)
			} else {
				q |= 0xffffff3f
			}
			if q != 0 {
				return q
			}
		}
	}
	ia, ib = 0, 0
	for {
		qa, qb := quat(a, &ia), quat(b, &ib)
		if qa != qb {
			if s.reorderKey(r, qa) < s.reorderKey(r, qb) {
				return -1
			}
			return 1
		}
		if qa == noCEPrimary {
			break
		}
	}
	return 0
}

func compareSecondary(a, b []uint64, backwards bool) int {
	if !backwards {
		ia, ib := 0, 0
		for {
			var sa, sb uint32
			for sa == 0 {
				sa = uint32(a[ia]) >> 16
				ia++
			}
			for sb == 0 {
				sb = uint32(b[ib]) >> 16
				ib++
			}
			if sa != sb {
				if sa < sb {
					return -1
				}
				return 1
			}
			if sa == noCEWeight16 {
				return 0
			}
		}
	}
	// Backwards within segments separated by merge separators.
	sa0, sb0 := 0, 0
	for {
		la := sa0
		var p uint32
		for {
			p = uint32(a[la] >> 32)
			if p > mergeSeparatorPri || p == 0 {
				la++
				continue
			}
			break
		}
		lb := sb0
		for {
			q := uint32(b[lb] >> 32)
			if q > mergeSeparatorPri || q == 0 {
				lb++
				continue
			}
			break
		}
		ia, ib := la, lb
		for {
			var sa, sb uint32
			for sa == 0 && ia > sa0 {
				ia--
				sa = uint32(a[ia]) >> 16
			}
			for sb == 0 && ib > sb0 {
				ib--
				sb = uint32(b[ib]) >> 16
			}
			if sa != sb {
				if sa < sb {
					return -1
				}
				return 1
			}
			if sa == 0 {
				break
			}
		}
		if p == noCEPrimary {
			return 0
		}
		sa0, sb0 = la+1, lb+1
	}
}

// nfd returns the canonical decomposition of s, canonically ordered.
func nfd(s []rune) []rune {
	out := make([]rune, 0, len(s))
	for _, c := range s {
		if d := norm.Decomposition(c, false); d != nil {
			out = append(out, d...)
		} else {
			out = append(out, c)
		}
	}
	// Canonical ordering: stable sort of each run of non-starters.
	for i := 0; i < len(out); {
		if norm.CombiningClass(out[i]) == 0 {
			i++
			continue
		}
		j := i
		for j < len(out) && norm.CombiningClass(out[j]) != 0 {
			j++
		}
		if j-i > 1 {
			run := out[i:j]
			sort.SliceStable(run, func(x, y int) bool {
				return norm.CombiningClass(run[x]) < norm.CombiningClass(run[y])
			})
		}
		i = j
	}
	return out
}

// compareRunes compares two NFD strings with settings s over table t.
func (t *table) compareNFD(s *settings, a, b []rune) int {
	ia := iter{t: t, numeric: s.numeric}
	ia.appendCEs(a, 0)
	ia.ces = append(ia.ces, noCE)
	ib := iter{t: t, numeric: s.numeric}
	ib.appendCEs(b, 0)
	ib.ces = append(ib.ces, noCE)
	if c := s.compareCEs(t.root, ia.ces, ib.ces); c != 0 {
		return c
	}
	if s.strength == Identical {
		return compareRunes(a, b)
	}
	return 0
}
