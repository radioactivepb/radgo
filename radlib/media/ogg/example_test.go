package ogg_test

import (
	"bytes"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// Read the packets of an Ogg Opus file.
func ExampleReader() {
	f, err := os.Open("testdata/sine10ms.opus")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	r, err := ogg.NewReader(f)
	if err != nil {
		panic(err)
	}
	t := r.Tracks()[0]
	fmt.Println(t.Codec, t.Channels, "ch,", media.ToDuration(t.Duration, t.Timescale))
	n := 0
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		_ = p.Data // hand to an Opus decoder; drop t.CodecDelay samples first
		n++
	}
	fmt.Println(n, "packets")
	// Output:
	// opus 1 ch, 3.05s
	// 306 packets
}

// Write Opus packets to an Ogg file.
func ExampleWriter() {
	var buf bytes.Buffer
	w := ogg.NewWriter(&buf)
	id, _ := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2, CodecDelay: 312})
	silence := []byte{0xfc, 0xff, 0xfe} // a 20 ms CELT silence frame
	for i := 0; i < 50; i++ {
		// PTS counts 48 kHz samples including pre-skip.
		w.WritePacket(media.Packet{Track: id, PTS: int64(i) * 960, Data: silence})
	}
	w.Close()
	r, _ := ogg.NewReader(bytes.NewReader(buf.Bytes()))
	t := r.Tracks()[0]
	fmt.Println(media.ToDuration(t.Duration, t.Timescale))
	// Output: 993.5ms
}
