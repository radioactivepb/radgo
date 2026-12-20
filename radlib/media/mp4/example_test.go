package mp4_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// List the tracks of an MP4 file and count its samples.
func ExampleReader() {
	f, err := os.Open("testdata/small.mp4")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	r, err := mp4.NewReader(f)
	if err != nil {
		panic(err)
	}
	for _, t := range r.Tracks() {
		fmt.Println(t.ID, t.Kind, t.Codec, media.ToDuration(t.Duration, t.Timescale))
	}
	n := 0
	for {
		_, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		n++
	}
	fmt.Println(n, "samples")
	// Output:
	// 1 video h264 3s
	// 2 audio aac 3s
	// 161 samples
}

// Write fragmented MP4 to a stream, as for Media Source Extensions.
func ExampleWriter() {
	var out bytes.Buffer // not seekable: the writer produces fragments
	w := mp4.NewWriter(&out)
	id, _ := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2})
	for i := 0; i < 100; i++ {
		// 20 ms CELT silence frames; PTS in 48 kHz samples.
		w.WritePacket(media.Packet{Track: id, PTS: int64(i) * 960, Data: []byte{0xfc, 0xff, 0xfe}})
	}
	w.Close()
	r, _ := mp4.NewReader(bytes.NewReader(out.Bytes()))
	fmt.Println(r.Tracks()[0].Codec, r.Brand)
	// Output: opus iso6
}

// Open a file with tighter limits than the defaults. A limit error
// matches media.ErrTooLarge, whichever container reported it.
func ExampleNewReaderOptions() {
	f, err := os.Open("testdata/small.mp4")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	_, err = mp4.NewReaderOptions(f, &mp4.ReaderOptions{MaxHeader: 1 << 10})
	fmt.Println(errors.Is(err, media.ErrTooLarge))
	// Output: true
}
