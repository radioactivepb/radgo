package subtitle_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

func found(t *testing.T, fsys fs.FS, video string) []string {
	t.Helper()
	list, err := subtitle.Find(fsys, video)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range list {
		d := fmt.Sprintf("%s %s %q", s.Path, s.Format, s.Language)
		if s.Forced {
			d += " forced"
		}
		if s.HearingImpaired {
			d += " sdh"
		}
		if s.Label != "" {
			d += " [" + s.Label + "]"
		}
		out = append(out, d)
	}
	return out
}

func files(names ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for _, n := range names {
		m[n] = &fstest.MapFile{Data: []byte("x")}
	}
	return m
}

func TestFind(t *testing.T) {
	fsys := files(
		"v/Film.mkv", "v/Film.Part2.mkv", "v/Other.mp4",
		"v/Film.srt",
		"v/film.EN.SRT",
		"v/Film.pt-BR.forced.ass",
		"v/Film.en.hi.vtt",
		"v/Film.hi.srt",
		"v/Film.eng.sdh.sup",
		"v/Film.de.Commentary.srt",
		"v/Film_french.ssa",
		"v/Film (Spanish).srt",
		"v/Film-zh-Hans.srt",
		"v/Film 2.srt",     // another film
		"v/Filmed.srt",     // and another
		"v/Film.Part2.srt", // the other video's
		"v/Film.nl.idx", "v/Film.nl.sub",
		"v/Film.sv.idx", // no .sub
		"v/Film.txt", "v/Film.sub",
		"v/Subs/Film.ja.srt",
		"v/Subs/2_English.srt", // not the only video
		"v/Subs/Film/3_Korean.srt",
	)
	want := []string{
		`v/Film.srt SRT ""`,
		`v/Film.de.Commentary.srt SRT "de" [Commentary]`,
		`v/Film.en.hi.vtt WebVTT "en" sdh`,
		`v/Film.eng.sdh.sup SUP "en" sdh`,
		`v/film.EN.SRT SRT "en"`,
		`v/Film (Spanish).srt SRT "es"`,
		`v/Film_french.ssa ASS "fr"`,
		`v/Film.hi.srt SRT "hi"`,
		`v/Subs/Film.ja.srt SRT "ja"`,
		`v/Subs/Film/3_Korean.srt SRT "ko"`,
		`v/Film.nl.idx IDX "nl"`,
		`v/Film.pt-BR.forced.ass ASS "pt-BR" forced`,
		`v/Film-zh-Hans.srt SRT "zh-Hans"`,
	}
	if got := found(t, fsys, "v/Film.mkv"); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := found(t, fsys, "v/Film.Part2.mkv"); !slices.Equal(got, []string{`v/Film.Part2.srt SRT ""`}) {
		t.Errorf("the second part: %q", got)
	}
	// The only video of a folder has all that is in its Subs.
	only := files("Film.mp4", "subtitles/2_English.srt", "subtitles/English (SDH).srt", "subtitles/readme.txt")
	want = []string{`subtitles/2_English.srt SRT "en"`, `subtitles/English (SDH).srt SRT "en" sdh`}
	if got := found(t, only, "Film.mp4"); !slices.Equal(got, want) {
		t.Errorf("only video: %q", got)
	}
	if _, err := subtitle.Find(fsys, "no/such.mkv"); err == nil {
		t.Error("a folder that is not there")
	}
}

func screenText(t *testing.T, s subtitle.Screen) string {
	return fmt.Sprintf("%v-%v %s", s.Start, s.End, describe(t, s))
}

// noSeek hides ReadAt, as some file systems have none.
type noSeek struct{ fs.FS }

func (n noSeek) Open(name string) (fs.File, error) {
	f, err := n.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return struct{ fs.File }{f}, nil
}

func (n noSeek) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(n.FS, name) }

// Screens read at any place are those that reading the file in order gives.
func TestLoad(t *testing.T) {
	idx, sub := vobFiles(t)
	dir := t.TempDir()
	for name, data := range map[string]string{
		"a.en.sup": string(sup()), "a.idx": idx, "a.sub": string(sub),
		"a.srt": "1\n00:00:01,000 --> 00:00:02,000\nHello\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var inOrder []string
	r := subtitle.NewSUPReader(bytes.NewReader(sup()))
	for {
		s, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		inOrder = append(inOrder, screenText(t, s))
	}
	for _, fsys := range []fs.FS{os.DirFS(dir), noSeek{os.DirFS(dir)}} {
		list, err := subtitle.Find(fsys, "a.mkv")
		if err != nil || len(list) != 3 {
			t.Fatalf("%v %v", list, err)
		}
		for _, s := range list {
			loaded, err := s.Load(fsys, nil)
			if err != nil {
				t.Fatalf("%s: %v", s.Path, err)
			}
			switch s.Format {
			case subtitle.SRT:
				if len(loaded) != 1 || len(loaded[0].Script.Cues) != 1 || loaded[0].Pictures != nil {
					t.Errorf("srt: %+v", loaded)
				}
			case subtitle.SUP:
				p := loaded[0].Pictures
				if loaded[0].Language != "en" || p.Len() != len(inOrder) {
					t.Fatalf("sup: %q, %d screens, want %d", loaded[0].Language, p.Len(), len(inOrder))
				}
				// Forwards, backwards and jumping about.
				order := []int{}
				for i := range p.Len() {
					order = append(order, i)
				}
				for i := range p.Len() {
					order = append(order, p.Len()-1-i, i/2)
				}
				for _, i := range order {
					got, err := p.Screen(i)
					if err != nil {
						t.Fatal(err)
					}
					if got.Start != p.Start(i) || screenText(t, got) != inOrder[i] {
						t.Errorf("sup screen %d: %s, want %s", i, screenText(t, got), inOrder[i])
					}
				}
			case subtitle.IDX:
				p := loaded[0].Pictures
				if len(loaded) != 1 || loaded[0].Language != "en" || p.Len() != 2 || p.Start(1) <= p.Start(0) {
					t.Fatalf("idx: %+v", loaded)
				}
				for i := range p.Len() {
					got, err := p.Screen(i)
					if err != nil || got.Start != p.Start(i) || len(got.Pictures) != 1 {
						t.Errorf("idx screen %d: %v %v", i, got, err)
					}
				}
			}
		}
	}
	for _, bad := range []string{"", "PG", "not a sup file at all, but long enough"} {
		s := subtitle.Sidecar{Path: "x.sup", Format: subtitle.SUP}
		if _, err := s.Load(fstest.MapFS{"x.sup": {Data: []byte(bad)}}, nil); !errors.Is(err, subtitle.ErrFormat) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func FuzzSUPFile(f *testing.F) {
	f.Add(sup())
	f.Fuzz(func(t *testing.T, data []byte) {
		s := subtitle.Sidecar{Path: "x.sup", Format: subtitle.SUP}
		loaded, err := s.Load(fstest.MapFS{"x.sup": {Data: data}}, nil)
		if err != nil {
			return
		}
		p := loaded[0].Pictures
		for i := range min(p.Len(), 16) {
			p.Screen(i)
		}
		p.Screen(p.Len() - 1)
		p.Screen(0)
	})
}
