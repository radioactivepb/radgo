package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// tagsWrite writes t to the file b and returns the new file.
func tagsWrite(t testing.TB, b []byte, tg *Tags, opt *WriteOptions) ([]byte, error) {
	t.Helper()
	var out bytes.Buffer
	err := Write(&out, bytes.NewReader(b), int64(len(b)), tg, opt)
	return out.Bytes(), err
}

// tagsWriteSummary is the part of t that Write promises to keep.
func tagsWriteSummary(t *Tags) Tags {
	return Tags{Title: t.Title, Artist: t.Artist, Album: t.Album, AlbumArtist: t.AlbumArtist,
		Composer: t.Composer, Genre: t.Genre, Comment: t.Comment, Date: t.Date, Year: t.Year,
		Track: t.Track, TrackTotal: t.TrackTotal, Disc: t.Disc, DiscTotal: t.DiscTotal, ReplayGain: t.ReplayGain}
}

func tagsWriteCheck(t testing.TB, got, want *Tags) {
	t.Helper()
	g, w := tagsWriteSummary(got), tagsWriteSummary(want)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("summary\n got  %+v\n want %+v", g, w)
	}
}

func tagsWritePicsEqual(a, b []Picture) bool {
	return slices.EqualFunc(a, b, func(x, y Picture) bool {
		return x.Type == y.Type && x.MIME == y.MIME && x.Description == y.Description && bytes.Equal(x.Data, y.Data)
	})
}

// tagsWriteAudio returns the bytes after the tags at the start of an MP3
// or FLAC file: what Write must never change.
func tagsWriteAudio(t testing.TB, b []byte) []byte {
	t.Helper()
	s := newState(bytes.NewReader(b), int64(len(b)), &Options{SkipPictures: true})
	s.lay = &layout{v1: -1}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	end := int64(len(b))
	if s.lay.ape != nil {
		end = s.lay.ape.start
	} else if s.lay.v1 >= 0 {
		end = s.lay.v1
	}
	switch {
	case s.lay.flac != nil:
		return b[s.lay.flac.end:end]
	case s.lay.id3 != nil:
		return b[s.lay.id3.end:end]
	}
	return b[:end]
}

// TestTagsWriteRoundTrip changes every summary field of the FFmpeg files
// and reads them back.
func TestTagsWriteRoundTrip(t *testing.T) {
	cover := tagsFile(t, "cover.png")
	for _, name := range []string{"v23.mp3", "v24.mp3", "t.flac"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			tg, err := tagsRead(t, file, nil)
			if err != nil {
				t.Fatal(err)
			}
			tg.Title = "Ünïcode ☃ title"
			tg.Artist = ""
			tg.Album = "New Album"
			tg.Genre = "Jazz"
			tg.Comment = "New comment"
			tg.Date, tg.Year = "2021-12-31", 2021
			tg.Track, tg.TrackTotal = 5, 0
			tg.Disc, tg.DiscTotal = 0, 3
			tg.ReplayGain = ReplayGain{TrackGain: 1.25, HasTrack: true, TrackPeak: 0.5, AlbumGain: -3, HasAlbum: true, AlbumPeak: 0.75}
			tg.Pictures = []Picture{
				{Type: PictureBackCover, MIME: "image/png", Description: "back ☃", Data: cover},
				{Type: PictureFrontCover, MIME: "image/png", Description: "front", Data: cover[:len(cover)/2]},
			}
			custom := Field{Key: "TXXX:Custom", Value: "custom value"}
			if name == "t.flac" {
				custom.Key = "CUSTOM"
			}
			tg.Fields = append(tg.Fields, custom)
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back, err := tagsRead(t, out, nil)
			if err != nil {
				t.Fatal(err)
			}
			tagsWriteCheck(t, back, tg)
			if !tagsWritePicsEqual(back.Pictures, tg.Pictures) {
				t.Errorf("pictures %+v", back.Pictures)
			}
			if v, ok := back.Get(custom.Key); !ok || v != "custom value" {
				t.Errorf("custom field %q %v", v, ok)
			}
			if !bytes.Equal(tagsWriteAudio(t, out), tagsWriteAudio(t, file)) {
				t.Error("audio changed")
			}
			if back.Duration != tagsMust(tagsRead(t, file, nil)).Duration {
				t.Errorf("duration %v", back.Duration)
			}
			// Writing what was read back changes nothing.
			again, err := tagsWrite(t, out, back, nil)
			if err != nil || !bytes.Equal(again, out) {
				t.Errorf("second write differs: %v", err)
			}
		})
	}
}

func tagsMust(t *Tags, err error) *Tags {
	if err != nil {
		panic(err)
	}
	return t
}

// TestTagsWriteKeepsFields writes the tags Read returned unchanged: the
// main tag's raw values come back as they were.
func TestTagsWriteKeepsFields(t *testing.T) {
	for _, name := range []string{"v23.mp3", "v24.mp3", "t.flac"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			tg := tagsMust(tagsRead(t, file, nil))
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			if !slices.Equal(back.Fields, tg.Fields) {
				t.Errorf("fields\n got  %v\n want %v", back.Fields, tg.Fields)
			}
			tagsWriteCheck(t, back, tg)
			if !tagsWritePicsEqual(back.Pictures, tg.Pictures) {
				t.Error("pictures changed")
			}
		})
	}
}

// TestTagsWriteMultiValue keeps separate values in ID3v2.4, FLAC and
// APEv2, and joins them in ID3v2.3.
func TestTagsWriteMultiValue(t *testing.T) {
	audio := tagsMP3Audio(t)
	for _, c := range []struct {
		name string
		file []byte
		src  string
		key  string
		n    int
	}{
		{"id3v2.4", append(tagsID3Tag(4, 0, tagsID3Frame(4, "TPE1", 0, []byte("\x03A\x00B"))), audio...), SourceID3v24, "TPE1", 2},
		{"id3v2.3", append(tagsID3Tag(3, 0, tagsID3Frame(3, "TPE1", 0, []byte("\x00A"))), audio...), SourceID3v23, "TPE1", 1},
		{"flac", tagsWriteFLAC(t, tagsVorbisComments("ARTIST=A", "ARTIST=B")), SourceVorbis, "ARTIST", 2},
		{"apev2", append([]byte("MAC \x96\x0f"), tagsAPE([][3]string{{"Artist", "A\x00B", ""}})...), SourceAPEv2, "Artist", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			tg := tagsMust(tagsRead(t, c.file, nil))
			// A value added to Fields must agree with the summary.
			tg.Fields = append(tg.Fields, Field{Source: c.src, Key: c.key, Value: "C"})
			tg.Artist += "; C"
			out, err := tagsWrite(t, c.file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			var vals []string
			for _, f := range back.Fields {
				if f.Key == c.key {
					vals = append(vals, f.Value)
				}
			}
			want := []string{"A", "B", "C"}
			if c.n == 1 {
				want = []string{"A; C"}
			}
			if !slices.Equal(vals, want) {
				t.Errorf("values %q, want %q", vals, want)
			}
			// Changing the summary value replaces all of them.
			back.Artist = "D"
			out, err = tagsWrite(t, out, back, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := tagsMust(tagsRead(t, out, nil)); b.Artist != "D" {
				t.Errorf("artist %q", b.Artist)
			}
		})
	}
}

// tagsWriteFLAC builds a FLAC file: STREAMINFO, an APPLICATION block,
// a SEEKTABLE, the given comments, padding, and fake audio.
func tagsWriteFLAC(t testing.TB, comments []byte) []byte {
	t.Helper()
	si := make([]byte, 34)
	binary.BigEndian.PutUint64(si[10:], 44100<<44|2<<41|15<<36|44100)
	var b []byte
	b = append(b, "fLaC"...)
	block := func(typ byte, body []byte) {
		n := len(body)
		b = append(b, typ, byte(n>>16), byte(n>>8), byte(n))
		b = append(b, body...)
	}
	block(0, si)
	block(2, []byte("TEST app data"))
	block(3, make([]byte, 18))
	block(4, comments)
	block(0x81, make([]byte, 100))
	return append(b, 0xFF, 0xF8, 1, 2, 3, 4, 5)
}

// TestTagsWriteKeepsData checks that data the summary does not cover
// survives: FLAC blocks and the vendor string, ID3v2 frames, APEv2
// binary items, and Lyrics3v2 between APEv2 and ID3v1.
func TestTagsWriteKeepsData(t *testing.T) {
	t.Run("flac", func(t *testing.T) {
		file := tagsWriteFLAC(t, tagsVorbisComments("TITLE=x"))
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = strings.Repeat("long title ", 100) + "end" // does not fit: rewritten
		out, err := tagsWrite(t, file, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"TEST app data", "\x04\x00\x00\x00test", "\x03\x00\x00\x12"} {
			if !bytes.Contains(out, []byte(want)) {
				t.Errorf("lost %q", want)
			}
		}
		if b := tagsMust(tagsRead(t, out, nil)); !bytes.HasSuffix(out, []byte{0xFF, 0xF8, 1, 2, 3, 4, 5}) || b.Title != tg.Title {
			t.Errorf("bad result: %q", b.Title)
		}
		// The new padding is DefaultPadding.
		if len(out)-len(file) != len(tg.Title)-1+DefaultPadding-100 {
			t.Errorf("grew by %d", len(out)-len(file))
		}
	})
	t.Run("id3", func(t *testing.T) {
		priv := tagsID3Frame(4, "PRIV", 0, []byte("owner\x00data"))
		gone := tagsID3Frame(4, "POPM", 0x4000, []byte("x\x00\x01")) // discard when the tag changes
		file := append(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), priv, gone,
			tagsID3Frame(4, "COMM", 0, []byte("\x03deu\x00Kommentar"))), tagsMP3Audio(t)...)
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = "y"
		out, err := tagsWrite(t, file, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, priv) || bytes.Contains(out, gone) {
			t.Error("PRIV lost or POPM kept")
		}
		if !bytes.Contains(out, []byte("COMM\x00\x00\x00\x0e\x00\x00\x03deu\x00Kommentar")) {
			t.Error("comment language lost")
		}
	})
	t.Run("ape", func(t *testing.T) {
		ape := tagsAPE([][3]string{{"Title", "T", ""}, {"Blob", "\x01\x02", "bin"}, {"Cover Art (Front)", "f\x00img", "bin"}})
		lyrics := []byte("LYRICSBEGININD00002110" + "000022LYRICS200")
		file := slices.Concat(tagsMP3Audio(t), ape, lyrics, tagsID3v1("V1", 1, 17))
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = "New"
		out, err := tagsWrite(t, file, tg, &WriteOptions{KeepPictures: true})
		if err != nil {
			t.Fatal(err)
		}
		back := tagsMust(tagsRead(t, out, nil))
		if back.Title != "New" || len(back.Pictures) != 1 || string(back.Pictures[0].Data) != "img" ||
			!bytes.Contains(out, []byte("Blob\x00\x01\x02")) || !bytes.Contains(out, lyrics) {
			t.Errorf("%+v", back)
		}
		if strings.Join(back.Sources, ",") != "id3v2.4,apev2,id3v1" {
			t.Errorf("sources %v", back.Sources)
		}
	})
}

// TestTagsWriteNoStaleValues clears fields of an MP3 with ID3v2, APEv2
// and ID3v1 and of a FLAC file with an ID3v2 tag in front: the values
// of the other tags must not show through.
func TestTagsWriteNoStaleValues(t *testing.T) {
	cover := tagsFile(t, "cover.png")
	id3 := tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00ID3 Title")), tagsID3Frame(3, "TALB", 0, []byte("\x00ID3 Album")))
	ape := tagsAPE([][3]string{{"Title", "APE Title", ""}, {"Album", "APE Album", ""}, {"Genre", "Pop", ""},
		{"Cover Art (Front)", "f\x00" + string(cover), "bin"}})
	files := map[string][]byte{
		"mp3":  slices.Concat(id3, tagsMP3Audio(t), ape, tagsID3v1("V1 Title", 4, 17)),
		"flac": slices.Concat(id3, tagsWriteFLAC(t, tagsVorbisComments("TITLE=Vorbis"))),
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			tg := tagsMust(tagsRead(t, file, nil))
			if tg.Title == "" || tg.Album == "" {
				t.Fatalf("%+v", tg)
			}
			want := &Tags{Artist: "Only Artist"}
			out, err := tagsWrite(t, file, want, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			tagsWriteCheck(t, back, want)
			if len(back.Pictures) != 0 {
				t.Errorf("%d pictures", len(back.Pictures))
			}
			if !slices.Equal(back.Sources, tg.Sources) {
				t.Errorf("sources %v, were %v", back.Sources, tg.Sources)
			}
		})
	}
}

// TestTagsWriteNew adds an ID3v2.4 tag to an MP3 that has none.
func TestTagsWriteNew(t *testing.T) {
	audio := tagsMP3Audio(t)
	want := &Tags{Title: "T", Date: "2020-01-02", Year: 2020, Track: 1, TrackTotal: 2,
		ReplayGain: ReplayGain{TrackGain: -6.5, HasTrack: true}}
	out, err := tagsWrite(t, audio, want, &WriteOptions{Padding: -1})
	if err != nil {
		t.Fatal(err)
	}
	back := tagsMust(tagsRead(t, out, nil))
	tagsWriteCheck(t, back, want)
	if !slices.Equal(back.Sources, []string{SourceID3v24}) || !bytes.HasSuffix(out, audio) {
		t.Errorf("sources %v", back.Sources)
	}
	if bytes.Contains(out, make([]byte, 16)) {
		t.Error("padding written with Padding -1")
	}
	// Year alone sets the date.
	back.Year = 1999
	out, err = tagsWrite(t, out, back, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Date != "1999" || b.Year != 1999 {
		t.Errorf("date %q year %d", b.Date, b.Year)
	}
	// Nothing to write and no tag: the file is unchanged.
	out, err = tagsWrite(t, audio, &Tags{}, nil)
	if err != nil || !bytes.Equal(out, audio) {
		t.Errorf("empty write: %v", err)
	}
}

// TestTagsWriteID3v23Date splits the date into TYER and TDAT, and an
// ID3v2.2 tag is upgraded to 2.4 with its picture kept.
func TestTagsWriteID3Versions(t *testing.T) {
	audio := tagsMP3Audio(t)
	file := append(tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00x"))), audio...)
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Date = "2019-04-05"
	tg.Year = 2019
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("TYER\x00\x00\x00\x05\x00\x00\x002019")) || !bytes.Contains(out, []byte("TDAT\x00\x00\x00\x05\x00\x00\x000504")) {
		t.Error("no TYER and TDAT")
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Date != "2019-04-05" || b.Sources[0] != SourceID3v23 {
		t.Errorf("%+v", b)
	}
	// ID3v2.3 text outside Latin-1 is UTF-16.
	tg.Title = "☃"
	out, err = tagsWrite(t, file, tg, nil)
	if err != nil || tagsMust(tagsRead(t, out, nil)).Title != "☃" || !bytes.Contains(out, []byte("\x01\xff\xfe\x03\x26")) {
		t.Errorf("UTF-16 title: %v", err)
	}

	pic := []byte("\x00PNG\x03desc\x00" + "\x89PNG\r\n\x1a\nxx")
	v22 := []byte("ID3\x02\x00\x00\x00\x00\x00\x00")
	frames := append([]byte("TT2\x00\x00\x02\x00x"), "PIC\x00\x00"...)
	frames = append(frames, byte(len(pic)))
	frames = append(frames, pic...)
	v22[9] = byte(len(frames))
	file = slices.Concat(v22, frames, audio)
	tg = tagsMust(tagsRead(t, file, &Options{SkipPictures: true}))
	out, err = tagsWrite(t, file, tg, &WriteOptions{KeepPictures: true})
	if err != nil {
		t.Fatal(err)
	}
	b := tagsMust(tagsRead(t, out, nil))
	if b.Title != "x" || b.Sources[0] != SourceID3v24 || len(b.Pictures) != 1 || b.Pictures[0].MIME != "image/png" ||
		b.Pictures[0].Description != "desc" {
		t.Errorf("%+v", b)
	}
}

// TestTagsWriteFile checks in-place and atomic writes.
func TestTagsWriteFile(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.flac")
	orig := tagsFile(t, "t.flac")
	if err := os.WriteFile(name, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	st0, _ := os.Stat(name)
	tg := tagsMust(ReadFile(name, nil))

	// A small change fits in the padding: same file, same size.
	tg.Title = "Short"
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(name)
	if !os.SameFile(st0, st1) || st1.Size() != st0.Size() {
		t.Errorf("not in place: size %d -> %d", st0.Size(), st1.Size())
	}
	if b := tagsMust(ReadFile(name, nil)); b.Title != "Short" {
		t.Errorf("title %q", b.Title)
	}

	// Atomic forces a new file even when it fits.
	tg.Title = "Short2"
	if err := WriteFile(name, tg, &WriteOptions{Atomic: true}); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(name)
	if os.SameFile(st1, st2) {
		t.Error("not replaced")
	}
	// Windows has only a read-only bit: every writable file is 0666.
	if runtime.GOOS != "windows" && st2.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want the original 0600", st2.Mode())
	}

	// A large picture does not fit: replaced atomically, with padding.
	big := bytes.Repeat([]byte{1}, 100000)
	tg.Pictures = append(tg.Pictures, Picture{Type: PictureArtist, MIME: "image/x-test", Data: big})
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	b := tagsMust(ReadFile(name, nil))
	if len(b.Pictures) != 2 || !bytes.Equal(b.Pictures[1].Data, big) {
		t.Errorf("%d pictures", len(b.Pictures))
	}
	// Removing it again leaves the space as padding, in place.
	st3, _ := os.Stat(name)
	tg.Pictures = tg.Pictures[:1]
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	st4, _ := os.Stat(name)
	if !os.SameFile(st3, st4) || st3.Size() != st4.Size() {
		t.Error("not in place after removing a picture")
	}
	if b := tagsMust(ReadFile(name, nil)); len(b.Pictures) != 1 || b.Duration != tg.Duration {
		t.Errorf("%d pictures, duration %v", len(b.Pictures), b.Duration)
	}

	// Errors leave the file as it was, and no temporary file behind.
	before, _ := os.ReadFile(name)
	tg.Fields = append(tg.Fields, Field{Key: "BAD=KEY", Value: "x"})
	if err := WriteFile(name, tg, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad key: %v", err)
	}
	tg.Fields = tg.Fields[:len(tg.Fields)-1]
	tg.Title = "a\x00b"
	if err := WriteFile(name, tg, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("NUL: %v", err)
	}
	after, _ := os.ReadFile(name)
	if !bytes.Equal(before, after) {
		t.Error("file changed on error")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("%d files in the folder", len(ents))
	}
}

func TestTagsWriteErrors(t *testing.T) {
	for _, name := range []string{"t.mka"} {
		file := tagsFile(t, name)
		_, err := tagsWrite(t, file, &Tags{Title: "x"}, nil)
		if !errors.Is(err, ErrWriteUnsupported) || !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// ID3v1 alone cannot carry the summary.
	if _, err := tagsWrite(t, append(bytes.Repeat([]byte{1}, 100), tagsID3v1("x", 0, 0)...), &Tags{}, nil); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("ID3v1 only: %v", err)
	}
	mp3 := tagsFile(t, "v24.mp3")
	for _, c := range []struct {
		name string
		tg   Tags
	}{
		{"id3 key", Tags{Fields: []Field{{Key: "TITLE", Value: "x"}}}},
		{"utf8", Tags{Artist: "\xff"}},
		{"year", Tags{Year: 10000}},
		{"track", Tags{Track: -1}},
		{"mime", Tags{Pictures: []Picture{{MIME: "image/ü", Data: []byte{1}}}}},
	} {
		if _, err := tagsWrite(t, mp3, &c.tg, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := tagsWrite(t, mp3, &Tags{}, &WriteOptions{Padding: 1 << 25}); !errors.Is(err, ErrInvalid) {
		t.Errorf("padding: %v", err)
	}
	if _, err := tagsWrite(t, mp3, &Tags{}, &WriteOptions{Limits: &Options{MaxBytes: 10}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limits: %v", err)
	}
}

// FuzzWrite writes tags to arbitrary files: Write must not panic, and
// what it writes must read back as the tags given.
func FuzzWrite(f *testing.F) {
	for _, name := range []string{"v23.mp3", "v24.mp3", "t.flac"} {
		b, _ := os.ReadFile(filepath.Join("testdata", name))
		f.Add(b, false, "", "")
	}
	f.Add(tagsWriteFLAC(f, tagsVorbisComments("TITLE=x", "METADATA_BLOCK_PICTURE=AAAAAw==")), true, " (12) x", "2019-04-05")
	f.Add(slices.Concat(tagsID3Tag(3, 0x80, tagsID3Frame(3, "TIT2", 0, []byte("\x00\xff\x00x"))), tagsAPE([][3]string{{"Title", "x", ""}}), tagsID3v1("x", 1, 2)), false, "((x", "1999")
	f.Add(tagsID3Tag(2, 0, []byte("TT2\x00\x00\x02\x00x")), true, "☃", "2019-1x-05")
	want := &Tags{Title: "Fuzz", Artist: "A", Genre: "Rock", Date: "2001-02-03", Year: 2001, Track: 2, TrackTotal: 9,
		ReplayGain: ReplayGain{TrackGain: -1.5, HasTrack: true},
		Pictures:   []Picture{{Type: PictureFrontCover, MIME: "image/png", Description: "d", Data: []byte("\x89PNG\r\n\x1a\n")}},
		Fields:     []Field{{Key: "TXXX:x", Value: "y"}}}
	f.Fuzz(func(t *testing.T, b []byte, keep bool, text, date string) {
		want := *want
		if checkText(text) == nil && checkText(date) == nil {
			want.Genre, want.Comment, want.Date, want.Year = text, text, date, parseYear(date)
			if t := strings.TrimSpace(text); t != "" && digits(t) {
				want.Genre = "g" + text // an ID3v2 genre number means an ID3v1 genre
			}
		}
		lim := &Options{MaxBytes: 1 << 20, MaxFields: 64, MaxPictures: 4}
		opt := &WriteOptions{Limits: lim, KeepPictures: keep}
		cur, _ := tagsRead(t, b, &Options{MaxBytes: lim.MaxBytes, MaxFields: lim.MaxFields, MaxPictures: lim.MaxPictures, SkipPictures: true})
		// The file's own tags, changed.
		if tg, err := tagsRead(t, b, lim); err == nil {
			tg.Title = "Changed"
			if out, err := tagsWrite(t, b, tg, opt); err == nil {
				back, err := tagsRead(t, out, nil)
				if err != nil {
					t.Fatalf("own tags: written file unreadable: %v", err)
				}
				if back.Title != "Changed" {
					t.Fatalf("own tags: title %q", back.Title)
				}
			}
		}
		out, err := tagsWrite(t, b, &want, opt)
		if err != nil {
			return
		}
		tgt, _ := target(&want, cur)
		back, err := tagsRead(t, out, nil)
		if err != nil {
			t.Fatalf("written file unreadable: %v", err)
		}
		if back.Format == FormatMP3 || back.Format == FormatFLAC || back.Format == "" {
			if len(back.Sources) > 0 && back.Sources[0] == SourceID3v23 {
				// ID3v2.3 keeps only a date's year, day and month.
				yr, dm, _ := id3v23Date(tgt.Date)
				if tgt.Date = yr; dm != "" {
					tgt.Date += "-" + dm[2:] + "-" + dm[:2]
				}
				tgt.Year = parseYear(tgt.Date)
			}
			tagsWriteCheck(t, back, tgt)
			if !keep && !tagsWritePicsEqual(back.Pictures, want.Pictures) {
				t.Fatalf("pictures %+v", back.Pictures)
			}
		}
	})
}

// TestTagsWriteDateYear changes only Date, then only Year: the changed
// one wins over the other, which still holds the file's value.
func TestTagsWriteDateYear(t *testing.T) {
	for _, name := range []string{"v23.mp3", "v24.mp3", "t.flac"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			tg := tagsMust(tagsRead(t, file, nil))
			if tg.Date != "2019-04-05" || tg.Year != 2019 {
				t.Fatalf("date %q year %d", tg.Date, tg.Year)
			}
			tg.Date = "2005-06-07" // Year still 2019
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			if back.Date != "2005-06-07" || back.Year != 2005 {
				t.Errorf("date only: date %q year %d", back.Date, back.Year)
			}
			back.Year = 1990 // Date still 2005-06-07
			out, err = tagsWrite(t, out, back, nil)
			if err != nil {
				t.Fatal(err)
			}
			back = tagsMust(tagsRead(t, out, nil))
			if back.Date != "1990" || back.Year != 1990 {
				t.Errorf("year only: date %q year %d", back.Date, back.Year)
			}
			// Date cleared and a new Year: that year.
			back.Date, back.Year = "", 1980
			out, err = tagsWrite(t, out, back, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := tagsMust(tagsRead(t, out, nil)); b.Date != "1980" || b.Year != 1980 {
				t.Errorf("cleared date: date %q year %d", b.Date, b.Year)
			}
		})
	}
}

// TestTagsWriteYearOnly writes a fresh Tags with only the file's year:
// that year is the date. Clearing both Date and Year removes the date.
func TestTagsWriteYearOnly(t *testing.T) {
	for _, name := range []string{"v23.mp3", "v24.mp3", "t.flac"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			if tg := tagsMust(tagsRead(t, file, nil)); tg.Year != 2019 {
				t.Fatalf("year %d", tg.Year)
			}
			out, err := tagsWrite(t, file, &Tags{Title: "n", Year: 2019}, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			if back.Date != "2019" || back.Year != 2019 {
				t.Errorf("year only: date %q year %d", back.Date, back.Year)
			}
			back.Date, back.Year = "", 0
			out, err = tagsWrite(t, out, back, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := tagsMust(tagsRead(t, out, nil)); b.Date != "" || b.Year != 0 {
				t.Errorf("cleared: date %q year %d", b.Date, b.Year)
			}
		})
	}
}

// TestTagsWritePartialTag refuses to rewrite a tag Read had to stop
// parsing in, which would lose the frames, items or comments after the
// damage.
func TestTagsWritePartialTag(t *testing.T) {
	audio := tagsMP3Audio(t)
	cover := tagsFile(t, "cover.png")
	apic := tagsID3Frame(4, "APIC", 0, append([]byte("\x00image/png\x00\x03\x00"), cover...))
	title := tagsID3Frame(4, "TIT2", 0, []byte("\x03T"))
	oversized := []byte("TALB\x7f\x7f\x7f\x7f\x00\x00\x03A")
	ext3 := append([]byte{0, 0, 0x10, 0}, tagsID3Frame(3, "TIT2", 0, []byte("\x00T"))...) // extended header past the end
	ape := tagsAPE([][3]string{{"Title", "T", ""}, {"Album", "A", ""}})
	binary.LittleEndian.PutUint32(ape[32+15:], 0xFFFF) // the second item's size
	vc := tagsVorbisComments("TITLE=x", "ARTIST=y")
	binary.LittleEndian.PutUint32(vc[4+4+4+4+7:], 0xFFFF) // the second comment's size
	vcLow := tagsVorbisComments("TITLE=x", "ARTIST=y")
	binary.LittleEndian.PutUint32(vcLow[4+4:], 1) // one comment counted, two present
	apeLow := tagsAPE([][3]string{{"Title", "T", ""}, {"Album", "A", ""}})
	binary.LittleEndian.PutUint32(apeLow[len(apeLow)-32+16:], 1) // footer: one item counted, two present
	for _, c := range []struct {
		name string
		file []byte
	}{
		{"bad frame ID", slices.Concat(tagsID3Tag(4, 0, title, tagsID3Frame(4, "ab!?", 0, []byte("x")), apic), audio)},
		{"oversized frame", slices.Concat(tagsID3Tag(4, 0, title, oversized, apic), audio)},
		{"bad extended header", slices.Concat(tagsID3Tag(3, 0x40, ext3), audio)},
		{"ape item", slices.Concat(audio, ape)},
		{"vorbis comment", tagsWriteFLAC(t, vc)},
		{"vorbis vendor", tagsWriteFLAC(t, []byte{0xFF, 0, 0, 0, 1, 2, 3, 4, 5})},
		{"vorbis comment without =", tagsWriteFLAC(t, tagsVorbisComments("TITLE=x", "junk"))},
		{"vorbis count low", tagsWriteFLAC(t, vcLow)},
		{"ape count low", slices.Concat(audio, apeLow)},
	} {
		t.Run(c.name, func(t *testing.T) {
			tg, err := tagsRead(t, c.file, nil)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			tg.Title = "New"
			if _, err := tagsWrite(t, c.file, tg, nil); !errors.Is(err, ErrFormat) {
				t.Errorf("write: %v", err)
			}
		})
	}
	// The same tags undamaged can be written.
	for _, file := range [][]byte{slices.Concat(tagsID3Tag(4, 0, title, apic), audio),
		slices.Concat(audio, tagsAPE([][3]string{{"Title", "T", ""}, {"Album", "A", ""}})),
		tagsWriteFLAC(t, tagsVorbisComments("TITLE=x", "ARTIST=y"))} {
		tg := tagsMust(tagsRead(t, file, nil))
		if _, err := tagsWrite(t, file, tg, nil); err != nil {
			t.Error(err)
		}
	}
}

// TestTagsWriteFLACCommentTrailer: a FLAC comment block that ends in a
// stray framing byte (0x01, as in an Ogg Vorbis packet) or zero padding
// holds nothing Write would lose, so it is written, and the comments
// carry over.
func TestTagsWriteFLACCommentTrailer(t *testing.T) {
	for name, tail := range map[string][]byte{
		"framing bit": {1},
		"zero pad":    make([]byte, 7),
		"short junk":  {1, 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			file := tagsWriteFLAC(t, append(tagsVorbisComments("TITLE=x", "ARTIST=y", "MOOD=calm"), tail...))
			tg := tagsMust(tagsRead(t, file, nil))
			if tg.Title != "x" || tg.Artist != "y" {
				t.Fatalf("read %q %q", tg.Title, tg.Artist)
			}
			tg.Title = "New"
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			if back.Title != "New" || back.Artist != "y" || !bytes.Contains(out, []byte("MOOD=calm")) {
				t.Errorf("after write: %q %q", back.Title, back.Artist)
			}
		})
	}
}

// TestTagsWriteUnusedID3 leaves an MP3 whose ID3v2 tag Read skipped
// alone instead of replacing the tag.
func TestTagsWriteUnusedID3(t *testing.T) {
	audio := tagsMP3Audio(t)
	v25 := tagsID3Tag(5, 0, []byte("TIT2\x00\x00\x00\x02\x00\x00\x03x"))
	v22c := tagsID3Tag(2, 0x40, []byte("TT2\x00\x00\x02\x00x"))
	for name, tag := range map[string][]byte{"v2.5": v25, "compressed v2.2": v22c} {
		file := slices.Concat(tag, audio)
		tg := tagsMust(tagsRead(t, file, nil))
		if tg.Format != FormatMP3 {
			t.Fatalf("%s: format %q", name, tg.Format)
		}
		tg.Title = "New"
		if _, err := tagsWrite(t, file, tg, nil); !errors.Is(err, ErrWriteUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestTagsWriteDiscardFrames drops the frames marked to be discarded
// when the tag changes, in ID3v2.3 (0x8000) and 2.4 (0x4000), and keeps
// the others.
func TestTagsWriteDiscardFrames(t *testing.T) {
	for _, c := range []struct {
		ver  byte
		flag uint16
	}{{3, 0x8000}, {4, 0x4000}} {
		keep := tagsID3Frame(c.ver, "PRIV", 0, []byte("owner\x00data"))
		gone := tagsID3Frame(c.ver, "PRIV", c.flag, []byte("other\x00gone"))
		file := slices.Concat(tagsID3Tag(c.ver, 0, tagsID3Frame(c.ver, "TIT2", 0, []byte("\x00x")), keep, gone), tagsMP3Audio(t))
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = "y"
		out, err := tagsWrite(t, file, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, keep) || bytes.Contains(out, []byte("other\x00gone")) {
			t.Errorf("ID3v2.%d: kept frame lost or discarded frame kept", c.ver)
		}
	}
}

// tagsWriteID3Frame returns the data of the first frame id in the
// ID3v2 tag of file, with its flags undone.
func tagsWriteID3Frame(t *testing.T, file []byte, id string) ([]byte, uint16) {
	t.Helper()
	s := newState(bytes.NewReader(file), int64(len(file)), nil)
	s.lay = &layout{v1: -1}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	for _, f := range s.lay.id3.frames {
		if f.id == id {
			data, ok, err := s.frameData(s.lay.id3.ver, f.flags, file[5], f.raw)
			if err != nil || !ok {
				t.Fatalf("%s: %v %v", id, ok, err)
			}
			return data, f.flags
		}
	}
	t.Fatalf("no %s frame", id)
	return nil, 0
}

// TestTagsWriteUnsyncFrames keeps a frame of an ID3v2.4 tag that was
// unsynchronised as a whole: the new tag is not, so the frame is marked
// unsynchronised itself and reads back byte for byte.
func TestTagsWriteUnsyncFrames(t *testing.T) {
	data := []byte("owner\x00\xFF\x00\xFF\xE0z")
	stored := bytes.ReplaceAll(data, []byte{0xFF}, []byte{0xFF, 0})
	file := slices.Concat(tagsID3Tag(4, 0x80, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), tagsID3Frame(4, "PRIV", 0, stored)), tagsMP3Audio(t))
	if got, _ := tagsWriteID3Frame(t, file, "PRIV"); !bytes.Equal(got, data) {
		t.Fatalf("input PRIV %q", got)
	}
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Title = "y"
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[5]&0x80 != 0 {
		t.Fatal("new tag unsynchronised")
	}
	got, flags := tagsWriteID3Frame(t, out, "PRIV")
	if !bytes.Equal(got, data) || flags&0x0002 == 0 {
		t.Errorf("PRIV %q, flags %#x", got, flags)
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Title != "y" {
		t.Errorf("title %q", b.Title)
	}
}

// TestTagsWriteOverlap refuses a file whose tags overlap: here an APEv2
// tag inside the padding of an ID3v2 tag that runs to the end.
func TestTagsWriteOverlap(t *testing.T) {
	ape := tagsAPE([][3]string{{"Album", "A", ""}})
	body := slices.Concat(tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), make([]byte, 64), ape)
	n := len(body)
	file := append([]byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}, body...)
	tg := tagsMust(tagsRead(t, file, nil))
	if len(tg.Sources) != 2 {
		t.Fatalf("sources %v", tg.Sources)
	}
	tg.Title = "y"
	if _, err := tagsWrite(t, file, tg, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("%v", err)
	}
}

// TestTagsWriteStaleDates rewrites date frames of the other ID3v2
// version: TYER and TDAT in an ID3v2.4 tag become TDRC, and TDRC in an
// ID3v2.3 tag becomes TYER and TDAT, even when the date is unchanged.
func TestTagsWriteStaleDates(t *testing.T) {
	audio := tagsMP3Audio(t)
	v24 := slices.Concat(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")),
		tagsID3Frame(4, "TYER", 0, []byte("\x032019")), tagsID3Frame(4, "TDAT", 0, []byte("\x030504"))), audio)
	v23 := slices.Concat(tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00x")),
		tagsID3Frame(3, "TDRC", 0, []byte("\x002019-04-05"))), audio)
	// With the date also in the version's own frames, first, the
	// summary is unchanged and only the stale frames go.
	v24mixed := slices.Concat(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")),
		tagsID3Frame(4, "TDRC", 0, []byte("\x032019-04-05")), tagsID3Frame(4, "TYER", 0, []byte("\x032019"))), audio)
	v23mixed := slices.Concat(tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00x")),
		tagsID3Frame(3, "TYER", 0, []byte("\x002019")), tagsID3Frame(3, "TDRC", 0, []byte("\x002019"))), audio)
	for _, c := range []struct {
		name      string
		file      []byte
		date      string
		want, not []string
	}{
		{"v2.4", v24, "2019-04-05", []string{"TDRC"}, []string{"TYER", "TDAT"}},
		{"v2.3", v23, "2019-04-05", []string{"TYER", "TDAT"}, []string{"TDRC"}},
		{"v2.4 mixed", v24mixed, "2019-04-05", []string{"TDRC"}, []string{"TYER"}},
		{"v2.3 mixed", v23mixed, "2019", []string{"TYER"}, []string{"TDRC"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tg := tagsMust(tagsRead(t, c.file, nil))
			if tg.Date != c.date {
				t.Fatalf("date %q", tg.Date)
			}
			tg.Title = "y"
			out, err := tagsWrite(t, c.file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			keys := map[string]bool{}
			for _, f := range back.Fields {
				keys[f.Key] = true
			}
			for _, k := range c.want {
				if !keys[k] {
					t.Errorf("no %s: %v", k, back.Fields)
				}
			}
			for _, k := range c.not {
				if keys[k] {
					t.Errorf("%s kept: %v", k, back.Fields)
				}
			}
			if back.Date != c.date {
				t.Errorf("date %q", back.Date)
			}
		})
	}
}

// TestTagsWriteSlack rewrites a tag with more than 1 MiB to spare
// instead of keeping the space, and keeps a tag with less in place.
func TestTagsWriteSlack(t *testing.T) {
	audio := tagsMP3Audio(t)
	title := tagsID3Frame(4, "TIT2", 0, []byte("\x03x"))
	for _, c := range []struct {
		pad     int
		inPlace bool
	}{{maxSlack + 1000, false}, {maxSlack - 1000, true}} {
		body := append(slices.Clone(title), make([]byte, c.pad)...)
		n := len(body)
		file := slices.Concat([]byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}, body, audio)
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = "y"
		out, err := tagsWrite(t, file, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := 10 + len(title) + DefaultPadding + len(audio)
		if c.inPlace {
			want = len(file)
		}
		if len(out) != want {
			t.Errorf("padding %d: %d bytes, want %d", c.pad, len(out), want)
		}
	}
}

// TestTagsWriteOwnOddValues writes back, unchanged, raw values Write
// would refuse from the caller: odd Vorbis and APEv2 keys and a NUL in
// a value. A changed or added one is refused.
func TestTagsWriteOwnOddValues(t *testing.T) {
	ape := tagsAPE([][3]string{{"Title", "T", ""}, {"X", "short key", ""}, {"Ünï", "non-ASCII key", ""}})
	files := map[string][]byte{
		"flac": tagsWriteFLAC(t, tagsVorbisComments("TITLE=x", "ÄRTIST~=odd key", "NOTE=a\x00b", "=empty key")),
		"ape":  slices.Concat(tagsMP3Audio(t), ape),
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			tg := tagsMust(tagsRead(t, file, nil))
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			own := slices.DeleteFunc(slices.Clone(back.Fields), func(f Field) bool { return f.Source == SourceID3v24 })
			if !slices.Equal(own, tg.Fields) {
				t.Errorf("fields\n got  %q\n want %q", back.Fields, tg.Fields)
			}
			// Changed, the odd value is the caller's and refused.
			for i, f := range tg.Fields {
				if f.Key == "NOTE" || f.Key == "X" {
					tg.Fields[i].Value += " changed"
					if f.Key == "NOTE" {
						tg.Fields[i].Key = "NOTE~ü"
					}
				}
			}
			if _, err := tagsWrite(t, file, tg, nil); !errors.Is(err, ErrInvalid) {
				t.Errorf("changed odd value: %v", err)
			}
		})
	}
}

// TestTagsWriteUSLT keeps the lyrics' content descriptor and language.
func TestTagsWriteUSLT(t *testing.T) {
	uslt := tagsID3Frame(4, "USLT", 0, []byte("\x03engverse 1\x00la la"))
	file := slices.Concat(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), uslt), tagsMP3Audio(t))
	tg := tagsMust(tagsRead(t, file, nil))
	if v, ok := tg.Get("USLT:verse 1"); !ok || v != "la la" {
		t.Fatalf("read: %q %v", v, ok)
	}
	tg.Title = "y"
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, uslt) {
		t.Error("USLT frame changed")
	}
	if v, ok := tagsMust(tagsRead(t, out, nil)).Get("USLT:verse 1"); !ok || v != "la la" {
		t.Errorf("read back: %q %v", v, ok)
	}
}

// TestTagsWriteUSLTLanguages keeps the language of each of two lyrics
// frames with the same descriptor and text.
func TestTagsWriteUSLTLanguages(t *testing.T) {
	eng := tagsID3Frame(4, "USLT", 0, []byte("\x03engv\x00la la"))
	deu := tagsID3Frame(4, "USLT", 0, []byte("\x03deuv\x00la la"))
	file := slices.Concat(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), eng, deu), tagsMP3Audio(t))
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Title = "y"
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, eng) || !bytes.Contains(out, deu) {
		t.Error("USLT language changed")
	}
}

// TestTagsWriteSkippedPictures keeps the pictures of a file whose tags
// were read with SkipPictures, unless the caller set Pictures.
func TestTagsWriteSkippedPictures(t *testing.T) {
	cover := tagsFile(t, "cover.png")
	apic := tagsID3Frame(4, "APIC", 0, append([]byte("\x00image/png\x00\x03\x00"), cover...))
	files := map[string][]byte{
		"mp3":  slices.Concat(tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0, []byte("\x03x")), apic), tagsMP3Audio(t)),
		"flac": tagsFile(t, "t.flac"),
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			pics := tagsMust(tagsRead(t, file, nil)).Pictures
			if len(pics) == 0 {
				t.Fatal("no pictures")
			}
			tg := tagsMust(tagsRead(t, file, &Options{SkipPictures: true}))
			tg.Title = "y"
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := tagsMust(tagsRead(t, out, nil)); b.Title != "y" || !tagsWritePicsEqual(b.Pictures, pics) {
				t.Errorf("pictures lost: %d", len(b.Pictures))
			}
			// Pictures set: they replace the file's.
			tg.Pictures = []Picture{{Type: PictureBackCover, MIME: "image/png", Data: []byte("\x89PNG\r\n\x1a\nx")}}
			out, err = tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := tagsMust(tagsRead(t, out, nil)); !tagsWritePicsEqual(b.Pictures, tg.Pictures) {
				t.Errorf("pictures %d", len(b.Pictures))
			}
		})
	}
}

// TestTagsWriteID3v23Dates writes dates ID3v2.3 cannot hold whole.
func TestTagsWriteID3v23Dates(t *testing.T) {
	file := slices.Concat(tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00x"))), tagsMP3Audio(t))
	for _, c := range []struct {
		date, tyer, tdat, time, back string
	}{
		{"2019-04-05T10:30:00", "2019", "0504", "1030", "2019-04-05"},
		{"2019-04-05 25:00", "2019", "0504", "", "2019-04-05"},
		{"2019-04", "2019", "", "", "2019"},
		{"2019-13-05", "2019", "", "", "2019"},
		{"2019 or so", "2019", "", "", "2019"},
		{"spring", "spring", "", "", "spring"},
	} {
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Date, tg.Year = c.date, parseYear(c.date)
		out, err := tagsWrite(t, file, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		back := tagsMust(tagsRead(t, out, nil))
		for _, kv := range [][2]string{{"TYER", c.tyer}, {"TDAT", c.tdat}, {"TIME", c.time}} {
			if v, _ := back.Get(kv[0]); v != kv[1] {
				t.Errorf("%q: %s %q, want %q", c.date, kv[0], v, kv[1])
			}
		}
		if back.Date != c.back {
			t.Errorf("%q: read back %q", c.date, back.Date)
		}
		// Changing the date again leaves no stale TIME behind.
		back.Date, back.Year = "2001", 2001
		out, err = tagsWrite(t, out, back, nil)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := tagsMust(tagsRead(t, out, nil)).Get("TIME"); ok {
			t.Errorf("%q: stale TIME %q", c.date, v)
		}
	}
}

// TestTagsWriteAPEReadOnly keeps the read-only flag of APEv2 text items.
func TestTagsWriteAPEReadOnly(t *testing.T) {
	ape := tagsAPE([][3]string{{"Title", "T", ""}, {"Album", "A", ""}})
	ape[32+4] |= 1 // Title is read-only
	file := slices.Concat(tagsMP3Audio(t), ape)
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Title, tg.Album = "New", "New Album"
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newState(bytes.NewReader(out), int64(len(out)), nil)
	s.lay = &layout{v1: -1}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	flags := map[string]uint32{}
	for _, it := range s.lay.ape.items {
		flags[it.key] = it.flags
	}
	if flags["Title"] != 1 || flags["Album"] != 0 {
		t.Errorf("flags %v", flags)
	}
}

// TestTagsWriteFileUnchanged writes nothing, and leaves the modification
// time alone, when the tags are the same.
func TestTagsWriteFileUnchanged(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(name, tagsFile(t, "v24.mp3"), 0o600); err != nil {
		t.Fatal(err)
	}
	tg := tagsMust(ReadFile(name, nil))
	if err := WriteFile(name, tg, nil); err != nil { // canonical form
		t.Fatal(err)
	}
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	tg = tagsMust(ReadFile(name, nil))
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(name); !st.ModTime().Equal(old) {
		t.Errorf("modified at %v", st.ModTime())
	}
	tg.Title = "Changed"
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(name); st.ModTime().Equal(old) {
		t.Error("changed file kept its time")
	}
}
