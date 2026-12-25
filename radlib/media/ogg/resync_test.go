package ogg

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"testing"
	"time"
)

// falseStarts returns n bytes in which a page of some 57 KB seems to begin
// every 27 bytes: each header lies in the lacing table of the one before.
func falseStarts(n int) []byte {
	unit := append([]byte("OggS\x00"), bytes.Repeat([]byte{0xff}, 22)...)
	return bytes.Repeat(unit, n/len(unit))
}

// slowPages finds the pages of b by the checksum of each place on its own.
func slowPages(b []byte) (at []int) {
	for i := 0; i+27 <= len(b); {
		n := 27 + int(b[i+26])
		if string(b[i:i+4]) != "OggS" || b[i+4] != 0 || i+n > len(b) {
			i++
			continue
		}
		for _, s := range b[i+27 : i+n] {
			n += int(s)
		}
		if i+n > len(b) {
			i++
			continue
		}
		c := crcUpdate(0, b[i:i+22])
		c = crcUpdate(c, []byte{0, 0, 0, 0})
		if crcUpdate(c, b[i+26:i+n]) != binary.LittleEndian.Uint32(b[i+22:]) {
			i++
			continue
		}
		at = append(at, i)
		i += n
	}
	return at
}

// TestResyncChecksums has pages between false starts and damaged pages, over
// much more than the running checksum holds at once: PageReader must find
// the same ones as a reader that adds up each on its own.
func TestResyncChecksums(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	var b bytes.Buffer
	pw := NewPageWriter(&b)
	for i := range 200 {
		switch rnd.IntN(4) {
		case 0:
			b.Write(falseStarts(rnd.IntN(3000)))
		case 1:
			for range rnd.IntN(200) {
				b.WriteByte(byte(rnd.Uint32()))
			}
		}
		data := make([]byte, []int{0, 1, 30, 4000, 255 * 254}[rnd.IntN(5)])
		for j := range data {
			data[j] = byte(rnd.Uint32())
		}
		segs := bytes.Repeat([]byte{255}, len(data)/255)
		segs = append(segs, byte(len(data)%255))
		if err := pw.WritePage(&Page{Serial: 1, Sequence: uint32(i), Segments: segs, Data: data}); err != nil {
			t.Fatal(err)
		}
		if rnd.IntN(3) == 0 && len(data) > 0 {
			b.Bytes()[b.Len()-1-rnd.IntN(len(data))] ^= 1
		}
	}
	file := b.Bytes()
	want := slowPages(file)
	if len(want) < 100 {
		t.Fatal("only", len(want), "whole pages")
	}
	pr := NewPageReader(nil)
	for _, start := range []int{0, len(file) / 2, 77} { // Reset forgets
		pr.Reset(bytes.NewReader(file[start:]), int64(start))
		var got []int
		for {
			p, err := pr.ReadPage()
			if err != nil {
				if err != io.EOF && err != io.ErrUnexpectedEOF {
					t.Fatal(err)
				}
				break
			}
			got = append(got, int(p.Pos))
		}
		i := 0
		for i < len(want) && want[i] < start {
			i++
		}
		if len(got) != len(want)-i {
			t.Fatalf("from %d: %d pages, want %d", start, len(got), len(want)-i)
		}
		for k, at := range got {
			if at != want[i+k] {
				t.Fatalf("from %d: page at %d, want %d", start, at, want[i+k])
			}
		}
	}
}

// TestResyncTime opens a file with false starts at its end. Each one cost a
// checksum over 57 KB, when it was opened and again when it was read.
func TestResyncTime(t *testing.T) {
	var b bytes.Buffer
	pw := NewPageWriter(&b)
	head := []byte("OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00")
	for i, p := range [][]byte{head, []byte("OpusTags\x00\x00\x00\x00\x00\x00\x00\x00"), {0xf8, 0xff, 0xfe}} {
		g := &Page{Serial: 1, Sequence: uint32(i), Granule: int64(max(i-1, 0)) * 960, Segments: []byte{byte(len(p))}, Data: p}
		if i == 0 {
			g.Flags = FlagBOS
		}
		if err := pw.WritePage(g); err != nil {
			t.Fatal(err)
		}
	}
	b.Write(falseStarts(1 << 20))
	start := time.Now()
	r, err := NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for err == nil {
		_, err = r.ReadPacket()
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("1 MB took %v", d)
	}
}
