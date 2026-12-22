package mp4

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// tableTrak is a data track with an stz2 table of count samples of 4 bits
// each, all in one chunk at offset 0.
func tableTrak(id, count uint32) []byte {
	var w buf
	w.full("stz2", 0, 0, func(w *buf) { w.u32(4); w.u32(count); w.zeros(int(count+1) / 2) })
	b := bytes.Replace(fixedTrak(id, 0), fixedStsz(), w.b, 1)
	// The boxes around the table grew: walk down and add the difference.
	d := len(w.b) - len(fixedStsz())
	at := 0
	for _, typ := range []string{"trak", "mdia", "minf", "stbl"} {
		at += bytes.Index(b[at:], []byte(typ)) - 4
		n := int(b[at])<<24 | int(b[at+1])<<16 | int(b[at+2])<<8 | int(b[at+3])
		n += d
		b[at], b[at+1], b[at+2], b[at+3] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
		at += 8
	}
	return b
}

func fixedStsz() []byte {
	var w buf
	w.full("stsz", 0, 0, func(w *buf) { w.u32(1); w.u32(0) })
	return w.b
}

func lowerTableSamples(t *testing.T, n int) {
	old := maxTableSamples
	maxTableSamples = n
	t.Cleanup(func() { maxTableSamples = old })
}

// TestTableSamplesAcrossTracks (#103): every track could hold
// DefaultMaxSamples samples of half a byte each, so a moov box of 256 MB
// could take 30 GB.
func TestTableSamplesAcrossTracks(t *testing.T) {
	lowerTableSamples(t, 1000)
	file := func(counts ...uint32) []byte {
		var w buf
		w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
		w.box("moov", func(w *buf) {
			for i, n := range counts {
				w.raw(tableTrak(uint32(i+1), n))
			}
		})
		w.box("mdat", func(w *buf) { w.zeros(16) })
		return w.b
	}
	for _, c := range []struct {
		counts   []uint32
		max      int
		tooLarge bool
	}{
		{[]uint32{600, 400}, 600, false},
		{[]uint32{600, 401}, 600, true},
		{[]uint32{601}, 600, true},
		{[]uint32{600, 1400}, 2000, false}, // a larger MaxSamples raises both
		{[]uint32{600, 1401}, 2000, true},
		{[]uint32{600, 1401}, -1, false},
	} {
		rd, err := NewReaderOptions(bytes.NewReader(file(c.counts...)), &ReaderOptions{MaxSamples: c.max})
		if c.tooLarge {
			// A single stz2 track over MaxSamples has always been ErrFormat.
			if !errors.Is(err, ErrTooLarge) && !(len(c.counts) == 1 && errors.Is(err, ErrFormat)) {
				t.Errorf("%v, MaxSamples %d: %v, want ErrTooLarge", c.counts, c.max, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v, MaxSamples %d: %v", c.counts, c.max, err)
			continue
		}
		for i, n := range c.counts {
			if len(rd.ti[i].samples) != int(n) {
				t.Errorf("%v, MaxSamples %d: track %d has %d samples", c.counts, c.max, i, len(rd.ti[i].samples))
			}
		}
	}
}

// TestTableSamplesAcrossFragments: the samples of all fragments are held
// for a seekable file; a stream holds one fragment at a time.
func TestTableSamplesAcrossFragments(t *testing.T) {
	frag := fragmentedSmall(t)
	rd, err := NewReader(bytes.NewReader(frag))
	if err != nil {
		t.Fatal(err)
	}
	n := len(rd.samples)
	most := 0
	for _, ts := range rd.ti {
		most = max(most, len(ts.samples))
	}
	if most == n {
		t.Fatal("the test needs two tracks")
	}
	lowerTableSamples(t, n)
	if err := readErr(frag, false, &ReaderOptions{MaxSamples: most}); err != nil {
		t.Errorf("%d samples: %v", n, err)
	}
	lowerTableSamples(t, n-1)
	if err := readErr(frag, false, &ReaderOptions{MaxSamples: most}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%d samples: %v, want ErrTooLarge", n, err)
	}
}

// TestRepeatedBoxes: MaxHeader bounds all moov boxes together, and the
// compatible brands of repeated ftyp boxes are bounded.
func TestRepeatedBoxes(t *testing.T) {
	var w buf
	for i := 0; i < 10; i++ {
		w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0); w.zeros(4000) })
	}
	head := len(w.b)
	w.box("moov", func(w *buf) { w.raw(tableTrak(1, 2)) })
	moov := int64(len(w.b) - head)
	w.box("moov", func(w *buf) { w.raw(tableTrak(2, 2)) })
	rd, err := NewReaderOptions(bytes.NewReader(w.b), &ReaderOptions{MaxHeader: 2 * moov})
	if err != nil {
		t.Fatal(err)
	}
	if len(rd.Tracks()) != 2 || len(rd.Brands) > 1024 {
		t.Errorf("%d tracks, %d brands", len(rd.Tracks()), len(rd.Brands))
	}
	if _, err := NewReaderOptions(bytes.NewReader(w.b), &ReaderOptions{MaxHeader: 2*moov - 20}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("two moov boxes over MaxHeader: %v, want ErrTooLarge", err)
	}
}

// TestStreamFragmentsFreed: in a stream, fragments that each fill another
// track do not add up.
func TestStreamFragmentsFreed(t *testing.T) {
	const tracks, count = 5, 1 << 16
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) {
		for i := uint32(1); i <= tracks; i++ {
			w.raw(fixedTrak(i, 0))
		}
	})
	for i := uint32(1); i <= tracks; i++ {
		w.box("moof", func(w *buf) {
			w.box("traf", func(w *buf) {
				w.full("tfhd", 0, 0x20000, func(w *buf) { w.u32(i) })
				w.full("trun", 0, 0, func(w *buf) { w.u32(count) })
			})
		})
	}
	rd, err := NewReader(onlyReader{bytes.NewReader(w.b)})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := rd.ReadPacket(); err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
	}
	held, last := 0, 0
	for _, ts := range rd.ti {
		held += cap(ts.samples)
		last = max(last, len(ts.samples))
	}
	if last != count {
		t.Fatalf("the last fragment had %d samples", last)
	}
	if held > 2*count {
		t.Errorf("holds arrays for %d samples after fragments of %d", held, count)
	}
}
