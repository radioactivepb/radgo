package mp4

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func boundsFull(fields ...uint32) []byte {
	b := []byte{0, 0, 0, 0}
	for _, f := range fields {
		b = binary.BigEndian.AppendUint32(b, f)
	}
	return b
}

func boundsBox(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := binary.BigEndian.AppendUint32(nil, uint32(n))
	b = append(b, typ...)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// Many truns without per-sample fields must not each add a file-size worth of
// samples: the total is bounded by the file size.
func TestTrunBareSamplesBounded(t *testing.T) {
	src := fragmentedSmall(t)
	moofStart := bytes.Index(src, []byte("moof")) - 4
	j := bytes.Index(src, []byte("tfhd"))
	id := binary.BigEndian.Uint32(src[j+8:])
	const fileSize = 300_000
	parts := [][]byte{boundsBox("tfhd", boundsFull(id))}
	for k := 0; k < 300; k++ {
		parts = append(parts, boundsBox("trun", boundsFull(fileSize)))
	}
	moof := boundsBox("moof", boundsBox("traf", parts...))
	rd, err := NewReader(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	rd.size = fileSize + int64(len(moof))
	err = rd.parseMoof(moof[8:], int64(moofStart), nil)
	if err == nil {
		t.Fatal("parseMoof accepted truns that add far more samples than the file has bytes")
	}
	n := 0
	for _, ts := range rd.ti {
		n += len(ts.samples)
	}
	if n > 2*fileSize {
		t.Fatalf("%d samples were added before the error", n)
	}
}

// stsc runs with zero samples per chunk must not walk every chunk, and the
// following runs must still map samples to the right chunks.
func TestStscZeroRunsLinear(t *testing.T) {
	const nChunks = 200_000
	const nRuns = 80_000
	co := boundsFull(nChunks)
	co = append(co, make([]byte, 4*nChunks)...)
	sc := boundsFull(nRuns + 1)
	add := func(first, per uint32) {
		sc = binary.BigEndian.AppendUint32(sc, first)
		sc = binary.BigEndian.AppendUint32(sc, per)
		sc = binary.BigEndian.AppendUint32(sc, 1)
	}
	for i := 0; i < nRuns; i++ {
		if i%2 == 0 {
			add(1, 0)
		} else {
			add(nChunks+1, 0)
		}
	}
	add(1, 1)
	ss := []child{{typ: "stsz", data: boundsFull(1, 3)}, {typ: "stco", data: co}, {typ: "stsc", data: sc}}
	var ts trackState
	if err := ts.parseStbl(ss, 1<<20, 1<<26); err != nil {
		t.Fatal(err)
	}
	if len(ts.samples) != 3 {
		t.Fatalf("got %d samples, want 3", len(ts.samples))
	}
}

// In streaming mode (unknown size) the bare-sample budget is per fragment,
// so a long stream of fragments does not run into ErrFormat.
func TestStreamBareSamplesPerFragment(t *testing.T) {
	src := fragmentedSmall(t)
	j := bytes.Index(src, []byte("tfhd"))
	id := binary.BigEndian.Uint32(src[j+8:])
	const perFrag = 1 << 21 // two of these exceed the 1<<22 streaming limit
	moof := boundsBox("moof", boundsBox("traf",
		boundsBox("tfhd", boundsFull(id)),
		boundsBox("trun", boundsFull(perFrag))))
	rd, err := NewReader(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	rd.size = -1
	for k := 0; k < 4; k++ {
		rd.r = bytes.NewReader(moof[8:])
		b := box{typ: "moof", start: 0, data: 8, size: int64(len(moof) - 8)}
		if err := rd.streamMoof(b); err != nil {
			t.Fatalf("fragment %d: %v", k, err)
		}
	}
}
