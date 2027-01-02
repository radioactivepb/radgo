package subtitle_test

import (
	"fmt"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// Read a subtitle file and ask what is on screen.
func ExampleParse() {
	s, err := subtitle.Parse(strings.NewReader("1\n00:00:01,000 --> 00:00:04,000\nHello <i>there</i>\n"))
	if err != nil {
		panic(err)
	}
	for _, c := range s.At(2 * time.Second) {
		fmt.Println(c.Start, c.End, c.Text)
	}
	// Output: 1s 4s Hello there
}

// Turn the packets of a subtitle track into cues. The track and the packets
// come from a container reader, such as media/demux.
func ExampleDecoder() {
	track := media.Track{ID: 3, Kind: media.KindSubtitle, Codec: media.CodecText, Timescale: 1000}
	d, err := subtitle.NewDecoder(track)
	if err != nil {
		panic(err)
	}
	cues, err := d.Decode(media.Packet{Track: 3, PTS: 5000, Duration: 1500, Data: []byte("Over here")})
	if err != nil {
		panic(err)
	}
	for _, c := range cues {
		fmt.Println(c.Start, c.End, c.Text)
	}
	// Output: 5s 6.5s Over here
}

// Read closed captions. The track is usually the file's video track, and the
// packets come from a container reader; here it is a caption track of an MP4
// file with one sample.
func ExampleCaptionDecoder() {
	track := media.Track{ID: 2, Kind: media.KindSubtitle, Codec: media.CodecCEA608, Timescale: 1000}
	d, err := subtitle.NewCaptionDecoder(track)
	if err != nil {
		panic(err)
	}
	// Resume loading, the bottom row, "Hi", show it.
	sample := []byte("\x00\x00\x00\x10cdat\x14\x20\x14\x70Hi\x14\x2f")
	screens, err := d.Decode(media.Packet{Track: 2, PTS: 5000, Data: sample})
	if err != nil {
		panic(err)
	}
	for _, s := range append(screens, d.Flush()...) {
		for _, c := range s.Cues {
			fmt.Println(s.Channel, s.Start.Round(time.Millisecond), c.Text)
		}
	}
	// Output: CC1 5.1s Hi
}
