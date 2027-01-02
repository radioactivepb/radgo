package player

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// A file with thousands of cues at one moment, or one of megabytes, must not
// have them all laid out.
func TestShownBounded(t *testing.T) {
	tr := &textTrack{}
	tr.add(subtitle.Cue{Start: 0, End: time.Hour, Text: strings.Repeat("a", maxShownText+1)})
	for range 5000 {
		tr.add(subtitle.Cue{Start: time.Second, End: time.Hour, Text: "b"})
	}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	if cues, _ := x.at(1, 0); len(cues) != 0 {
		t.Errorf("a cue of %d bytes is shown", len(cues[0].Text))
	}
	if cues, _ := x.at(1, 2*time.Second); len(cues) != maxShown {
		t.Errorf("%d cues, want %d", len(cues), maxShown)
	}
}

// A styled script has more events at a moment than a plain one.
func TestShownStyled(t *testing.T) {
	tr := &textTrack{}
	for i := range 2 * maxShownASS {
		tr.add(subtitle.Cue{End: time.Hour, Text: "b", ASS: &subtitle.ASSEvent{ReadOrder: i, Text: strings.Repeat("x", 100)}})
	}
	x := &texts{tracks: map[int]*textTrack{1: tr}}
	if cues, _ := x.at(1, 0); len(cues) != maxShownASS {
		t.Errorf("%d events, want %d", len(cues), maxShownASS)
	}
	for i := range tr.cues {
		tr.cues[i].ASS.Text = strings.Repeat("x", maxShownASSText/10)
	}
	if cues, _ := x.at(1, 0); len(cues) != 9 {
		t.Errorf("%d long events, want 9", len(cues))
	}
}

func TestSubtitleFonts(t *testing.T) {
	data, err := os.ReadFile("../matroska/testdata/styled.mkv")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]io.Reader{
		"ReaderAt": bytes.NewReader(data),
		"Seeker":   struct{ io.ReadSeeker }{bytes.NewReader(data)},
		"stream":   struct{ io.Reader }{bytes.NewReader(data)},
	} {
		p, err := Open(r, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		fonts := p.SubtitleFonts()
		if name == "stream" {
			if fonts != nil {
				t.Errorf("%s: %d fonts", name, len(fonts))
			}
		} else if len(fonts) != 1 || fonts[0].Name != "sans-bold.ttf" || len(fonts[0].Data) < 20000 {
			t.Errorf("%s: %d fonts", name, len(fonts))
		}
		p.Close()
	}
	p, err := OpenFile("testdata/clip.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if f := p.SubtitleFonts(); f != nil {
		t.Errorf("%d fonts in a file without", len(f))
	}
}

// fakeFiles is a container of files that are only listed.
type fakeFiles []media.Attachment

func (f fakeFiles) Attachments() []media.Attachment { return f }

func (f fakeFiles) ReadAttachment(i int) ([]byte, error) {
	if f[i].Name == "broken.ttf" {
		return nil, io.ErrUnexpectedEOF
	}
	return []byte{1}, nil
}

func TestWhichFonts(t *testing.T) {
	f := fakeFiles{
		{Name: "cover.jpg", MediaType: "image/jpeg", Size: 1},
		{Name: "a.TTF", MediaType: "application/octet-stream", Size: 1},
		{Name: "b", MediaType: "application/vnd.ms-opentype", Size: 1},
		{Name: "broken.ttf", Size: 1},
		{Name: "huge.otf", MediaType: "font/otf", Size: maxFontBytes + 1},
		{Name: "c.otf", MediaType: "font/otf", Size: 1},
	}
	var names []string
	for _, f := range readFonts(f) {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "a.TTF b c.otf" {
		t.Errorf("fonts %s", got)
	}
	for range maxFonts {
		f = append(f, f[1])
	}
	if n := len(readFonts(f)); n != maxFonts {
		t.Errorf("%d fonts, want %d", n, maxFonts)
	}
}
