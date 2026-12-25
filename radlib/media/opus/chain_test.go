package opus

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// TestSeekManyStreams reads a chain of many short streams again after a seek.
// Each packet cost a look at the streams one by one, which took 14 s here.
func TestSeekManyStreams(t *testing.T) {
	const streams = 100000
	var file bytes.Buffer
	w := ogg.NewPageWriter(&file)
	head := []byte("OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00")
	tags := []byte("OpusTags\x00\x00\x00\x00\x00\x00\x00\x00")
	for i := range streams {
		for seq, p := range [][]byte{head, tags, {0x80, 0}} { // 2.5 ms of CELT
			g := &ogg.Page{Serial: uint32(i + 1), Sequence: uint32(seq), Segments: []byte{byte(len(p))}, Data: p}
			switch seq {
			case 0:
				g.Flags = ogg.FlagBOS
			case 2:
				g.Flags, g.Granule = ogg.FlagEOS, 120
			}
			if err := w.WritePage(g); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := NewReader(bytes.NewReader(file.Bytes()), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 960)
	read := func() (samples int, err error) {
		for err == nil {
			var n int
			n, err = r.ReadFloat32(buf)
			samples += n
		}
		return samples, err
	}
	if n, err := read(); n != 120*streams || err != io.EOF {
		t.Fatal(n, err)
	}
	start := time.Now()
	if err := r.SeekFrame(100); err != nil {
		t.Fatal(err)
	}
	if n, err := read(); n != 120*streams-100 || err != io.EOF {
		t.Error(n, err)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Errorf("reading %d streams again took %v", streams, d)
	}
}

// TestLongLoss: what is made up for lost sound fades out, and from 2 s on it
// is not computed any more: a file can ask for 22 s with each packet.
func TestLongLoss(t *testing.T) {
	f, err := os.Open("testdata/a.opus")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in, err := ogg.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDecoder(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 2*MaxPacketSamples)
	for range 10 {
		p, err := in.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Decode(buf, p.Data); err != nil {
			t.Fatal(err)
		}
	}
	lost := make([]float32, 2*5*SampleRate)
	d.Conceal(lost)
	sound := func(p []float32) bool { return slices.ContainsFunc(p, func(v float32) bool { return v != 0 }) }
	if !sound(lost[:2*SampleRate/10]) {
		t.Error("nothing is made up")
	}
	if sound(lost[2*2*SampleRate:]) {
		t.Error("still made up after 2 s")
	}
	// The next packet is heard again.
	p, err := in.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	n, err := d.Decode(buf, p.Data)
	if err != nil || !sound(buf[:n]) {
		t.Error("after the loss:", err)
	}
}
