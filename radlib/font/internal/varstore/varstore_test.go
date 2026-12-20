package varstore

import (
	"encoding/binary"
	"errors"
	"sync"
	"testing"
)

// store builds an item variation store with one axis, two regions (peak
// -1 and peak +1) and one item variation data subtable of the given
// word count and rows.
func store(wordCount uint16, rows [][]int32) []byte {
	be := binary.BigEndian
	var b []byte
	u16 := func(v int) { b = be.AppendUint16(b, uint16(v)) }
	u32 := func(v int) { b = be.AppendUint32(b, uint32(v)) }
	u16(1)  // format
	u32(12) // region list
	u16(1)  // one data subtable
	u32(12 + 4 + 12)
	// Region list at 12: 1 axis, 2 regions.
	u16(1)
	u16(2)
	u16(-0x4000 & 0xFFFF)
	u16(-0x4000 & 0xFFFF)
	u16(0)
	u16(0)
	u16(0x4000)
	u16(0x4000)
	// Item variation data.
	u16(len(rows))
	u16(int(wordCount))
	u16(2)
	u16(0)
	u16(1)
	long := wordCount&0x8000 != 0
	wc := int(wordCount & 0x7FFF)
	for _, r := range rows {
		for i, v := range r {
			switch {
			case i < wc && long:
				u32(int(v))
			case i < wc || long:
				u16(int(v))
			default:
				b = append(b, byte(int8(v)))
			}
		}
	}
	return b
}

func TestDelta(t *testing.T) {
	for _, tc := range []struct {
		name string
		wc   uint16
		rows [][]int32
	}{
		{"bytes", 0, [][]int32{{10, -20}, {-7, 100}}},
		{"words", 2, [][]int32{{1000, -2000}, {-7, 30000}}},
		{"mixed", 1, [][]int32{{1000, -20}, {-7000, 100}}},
		{"long", 0x8002, [][]int32{{100000, -20}, {-7, -70000}}},
		{"long mixed", 0x8001, [][]int32{{100000, -20}, {-7, 30000}}},
	} {
		rows := tc.rows
		s, err := Parse(store(tc.wc, rows))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for _, c := range []int16{-0x4000, -0x2000, 0, 0x2000, 0x4000} {
			sc := s.Scalars([]int16{c})
			for item, r := range rows {
				var want float32
				switch {
				case c < 0:
					want = float32(r[0]) * float32(-c) / 0x4000
				case c > 0:
					want = float32(r[1]) * float32(c) / 0x4000
				}
				if got := s.Delta(0, item, sc); got != want {
					t.Errorf("%s: coord %d item %d: delta %v, want %v", tc.name, c, item, got, want)
				}
			}
		}
		sc := s.Scalars([]int16{0x4000})
		if s.Delta(0, 2, sc) != 0 || s.Delta(1, 0, sc) != 0 || s.DeltaIndex(0xFFFFFFFF, sc) != 0 || s.Delta(-1, 0, sc) != 0 {
			t.Errorf("%s: missing items have deltas", tc.name)
		}
		if s.DeltaIndex(1, sc) != s.Delta(0, 1, sc) {
			t.Errorf("%s: DeltaIndex disagrees with Delta", tc.name)
		}
	}
}

func TestRegionAxisScalar(t *testing.T) {
	for _, tc := range []struct {
		coord, start, peak, end int
		want                    float32
	}{
		{0, 0, 0, 0, 1},
		{100, 0, 0x4000, 0x4000, 100.0 / 0x4000},
		{0, 0, 0x4000, 0x4000, 0},
		{-100, 0, 0x4000, 0x4000, 0},
		{0x3000, 0x1000, 0x2000, 0x3000, 0},
		{0x2800, 0x1000, 0x2000, 0x3000, 0.5},
		{0x1800, 0x1000, 0x2000, 0x3000, 0.5},
		{0x1800, 0x2000, 0x1000, 0x3000, 1},  // start > peak: invalid, 1
		{0x1800, -0x1000, 0x2000, 0x3000, 1}, // crosses zero: invalid, 1
	} {
		if got := RegionAxisScalar(tc.coord, tc.start, tc.peak, tc.end); got != tc.want {
			t.Errorf("RegionAxisScalar(%#x, %#x, %#x, %#x) = %v, want %v", tc.coord, tc.start, tc.peak, tc.end, got, tc.want)
		}
	}
}

func TestDeltaSetMap(t *testing.T) {
	// Format 0, 2-byte entries with 4 inner bits: (1, 2), (3, 15).
	m := ParseDeltaSetMap([]byte{0, 0x13, 0, 2, 0x00, 0x12, 0x00, 0x3F})
	if m == nil {
		t.Fatal("ParseDeltaSetMap failed")
	}
	for _, tc := range []struct{ i, outer, inner int }{{0, 1, 2}, {1, 3, 15}, {5, 3, 15}, {-1, 1, 2}} {
		if o, in := m.Lookup(tc.i); o != tc.outer || in != tc.inner {
			t.Errorf("Lookup(%d) = (%d, %d), want (%d, %d)", tc.i, o, in, tc.outer, tc.inner)
		}
	}
	var nilMap *DeltaSetMap
	if o, in := nilMap.Lookup(0x30005); o != 3 || in != 5 {
		t.Errorf("identity Lookup = (%d, %d)", o, in)
	}
	if ParseDeltaSetMap([]byte{0, 0x13, 0, 3, 0, 0}) != nil {
		t.Error("a map longer than its data parsed")
	}
	if ParseDeltaSetMap([]byte{2, 0, 0, 0}) != nil {
		t.Error("format 2 parsed")
	}
}

// FuzzStore checks that hostile stores and maps never panic and that
// every delta is finite.
func FuzzStore(f *testing.F) {
	f.Add(store(1, [][]int32{{10, -20}, {-7, 100}}), []byte{0, 0x13, 0, 2, 0x00, 0x12, 0x00, 0x3F})
	f.Add(store(0x8001, [][]int32{{100000, -20}}), []byte{1, 0x3F, 0, 0, 0, 1, 0, 0, 0, 1})
	f.Fuzz(func(t *testing.T, b, m []byte) {
		s, _ := Parse(b)
		dm := ParseDeltaSetMap(m)
		for _, c := range [][]int16{{-0x4000}, {0x2000, -0x1000}, {0x4000, 0x4000, 0x4000}} {
			sc := s.Scalars(c)
			if len(sc) != s.NumRegions() {
				t.Fatalf("%d scalars for %d regions", len(sc), s.NumRegions())
			}
			for i := range 8 {
				o, in := dm.Lookup(i)
				if d := s.Delta(o, in, sc); d != d {
					t.Fatal("NaN delta")
				}
			}
		}
	})
}

// TestParseHostile checks the store headers that must not parse: a
// region list whose 6*axes*regions wraps int on 32-bit platforms, data
// offsets past the end, and other formats.
func TestParseHostile(t *testing.T) {
	be := binary.BigEndian
	hdr := func(regionOff uint32, nData uint16, tail ...byte) []byte {
		b := be.AppendUint16(nil, 1)
		b = be.AppendUint32(b, regionOff)
		b = be.AppendUint16(b, nData)
		return append(b, tail...)
	}
	for _, tc := range []struct {
		name string
		b    []byte
		want error
	}{
		{"empty", nil, ErrUnsupported},
		{"format 2", []byte{0, 2, 0, 0, 0, 8, 0, 0, 0, 0, 0, 0}, ErrUnsupported},
		// 6*32768*43691 = 65536 mod 2^32.
		{"region wrap", hdr(8, 0, 0x80, 0x00, 0xAA, 0xAB), ErrMalformed},
		{"regions without axes", hdr(8, 0, 0, 0, 0, 1), ErrMalformed},
		{"region list past end", hdr(0xFFFFFFF0, 0), ErrMalformed},
		{"data count past end", hdr(8, 0xFFFF, 0, 0, 0, 0), ErrMalformed},
		{"data offset past end", hdr(8, 1, 0xFF, 0xFF, 0xFF, 0xF0, 0, 0, 0, 0), ErrMalformed},
		{"data offset negative on 386", hdr(8, 1, 0x80, 0, 0, 0, 0, 0, 0, 0), ErrMalformed},
		// No data count: HarfBuzz's minimum store is 8 bytes.
		{"6 bytes", hdr(0, 0)[:6], ErrMalformed},
		{"7 bytes", hdr(0, 0)[:7], ErrMalformed},
	} {
		if _, err := Parse(tc.b); !errors.Is(err, tc.want) {
			t.Errorf("%s: err %v, want %v", tc.name, err, tc.want)
		}
	}
	var nilStore *Store
	if nilStore.Delta(0, 0, []float32{1}) != 0 || nilStore.Scalars([]int16{1}) != nil || nilStore.NumRegions() != 0 {
		t.Error("a nil store has deltas")
	}
	if _, k := nilStore.DataRegions(0); k != -1 {
		t.Error("a nil store has data")
	}
}

// TestDeltaHostileRows checks items whose rows lie past the data, with
// inner indexes large enough that inner*rowSize would wrap int32.
func TestDeltaHostileRows(t *testing.T) {
	b := store(0x8002, [][]int32{{1, 2}})
	// Claim 65535 items over a single row.
	b[28], b[29] = 0xFF, 0xFF
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	sc := s.Scalars([]int16{0x4000})
	if d := s.Delta(0, 0, sc); d != 2 {
		t.Errorf("row 0: delta %v, want 2", d)
	}
	for _, inner := range []int{1, 2, 0xFFFF, 1 << 30, -1} {
		if d := s.Delta(0, inner, sc); d != 0 {
			t.Errorf("row %d past the data: delta %v", inner, d)
		}
	}
	var m DeltaSetMap
	if o, in := m.Lookup(-5); o != -1 || in != 0xFFFB {
		// An empty map is the identity, as in HarfBuzz.
		t.Errorf("identity Lookup(-5) = (%d, %d)", o, in)
	}
}

// bigStore builds a store of one region and one item whose data names
// that region k times, each with delta 1: k regions per row, the most
// work one delta can take.
func bigStore(k int) []byte {
	be := binary.BigEndian
	var b []byte
	b = be.AppendUint16(b, 1)
	b = be.AppendUint32(b, 12)
	b = be.AppendUint16(b, 1)
	b = be.AppendUint32(b, 12+4+6)
	b = be.AppendUint16(b, 1) // axes
	b = be.AppendUint16(b, 1) // regions
	b = be.AppendUint16(b, 0)
	b = be.AppendUint16(b, 0x4000)
	b = be.AppendUint16(b, 0x4000)
	b = be.AppendUint16(b, 1) // items
	b = be.AppendUint16(b, 0) // no words
	b = be.AppendUint16(b, uint16(k))
	for range k {
		b = be.AppendUint16(b, 0)
	}
	for range k {
		b = append(b, 1)
	}
	return b
}

// TestInstanceMemo checks that an item with 65,535 regions (about 80 µs a
// delta) is computed once per Instance however often it is asked for,
// and that items past the data are not remembered.
func TestInstanceMemo(t *testing.T) {
	for _, k := range []int{memoRegions, 65535} {
		s, err := Parse(bigStore(k))
		if err != nil {
			t.Fatal(err)
		}
		in := NewInstance(s, []int16{0x4000})
		for range 10000 {
			if d := in.DeltaIndex(0); d != float32(k) {
				t.Fatalf("k=%d: delta %v", k, d)
			}
			if in.Delta(0, 1) != 0 || in.Delta(0, -1) != 0 || in.Delta(1, 0) != 0 || in.DeltaIndex(0xFFFFFFFF) != 0 {
				t.Fatalf("k=%d: missing items have deltas", k)
			}
		}
		want := 1
		if k <= memoRegions {
			want = 0
		}
		if in.computed != want || len(in.memo) != want {
			t.Errorf("k=%d: %d computations, %d remembered; want %d", k, in.computed, len(in.memo), want)
		}
	}
	var nilIn *Instance
	if NewInstance(nil, nil) != nil || nilIn.DeltaIndex(0) != 0 {
		t.Error("a nil Instance has deltas")
	}
}

// aliasStore builds the review's hostile store (PR #163 review, finding
// 1): n data offsets, one region (peak +1), and item data naming that
// region k times with one row of deltas 1 but claiming rows items. With
// overlap, the n offsets step one byte apart through a run of 0xFF bytes
// (every count 65,535) instead of all pointing at the same item.
func aliasStore(n, k, rows int, overlap bool) []byte {
	be := binary.BigEndian
	regionOff := 8 + 4*n
	dataOff := regionOff + 10
	b := be.AppendUint16(nil, 1)
	b = be.AppendUint32(b, uint32(regionOff))
	b = be.AppendUint16(b, uint16(n))
	for i := range n {
		off := dataOff
		if overlap {
			off += i
		}
		b = be.AppendUint32(b, uint32(off))
	}
	b = be.AppendUint16(b, 1) // axes
	b = be.AppendUint16(b, 1) // regions
	b = be.AppendUint16(b, 0)
	b = be.AppendUint16(b, 0x4000)
	b = be.AppendUint16(b, 0x4000)
	if overlap {
		// Enough 0xFF bytes for one 65,535-region long row per offset.
		run := make([]byte, n+6+2*65535+4*0x7FFF+2*(65535-0x7FFF))
		for i := range run {
			run[i] = 0xFF
		}
		return append(b, run...)
	}
	b = be.AppendUint16(b, uint16(rows))
	b = be.AppendUint16(b, 0) // no words
	b = be.AppendUint16(b, uint16(k))
	for range k {
		b = be.AppendUint16(b, 0)
	}
	for range k {
		b = append(b, 1)
	}
	return b
}

// TestInstanceAliasedItems checks the review's stores: 65,535 data
// offsets that all name one 65,535-region item (5.7 s of work before the
// fix) or that overlap in a run of 0xFF bytes cost far more than
// HarfBuzz's sanitizer allows, so the Instance has no deltas; a store
// within the budget computes each remembered row once, and the work is
// counted, not timed.
func TestInstanceAliasedItems(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		b := aliasStore(65535, 65535, 1, overlap)
		s, err := Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		if s.cost <= budgetPerByte*len(b) {
			t.Fatalf("overlap %v: cost %d within budget %d", overlap, s.cost, budgetPerByte*len(b))
		}
		in := NewInstance(s, []int16{0x4000})
		if in != nil {
			t.Fatalf("overlap %v: store over budget has an Instance", overlap)
		}
		for outer := range 65535 {
			if d := in.Delta(outer, 0); d != 0 {
				t.Fatalf("overlap %v: delta %v", overlap, d)
			}
		}
	}

	// 64 offsets naming one 65,535-region item fit in the budget (each is
	// charged): every outer is computed once, however often and from
	// however many goroutines it is asked for.
	b := aliasStore(64, 65535, 1, false)
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	in := NewInstance(s, []int16{0x4000})
	if in == nil {
		t.Fatal("store within budget has no Instance")
	}
	budget := in.budget
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 4 {
				for outer := range 64 {
					if d := in.Delta(outer, 0); d != 65535 {
						t.Errorf("outer %d: delta %v", outer, d)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	if in.computed != 64 || len(in.memo) != 64 || budget-in.budget != 64*65535 {
		t.Errorf("%d computations, %d remembered, %d steps; want 64, 64, %d", in.computed, len(in.memo), budget-in.budget, 64*65535)
	}
}

// TestInstanceAbsentRows checks the review's 475-byte store (PR #163
// review, finding 2): 64 offsets naming one 65-region item that claims
// 65,535 rows but holds one. Before the fix every (outer, inner) was
// remembered, 4,194,240 entries; now only rows that exist are.
func TestInstanceAbsentRows(t *testing.T) {
	b := aliasStore(64, memoRegions+1, 65535, false)
	if len(b) != 475 {
		t.Fatalf("store of %d bytes, want the review's 475", len(b))
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	in := NewInstance(s, []int16{0x4000})
	inners := 65536
	if testing.Short() {
		inners = 1024
	}
	for outer := range 64 {
		for inner := range inners {
			want := float32(0)
			if inner == 0 {
				want = memoRegions + 1
			}
			if d := in.Delta(outer, inner); d != want {
				t.Fatalf("(%d, %d): delta %v, want %v", outer, inner, d, want)
			}
		}
	}
	if in.computed != 64 || len(in.memo) != 64 {
		t.Errorf("%d computations, %d remembered; want 64", in.computed, len(in.memo))
	}
}

// TestInstanceBudgetSpent checks the documented behaviour once an
// Instance's own budget is spent: many-region items not yet computed
// have no delta and are not remembered, and remembered ones keep theirs.
func TestInstanceBudgetSpent(t *testing.T) {
	s, err := Parse(aliasStore(2, 65535, 1, false))
	if err != nil {
		t.Fatal(err)
	}
	in := NewInstance(s, []int16{0x4000})
	if d := in.Delta(0, 0); d != 65535 {
		t.Fatalf("delta %v", d)
	}
	in.budget = 65534
	if d := in.Delta(1, 0); d != 0 {
		t.Errorf("delta %v after the budget is spent, want 0", d)
	}
	if d := in.Delta(0, 0); d != 65535 {
		t.Errorf("remembered delta %v, want 65535", d)
	}
	if in.computed != 1 || len(in.memo) != 1 || in.budget != 0 {
		t.Errorf("%d computations, %d remembered, budget %d; want 1, 1, 0", in.computed, len(in.memo), in.budget)
	}
}
