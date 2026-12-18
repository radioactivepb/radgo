package tags_test

import (
	"bytes"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/media/tags"
)

func ExampleReadFile() {
	t, err := tags.ReadFile("testdata/t.flac", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(t.Format, t.Sources)
	fmt.Printf("%s - %s (%s, track %d of %d)\n", t.Artist, t.Title, t.Album, t.Track, t.TrackTotal)
	fmt.Println(t.Year, t.Genre, t.Duration)
	fmt.Printf("ReplayGain %+.2f dB\n", t.ReplayGain.TrackGain)
	// Output:
	// flac [vorbis]
	// Artist - Tïtle (Album, track 3 of 12)
	// 2019 Rock 1s
	// ReplayGain -6.50 dB
}

func ExampleTags_Cover() {
	t, err := tags.ReadFile("testdata/v23.mp3", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	if c := t.Cover(); c != nil {
		fmt.Println(c.Type, c.MIME, len(c.Data), "bytes")
	}
	// Output:
	// front cover image/png 96 bytes
}

// A library scan that needs only text skips the pictures and reads from
// memory; raw fields reach names the summary does not cover.
func ExampleRead() {
	b, err := os.ReadFile("testdata/v23.mp3")
	if err != nil {
		fmt.Println(err)
		return
	}
	t, err := tags.Read(bytes.NewReader(b), int64(len(b)), &tags.Options{SkipPictures: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	enc, _ := t.Get("TSSE")
	fmt.Println(t.Sources, len(t.Pictures), enc)
	// Output:
	// [id3v2.3 id3v1] 0 Lavf60.16.100
}
