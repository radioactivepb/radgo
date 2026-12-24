package shape

import (
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"testing"
)

// gsubShared builds a GSUB table whose DFLT script lists the features
// tags, which all point at one feature table: it claims claimed lookups
// and holds the first present of them, lookup 0 each time or, with
// distinct set, 0, 1, 2 and so on. The LookupList has lookups empty
// lookups.
func gsubShared(tags []string, lookups, claimed, present int, distinct bool) []byte {
	var t []byte
	u16 := func(v int) { t = binary.BigEndian.AppendUint16(t, uint16(v)) }
	k := len(tags)
	features := 10 + 18 + 2*k
	lookupList := features + 2 + 6*k
	feature := lookupList + 2 + 2*lookups + 6
	u16(1)
	u16(0)
	u16(10)
	u16(features)
	u16(lookupList)
	u16(1)
	t = append(t, "DFLT"...)
	u16(8)
	u16(4) // defaultLangSys
	u16(0)
	u16(0)
	u16(0xFFFF)
	u16(k)
	for i := range k {
		u16(i)
	}
	u16(k)
	for _, tag := range tags {
		t = append(t, tag...)
		u16(feature - features)
	}
	u16(lookups)
	for range lookups {
		u16(2 + 2*lookups)
	}
	u16(1) // an empty SingleSubst lookup
	u16(0)
	u16(0)
	u16(0) // FeatureParams
	u16(claimed)
	for i := range present {
		if distinct {
			u16(i)
		} else {
			u16(0)
		}
	}
	return t
}

func manyFeatures(n int) (tags []string, user []Feature) {
	for i := range n {
		tag := fmt.Sprintf("z%03d", i)
		tags = append(tags, tag)
		user = append(user, Feature{Tag: tag, Value: 1})
	}
	return
}

// A plan holds each lookup once, however long the lists that its features
// share, and costs what the table holds, not what it claims (#309).
func TestPlanSharedLookupList(t *testing.T) {
	tags, user := manyFeatures(40)
	for _, c := range []struct {
		name             string
		claimed, present int
		want             int // lookups in the plan
	}{
		{"claims more than the table holds", 65535, 0, 0},
		{"one lookup many times", 30000, 30000, 1},
	} {
		f := loadTestFont(t)
		f.gsub, f.gpos = parseLayout(gsubShared(tags, 1, c.claimed, c.present, false), false), nil
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		Shape(f, []rune("a"), &Options{Features: user})
		runtime.ReadMemStats(&m1)
		if got := m1.TotalAlloc - m0.TotalAlloc; got > 1<<20 {
			t.Errorf("%s: making the plan allocated %d KB", c.name, got>>10)
		}
		if len(f.plans) != 1 {
			t.Fatalf("%s: %d plans cached", c.name, len(f.plans))
		}
		for _, p := range f.plans {
			if l := p.m.lookups[0]; len(l) != c.want || cap(l) != c.want {
				t.Errorf("%s: the plan has %d lookups with room for %d, want %d", c.name, len(l), cap(l), c.want)
			}
		}
	}
}

// Options.WorkLeft sees what a plan costs beyond what real fonts make it cost
// (#309).
func TestPlanChargedToWork(t *testing.T) {
	tags, user := manyFeatures(40)
	f := loadTestFont(t)
	f.gsub, f.gpos = parseLayout(gsubShared(tags, 1, 30000, 30000, false), false), nil
	work := 100
	if got := Shape(f, []rune("a"), &Options{Features: user, WorkLeft: &work}); len(got) != 1 {
		t.Fatalf("with little work left: %d glyphs", len(got))
	}
	if work != 0 {
		t.Errorf("with little work left: %d left, want 0", work)
	}
	work = 1 << 20
	Shape(f, []rune("a"), &Options{Features: user, WorkLeft: &work})
	used := 1<<20 - work
	if used < maxPlanLookups-planFreeLookups || used > maxPlanLookups {
		t.Errorf("the first call took %d work, want about %d", used, maxPlanLookups-planFreeLookups)
	}
	work = 1 << 20
	Shape(f, []rune("a"), &Options{Features: user, WorkLeft: &work})
	if used := 1<<20 - work; used > 100 {
		t.Errorf("with the plan cached, a call took %d work", used)
	}

	// A real font's plan takes none.
	g := loadTestFont(t)
	first, second := 1<<20, 1<<20
	Shape(g, []rune("fi"), &Options{WorkLeft: &first})
	Shape(g, []rune("fi"), &Options{WorkLeft: &second})
	if first != second {
		t.Errorf("a real font's first call left %d work, its second %d", first, second)
	}
}

// The plans a Font caches are bounded by what they hold, not only by their
// number (#309).
func TestPlanCacheSize(t *testing.T) {
	const lookups = 5000
	f := loadTestFont(t)
	f.gsub, f.gpos = parseLayout(gsubShared([]string{"liga"}, lookups, lookups, lookups, true), false), nil
	for i := range 2 * maxPlanSize / lookups {
		Shape(f, []rune("a"), &Options{Features: []Feature{{Tag: fmt.Sprintf("z%03d", i), Value: 1}}})
	}
	held := 0
	for _, p := range f.plans {
		held += cap(p.m.lookups[0])
	}
	if held < lookups || held > maxPlanSize {
		t.Errorf("%d cached plans hold %d lookups, want at most %d", len(f.plans), held, maxPlanSize)
	}
}

// A plan cut short for lack of work is made once, and the cache does not
// change what a call gets or pays (#320).
func TestPlanCutCached(t *testing.T) {
	const lookups = 3000 // more than planFreeLookups
	f := loadTestFont(t)
	f.gsub, f.gpos = parseLayout(gsubShared([]string{"liga"}, lookups, lookups, lookups, true), false), nil
	props := segmentProps{dir: LTR, script: "Latn"}
	get := func(spare int) (*plan, int) {
		p, cost := f.planFor(props, nil, spare)
		if want := min(planFreeLookups+min(spare, maxPlanLookups), lookups); len(p.m.lookups[0]) != want {
			t.Errorf("spare %d: %d lookups, want %d", spare, len(p.m.lookups[0]), want)
		}
		return p, cost
	}
	// Twice each: cut plans, then the full one, then the cut ones again,
	// which the cached full plan does not stand in for.
	var first []*plan
	for range 2 {
		for i, spare := range []int{0, 100, math.MaxInt, 0, 100} {
			p, cost := get(spare)
			if len(first) == i {
				first = append(first, p)
			} else if p != first[i] {
				t.Errorf("spare %d: the plan was made again", spare)
			}
			if want := min(spare, lookups-planFreeLookups); spare != math.MaxInt && cost != want {
				t.Errorf("spare %d: cost %d, want %d", spare, cost, want)
			}
		}
	}
	if len(f.plans) != 3 {
		t.Errorf("%d plans cached, want 3", len(f.plans))
	}
	// A limit that covers all the lookups takes the full plan.
	if p, cost := get(lookups - planFreeLookups); p != first[2] || cost != 0 {
		t.Errorf("with just enough to spare: cost %d, the full plan: %v", cost, p == first[2])
	}
}

// A language system that lists more features than any real font is not
// gone through whole for every new plan (#320).
func TestLangSysFeaturesBounded(t *testing.T) {
	var tags []string
	for i := range 6000 {
		tags = append(tags, fmt.Sprintf("%04d", i))
	}
	tb := parseLayout(gsubShared(tags, 1, 0, 0, false), false)
	m := tb.featuresMap(0, defaultLangSys)
	if len(m) != maxLangSysFeatures || m[tagOf("0000")] != 0 || m[tagOf("4095")] != 4095 {
		t.Errorf("%d features taken, want the first %d", len(m), maxLangSysFeatures)
	}
}
