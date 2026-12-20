package matroska_test

import (
	"fmt"
	"io"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// List the tracks of a WebM file and count its packets.
func ExampleReader() {
	f, err := os.Open("testdata/small.webm")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	r, err := matroska.NewReader(f)
	if err != nil {
		panic(err)
	}
	for _, t := range r.Tracks() {
		fmt.Println(t.ID, t.Kind, t.Codec)
	}
	n := map[int]int{}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		n[p.Track]++
	}
	fmt.Println(n[1], "video and", n[2], "audio packets")
	// Output:
	// 1 video vp9
	// 2 audio opus
	// 30 video and 151 audio packets
}

// Jump to the key frame before the 2 second mark.
func ExampleReader_Seek() {
	f, _ := os.Open("testdata/small.webm")
	defer f.Close()
	r, _ := matroska.NewReader(f)
	r.Seek(1, 2500*time.Millisecond)
	p, _ := r.ReadPacket()
	fmt.Println(p.Key, media.ToDuration(p.PTS, r.Tracks()[0].Timescale))
	// Output: true 2s
}

// Copy a file's tracks into a new WebM file.
func ExampleWriter() {
	in, _ := os.Open("testdata/small.webm")
	defer in.Close()
	r, _ := matroska.NewReader(in)
	out, _ := os.CreateTemp("", "copy-*.webm")
	defer os.Remove(out.Name())
	w := matroska.NewWriter(out) // an *os.File is seekable: Cues and duration are written
	for _, t := range r.Tracks() {
		w.AddTrack(t)
	}
	for {
		p, err := r.ReadPacket()
		if err != nil {
			break
		}
		w.WritePacket(p)
	}
	w.Close()
	out.Close()
	f, _ := os.Open(out.Name())
	defer f.Close()
	r2, _ := matroska.NewReader(f)
	fmt.Println(r2.DocType, len(r2.Tracks()))
	// Output: webm 2
}
