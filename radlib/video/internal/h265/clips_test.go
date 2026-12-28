package h265

import (
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// readClip returns the video track of a file and its packets.
func readClip(t testing.TB, file string) (media.Track, []media.Packet) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := mp4.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	track := r.Tracks()[0]
	var packets []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return track, packets
		}
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, p)
	}
}

// allNALs returns the NAL units of a file: those of its hvcC, then those of its
// packets.
func allNALs(t testing.TB, file string) [][]byte {
	t.Helper()
	track, packets := readClip(t, file)
	c, err := ParseConfig(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	out := c.NALUnits
	for _, p := range packets {
		nals, err := splitLength(nil, p.Data, c.LengthSize)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nals {
			out = append(out, p.Data[n.Offset:n.Offset+n.Size])
		}
	}
	return out
}
