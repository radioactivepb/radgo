package mp4

import (
	"bytes"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"sort"
	"testing"
)

// TestFixedSizeSamplesMemory: a table of a few bytes can claim a sample for
// each byte of the file, as PCM audio does. Held one by one they took 56
// times the size of the file: 560 MB for 10 MB.
func TestFixedSizeSamplesMemory(t *testing.T) {
	const size = 1 << 20
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) { w.raw(fixedTrak(1, size)) })
	w.box("mdat", func(w *buf) { w.zeros(size) })
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rd, err := NewReader(bytes.NewReader(w.b))
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > size {
		t.Errorf("NewReader allocated %d bytes for a file of %d", n, len(w.b))
	}
	n := 0
	for {
		p, err := rd.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil || len(p.Data) != 1 || p.Pos != int64(n) {
			t.Fatalf("sample %d: %+v, %v", n, p, err)
		}
		n++
	}
	if n != size {
		t.Errorf("%d samples, want %d", n, size)
	}
}

// TestQueue compares the queue, from its start and from any sample on, with
// all samples in a stable order by their offsets.
func TestQueue(t *testing.T) {
	type at struct {
		t *trackState
		s sample
		i int // of the run
		k uint32
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var want []at
		var refs []runRef
		for range 1 + r.IntN(3) {
			ts := &trackState{}
			for range r.IntN(5) {
				s := sample{off: int64(r.IntN(40)), dts: int64(ts.count), size: uint32(r.IntN(4)), key: true}
				for range 1 + r.IntN(8) {
					if ts.add(s, true) {
						refs = append(refs, runRef{t: ts, i: int32(len(ts.runs) - 1)})
					}
					i := len(ts.runs) - 1
					want = append(want, at{ts, s, i, ts.runs[i].n - 1})
					s.off += int64(s.size)
					s.dts += int64(s.dur)
					s.key = r.IntN(3) > 0
				}
			}
		}
		sort.SliceStable(want, func(i, j int) bool { return want[i].s.off < want[j].s.off })
		q := newQueue(refs)
		check := func(from int) {
			t.Helper()
			var got []sample
			for {
				_, s, ok := q.peek()
				if !ok {
					break
				}
				q.drop()
				got = append(got, s)
			}
			var rest []sample
			for _, x := range want[from:] {
				rest = append(rest, x.s)
			}
			if !slices.Equal(got, rest) {
				t.Fatalf("from sample %d: %v, want %v", from, got, rest)
			}
		}
		check(0)
		for range min(5, len(want)) {
			i := r.IntN(len(want))
			q.seek(want[i].t, want[i].i, want[i].k)
			check(i)
		}
		q.end()
		check(len(want))
	}
}

// TestStreamFirstSampleEarly: in a stream the first sample of a track was left
// out of what keeps decode times from passing presentation times.
func TestStreamFirstSampleEarly(t *testing.T) {
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) { w.raw(fixedTrak(1, 0)) })
	w.box("moof", func(w *buf) {
		w.box("traf", func(w *buf) {
			w.full("tfhd", 0, 0x20000|0x10|8, func(w *buf) { w.u32(1); w.u32(40); w.u32(1) })
			w.full("trun", 1, 1|0x800, func(w *buf) {
				w.u32(2)
				w.u32(100) // the data, behind this box and the header of mdat
				w.u32(^uint32(99))
				w.u32(0)
			})
		})
	})
	w.box("mdat", func(w *buf) { w.zeros(100) })
	for _, in := range []io.Reader{bytes.NewReader(w.b), onlyReader{bytes.NewReader(w.b)}} {
		rd, err := NewReader(in)
		if err != nil {
			t.Fatal(err)
		}
		p, err := rd.ReadPacket()
		if err != nil || p.PTS != -100 || p.DTS != -100 {
			t.Errorf("%T: PTS %d, DTS %d, %v", in, p.PTS, p.DTS, err)
		}
	}
}
