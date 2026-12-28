package matroska_test

import (
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// GStreamer 1.24 marks no packet of sound as a key in a file with video,
// though each stands alone. The file is made with:
//
//	gst-launch-1.0 matroskamux name=m ! filesink location=testdata/gst.mkv \
//		videotestsrc num-buffers=5 ! video/x-raw,width=32,height=32,framerate=30/1 ! \
//		x264enc ! h264parse ! queue ! m. \
//		audiotestsrc num-buffers=6 samplesperbuffer=1152 ! audio/x-raw,rate=44100,channels=1 ! \
//		audioconvert ! lamemp3enc target=bitrate bitrate=32 cbr=true ! mpegaudioparse ! queue ! m.
func TestSoundIsKey(t *testing.T) {
	f, err := os.Open("testdata/gst.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := matroska.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if r.Tracks()[p.Track-1].Kind != media.KindAudio {
			continue
		}
		if !p.Key {
			t.Fatalf("packet %d is not a key", n)
		}
		n++
	}
	if n < 5 {
		t.Fatalf("%d packets", n)
	}
}
