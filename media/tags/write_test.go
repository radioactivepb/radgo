package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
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
	if os.SameFile(st1, st2) || st2.Mode().Perm() != 0o600 {
		t.Errorf("not replaced, or mode %v", st2.Mode())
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
	for _, name := range []string{"t.ogg", "t.opus", "t.m4a", "t.mka"} {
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
		tgt, _ := target(&want)
		back, err := tagsRead(t, out, nil)
		if err != nil {
			t.Fatalf("written file unreadable: %v", err)
		}
		if back.Format == FormatMP3 || back.Format == FormatFLAC || back.Format == "" {
			tagsWriteCheck(t, back, tgt)
			if !keep && !tagsWritePicsEqual(back.Pictures, want.Pictures) {
				t.Fatalf("pictures %+v", back.Pictures)
			}
		}
	})
}
