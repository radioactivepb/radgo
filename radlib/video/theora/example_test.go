package theora_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/video/theora"
)

// Set the headers a demuxer gives, then feed the decoder packets of one frame
// each.
func Example() {
	file, err := os.Open("testdata/420.ogv")
	if err != nil {
		panic(err)
	}
	defer file.Close()
	demuxer, err := ogg.NewReader(file)
	if err != nil {
		panic(err)
	}
	var d theora.Decoder
	if err := d.SetHeaders(demuxer.Tracks()[0].CodecPrivate); err != nil {
		panic(err)
	}
	packet, err := demuxer.ReadPacket()
	if err != nil {
		panic(err)
	}
	frames, err := d.Push(packet.Data, 40) // those that are ready by now
	if err != nil {
		panic(err)
	}
	rest, err := d.Drain()
	if err != nil {
		panic(err)
	}
	f := append(frames, rest...)[0]
	fmt.Println(f.Width, f.Height, f.Key, f.Tag)
	f.Release()
	// Output:
	// 192 144 true 40
}
