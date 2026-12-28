package mpegts

import (
	"bytes"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// readDamaged reads a damaged file to its end, which must not fail, and
// returns the count of packets of each track.
func readDamaged(t *testing.T, data []byte) map[int]int {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	n := map[int]int{}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Data) == 0 {
			t.Fatal("an empty packet")
		}
		n[p.Track]++
	}
	// Seeking in it works too.
	for _, at := range []time.Duration{0, 2 * time.Second, time.Hour, -time.Hour} {
		if err := r.Seek(0, at); err != nil {
			t.Fatalf("Seek(%v): %v", at, err)
		}
		if _, err := r.ReadPacket(); err != nil && err != io.EOF {
			t.Fatalf("Seek(%v): %v", at, err)
		}
	}
	return n
}

// A recording off the air loses packets, carries garbage and starts over.
func TestRecordingDamage(t *testing.T) {
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			data := open(t, f.name)
			size := 188
			if f.name == "mpeg2.m2ts" {
				size = 192
			}
			whole := readDamaged(t, data)
			total := func(n map[int]int) (s int) {
				for _, v := range n {
					s += v
				}
				return s
			}
			packets := func() [][]byte { return slices.Collect(slices.Chunk(data, size)) }
			rng := rand.New(rand.NewPCG(1, 2))

			// Packets lost: every 40th.
			var lost []byte
			for i, p := range packets() {
				if i < 3 || i%40 != 7 {
					lost = append(lost, p...)
				}
			}
			if n := total(readDamaged(t, lost)); n < total(whole)/2 {
				t.Errorf("packets lost: %d of %d", n, total(whole))
			}

			// Stretches of garbage, of no whole number of packets.
			var garbage []byte
			for i, p := range packets() {
				garbage = append(garbage, p...)
				if i%50 == 20 {
					junk := make([]byte, 1+rng.IntN(1000))
					for j := range junk {
						junk[j] = byte(rng.Uint32())
					}
					garbage = append(garbage, junk...)
				}
			}
			if n := total(readDamaged(t, garbage)); n < total(whole)*3/4 {
				t.Errorf("garbage: %d of %d", n, total(whole))
			}

			// Bytes turned over past the tables.
			flipped := bytes.Clone(data)
			for range len(data) / 2000 {
				i := 20*size + rng.IntN(len(data)-20*size)
				flipped[i] ^= byte(1 + rng.IntN(255))
			}
			if n := total(readDamaged(t, flipped)); n < total(whole)/2 {
				t.Errorf("bytes turned over: %d of %d", n, total(whole))
			}

			// Cut at both ends partway through packets.
			cut := append(bytes.Clone(data[:size*len(packets())/3]), data[size*len(packets())/2+100:len(data)-77]...)
			if n := total(readDamaged(t, cut)); n < total(whole)/2 {
				t.Errorf("a part cut out: %d of %d", n, total(whole))
			}

			// Two recordings one after the other: the times start over,
			// and are reported as going on.
			twice := append(bytes.Clone(data), data...)
			r, err := NewReader(bytes.NewReader(twice))
			if err != nil {
				t.Fatal(err)
			}
			got := readAll(t, r)
			for _, tr := range r.Tracks() {
				list := got[tr.ID]
				if len(list) < 2*whole[tr.ID]-4 {
					t.Errorf("twice: %d packets of %s, want about %d", len(list), tr.Codec, 2*whole[tr.ID])
				}
				var last media.Packet
				back := 0
				for i, p := range list {
					if i > 0 && p.DTS < last.DTS {
						back++
					}
					last = p
				}
				if back > 1 {
					t.Errorf("twice: the times of %s go back %d times", tr.Codec, back)
				}
			}
		})
	}
}
