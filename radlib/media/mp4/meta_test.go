package mp4

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// The files are made by ffmpeg 6.1.1 from its test sources: two sound
// tracks, two subtitle tracks, the second one forced, two chapters.
func TestMetadata(t *testing.T) {
	for _, c := range []struct {
		name        string
		quickTime   bool
		chapterLang string
	}{{"chapters.mp4", false, ""}, {"chapters.mov", true, "eng"}} {
		t.Run(c.name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + c.name)
			if err != nil {
				t.Fatal(err)
			}
			r, err := NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if r.Title != "Movie Title" {
				t.Errorf("title %q", r.Title)
			}
			want := []media.Chapter{
				{Start: 0, End: 400 * time.Millisecond, Title: "Intro", Language: c.chapterLang},
				{Start: 400 * time.Millisecond, End: time.Second, Title: "Główny", Language: c.chapterLang},
			}
			if got := r.Chapters(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
				t.Errorf("chapters %+v", got)
			}
			tr := r.Tracks()
			if len(tr) != 6 {
				t.Fatalf("%d tracks", len(tr))
			}
			if a, b := tr[1], tr[2]; a.Name != "Commentary" || a.Language != "eng" || !a.Default || b.Language != "fra" || b.Default || a.Codec != media.CodecAC3 {
				t.Errorf("sound %+v %+v", a, b)
			}
			if s := tr[3]; s.Kind != media.KindSubtitle || s.Codec != media.CodecText || s.Forced || !s.Default {
				t.Errorf("subtitles %+v", s)
			}
			// ffmpeg writes no forced mark into QuickTime files.
			if s := tr[4]; s.Name != "Signs" || s.Forced == c.quickTime {
				t.Errorf("forced %+v", s)
			}
			if tr[5].Kind != media.KindData {
				t.Errorf("the chapter track is %v", tr[5].Kind)
			}
			checkCues(t, r, map[int]string{4: "hello world", 5: "hallo"})
		})
	}
}

// Chapters of the "chpl" box are there without seeking.
func TestChaptersOfAStream(t *testing.T) {
	data, err := os.ReadFile("testdata/chapters.mp4")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(struct{ io.Reader }{bytes.NewReader(data)})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Chapters(); len(got) != 2 || got[1].Title != "Główny" || got[1].Start != 400*time.Millisecond {
		t.Errorf("chapters %+v", got)
	}
}

func checkCues(t *testing.T, r *Reader, want map[int]string) {
	t.Helper()
	decoders := map[int]*subtitle.Decoder{}
	for _, tr := range r.Tracks() {
		if tr.Kind == media.KindSubtitle {
			d, err := subtitle.NewDecoder(tr)
			if err != nil {
				t.Fatal(err)
			}
			decoders[tr.ID] = d
		}
	}
	got := map[int]string{}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if d := decoders[p.Track]; d != nil {
			cues, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range cues {
				got[p.Track] += c.Text
			}
		}
	}
	for id, text := range want {
		if got[id] != text {
			t.Errorf("track %d: %q, want %q", id, got[id], text)
		}
	}
}

func TestLanguageCodes(t *testing.T) {
	for _, c := range []struct {
		v    uint16
		qt   bool
		want string
	}{{0x15c7, false, "eng"}, {0x55c4, false, "und"}, {0x7fff, false, ""}, {0, false, ""}, {0, true, "eng"}, {2, false, "deu"}, {0x3ff, true, ""}} {
		if got := language(c.v, c.qt); got != c.want {
			t.Errorf("language(%#x, %v) = %q, want %q", c.v, c.qt, got, c.want)
		}
	}
}

func FuzzMetadata(f *testing.F) {
	for _, name := range []string{"testdata/chapters.mp4", "testdata/chapters.mov"} {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := NewReaderOptions(bytes.NewReader(data), &ReaderOptions{MaxHeader: 1 << 20, MaxFragment: 1 << 20, MaxPacket: 1 << 20, MaxSamples: 1 << 16})
		if err != nil {
			return
		}
		r.Chapters()
		for range 100 {
			if _, err := r.ReadPacket(); err != nil {
				break
			}
		}
	})
}
