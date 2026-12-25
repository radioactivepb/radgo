package hpack

import (
	"fmt"
	"math/rand"
	"testing"
)

// insertBlock appends n literal fields with incremental indexing, each
// with a one-byte name and value (34 bytes of table space).
func insertBlock(blk []byte, n int) []byte {
	for i := 0; i < n; i++ {
		blk = append(blk, 0x40, 0x01, 'a', 0x01, 'b')
	}
	return blk
}

// Decoder.insert copied the whole dynamic table for every literal with
// incremental indexing, so a block of N small fields cost N times the
// table (#525). An insert must not allocate once the table has its size.
func TestIssue525InsertDoesNotCopyTable(t *testing.T) {
	const fields = 2000
	blk := insertBlock(nil, fields)
	for _, tbl := range []int{4096, 64 << 10, 256 << 10} {
		d := NewDecoder(tbl)
		d.MaxListSize = -1
		// Fill the table, so every later insert also evicts.
		if _, err := d.Decode(insertBlock(nil, tbl/34+1)); err != nil {
			t.Fatal(err)
		}
		if d.n != tbl/34 || d.size != d.n*34 {
			t.Fatalf("table %d: %d entries, %d bytes", tbl, d.n, d.size)
		}
		ringLen := len(d.ring)
		allocs := testing.AllocsPerRun(5, func() {
			if out, err := d.Decode(blk); err != nil || len(out) != fields {
				t.Fatal(len(out), err)
			}
		})
		// What is left is the growth of the returned list (about 12
		// allocations for 2000 fields); the old code made 2000 more.
		t.Logf("table %d: %.0f allocations for %d inserts", tbl, allocs, fields)
		if allocs > 100 {
			t.Errorf("table %d: %.0f allocations for %d inserts, want no allocation per insert", tbl, allocs, fields)
		}
		if len(d.ring) != ringLen {
			t.Errorf("table %d: ring grew from %d to %d with a full table", tbl, ringLen, len(d.ring))
		}
	}
}

// The ring must give the same table as the plain newest-first list, through
// inserts, evictions, wrap-around, oversized entries and size updates.
func TestIssue525RingMatchesList(t *testing.T) {
	rng := rand.New(rand.NewSource(525))
	const allowed = 600
	d := NewDecoder(allowed)
	var model []HeaderField // newest first
	modelMax, modelSize := allowed, 0
	evict := func() {
		for modelSize > modelMax && len(model) > 0 {
			modelSize -= model[len(model)-1].Size()
			model = model[:len(model)-1]
		}
	}
	check := func(step int) {
		t.Helper()
		if d.n != len(model) || d.size != modelSize {
			t.Fatalf("step %d: %d entries, %d bytes; want %d, %d", step, d.n, d.size, len(model), modelSize)
		}
		for j, want := range model {
			got, err := d.at(uint64(len(staticTable) + 1 + j))
			if err != nil || got != want {
				t.Fatalf("step %d: entry %d is %v, %v; want %v", step, j, got, err, want)
			}
		}
		if _, err := d.at(uint64(len(staticTable) + 1 + len(model))); err == nil {
			t.Fatalf("step %d: index past the table accepted", step)
		}
	}
	wraps, maxLen := 0, 0
	for step := 0; step < 5000; step++ {
		var blk []byte
		switch r := rng.Intn(100); {
		case r < 5: // table size update
			modelMax = rng.Intn(allowed + 1)
			if r == 0 {
				modelMax = 0
			}
			blk = AppendInt(blk, 0x20, 5, uint64(modelMax))
			evict()
		case r < 8: // an entry larger than the table empties it
			f := HeaderField{Name: "big", Value: string(make([]byte, allowed))}
			blk = append(blk, 0x40)
			blk = AppendString(blk, 0, 0x80, 7, f.Name)
			blk = AppendString(blk, 0, 0x80, 7, f.Value)
			model, modelSize = nil, 0
		default: // a few inserts, some naming an entry already in the table
			for k := rng.Intn(4) + 1; k > 0; k-- {
				f := HeaderField{Name: fmt.Sprintf("n%d", step), Value: fmt.Sprintf("v%0*d", rng.Intn(40)+1, k)}
				if len(model) > 0 && rng.Intn(3) == 0 {
					j := rng.Intn(len(model))
					f.Name = model[j].Name
					blk = AppendInt(blk, 0x40, 6, uint64(len(staticTable)+1+j))
				} else {
					blk = append(blk, 0x40)
					blk = AppendString(blk, 0, 0x80, 7, f.Name)
				}
				blk = AppendString(blk, 0, 0x80, 7, f.Value)
				model = append([]HeaderField{f}, model...)
				modelSize += f.Size()
				evict()
			}
		}
		if _, err := d.Decode(blk); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		check(step)
		if d.n > 0 && d.head+d.n > len(d.ring) {
			wraps++
		}
		maxLen = max(maxLen, d.n)
	}
	// The run must have exercised what it is for.
	if wraps < 100 || maxLen < 9 || len(d.ring) < 16 {
		t.Errorf("weak run: %d wrapped states, at most %d entries, ring of %d", wraps, maxLen, len(d.ring))
	}
}

func BenchmarkDecodeInsert(b *testing.B) {
	for _, tbl := range []int{4096, 256 << 10} {
		b.Run(fmt.Sprint(tbl), func(b *testing.B) {
			d := NewDecoder(tbl)
			d.MaxListSize = -1
			blk := insertBlock(nil, 1000)
			b.SetBytes(int64(len(blk)))
			for i := 0; i < b.N; i++ {
				if _, err := d.Decode(blk); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
