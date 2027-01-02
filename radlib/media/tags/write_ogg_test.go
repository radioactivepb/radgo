package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// tagsWriteOggPage is a page as read, for comparing streams.
type tagsWriteOggPage struct {
	flags   byte
	granule int64
	serial  uint32
	seq     uint32
	segs    []byte
	data    []byte
}

// tagsWriteOggPages reads every page of an Ogg file strictly: a bad CRC,
// a gap or stray bytes fail the test.
func tagsWriteOggPages(t testing.TB, b []byte) []tagsWriteOggPage {
	t.Helper()
	pr := ogg.NewPageReader(bytes.NewReader(b))
	pr.Strict = true
	var out []tagsWriteOggPage
	for {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("page %d: %v", len(out), err)
		}
		out = append(out, tagsWriteOggPage{pg.Flags, pg.Granule, pg.Serial, pg.Sequence,
			slices.Clone(pg.Segments), slices.Clone(pg.Data)})
	}
	if pr.Skipped != 0 || pr.Pos() != int64(len(b)) {
		t.Fatalf("%d stray bytes", pr.Skipped)
	}
	return out
}

// tagsWriteOggAudio checks that the pages after the header pages of
// serial in b and in out carry the same audio (body, lacing, granule,
// flags), and that every stream's sequence numbers in out count up by
// one.
func tagsWriteOggAudio(t testing.TB, b, out []byte) {
	t.Helper()
	audio := func(b []byte) []tagsWriteOggPage {
		pages := tagsWriteOggPages(t, b)
		seq := map[uint32]uint32{}
		var a []tagsWriteOggPage
		for i, p := range pages {
			if n, ok := seq[p.serial]; ok && p.seq != n+1 {
				t.Errorf("page %d: sequence %d after %d", i, p.seq, n)
			}
			seq[p.serial] = p.seq
			// Skip the headers: pages up to the last one whose
			// granule position is 0 or -1 before any audio.
			if len(a) == 0 && p.granule <= 0 && p.flags&ogg.FlagEOS == 0 {
				continue
			}
			p.seq = 0
			a = append(a, p)
		}
		return a
	}
	x, y := audio(b), audio(out)
	if len(x) == 0 || len(x) != len(y) {
		t.Fatalf("%d audio pages, want %d", len(y), len(x))
	}
	for i := range x {
		if x[i].flags != y[i].flags || x[i].granule != y[i].granule || x[i].serial != y[i].serial ||
			!bytes.Equal(x[i].segs, y[i].segs) || !bytes.Equal(x[i].data, y[i].data) {
			t.Fatalf("audio page %d changed", i)
		}
	}
}

// tagsWriteOggFile builds an Ogg stream of serial 77: the given header
// packets, each starting a page, then audio pages.
func tagsWriteOggFile(t testing.TB, headers [][]byte, audio int) []byte {
	t.Helper()
	var buf bytes.Buffer
	seq := uint32(0)
	for i, h := range headers {
		flags := byte(0)
		if i == 0 {
			flags = ogg.FlagBOS
		}
		b, err := oggPaginate([][]byte{h}, 77, seq, 0)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			pg, _ := ogg.NewPageReader(bytes.NewReader(b)).ReadPage()
			pg.Flags = flags
			var one bytes.Buffer
			if err := ogg.NewPageWriter(&one).WritePage(pg); err != nil {
				t.Fatal(err)
			}
			b = one.Bytes()
		}
		buf.Write(b)
		seq += uint32(len(tagsWriteOggPages(t, b)))
	}
	pw := ogg.NewPageWriter(&buf)
	for i := range audio {
		pg := &ogg.Page{Serial: 77, Sequence: seq, Granule: int64(960 * (i + 1)), Segments: []byte{3, 3}, Data: []byte{0xF8, byte(i), 0xFE, 0xF8, 0xFF, byte(i)}}
		if i == audio-1 {
			pg.Flags = ogg.FlagEOS
		}
		if err := pw.WritePage(pg); err != nil {
			t.Fatal(err)
		}
		seq++
	}
	return buf.Bytes()
}

var tagsWriteOpusHead = []byte("OpusHead\x01\x01\x38\x01\x80\xbb\x00\x00\x00\x00\x00")

// tagsWriteOpus is an Opus file whose OpusTags has pad bytes of
// padding.
func tagsWriteOpus(t testing.TB, pad int, kv ...string) []byte {
	tags := append([]byte("OpusTags"), tagsVorbisComments(kv...)...)
	tags = append(tags, make([]byte, pad)...)
	return tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead, tags}, 20)
}

// TestTagsWriteOggRoundTrip changes every summary field of the FFmpeg
// Ogg files and reads them back.
func TestTagsWriteOggRoundTrip(t *testing.T) {
	cover := tagsFile(t, "cover.png")
	for _, name := range []string{"t.ogg", "t.oga", "t.opus"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			tg := tagsMust(tagsRead(t, file, nil))
			tg.Title = "Ünïcode ☃ title"
			tg.Artist = ""
			tg.Album = "New Album"
			tg.Date, tg.Year = "2021-12-31", 2021
			tg.Track, tg.TrackTotal = 5, 0
			tg.ReplayGain = ReplayGain{TrackGain: 1.25, HasTrack: true, TrackPeak: 0.5}
			big := bytes.Repeat(cover, 2000) // spans several pages
			tg.Pictures = []Picture{
				{Type: PictureBackCover, MIME: "image/png", Description: "back ☃", Data: cover},
				{Type: PictureFrontCover, MIME: "image/png", Description: "front", Data: big},
			}
			tg.Fields = append(tg.Fields, Field{Key: "CUSTOM", Value: "custom value"})
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			want := *tg
			if name == "t.opus" {
				want.ReplayGain.TrackPeak = 0 // Opus has no peaks (#573)
			}
			tagsWriteCheck(t, back, &want)
			if !tagsWritePicsEqual(back.Pictures, tg.Pictures) {
				t.Errorf("%d pictures", len(back.Pictures))
			}
			if v, _ := back.Get("CUSTOM"); v != "custom value" {
				t.Errorf("custom %q", v)
			}
			if back.Duration != tagsMust(tagsRead(t, file, nil)).Duration || back.Duration == 0 {
				t.Errorf("duration %v", back.Duration)
			}
			tagsWriteOggAudio(t, file, out)
			again, err := tagsWrite(t, out, back, nil)
			if err != nil || !bytes.Equal(again, out) {
				t.Errorf("second write differs: %v", err)
			}
			// And back to small tags: fewer pages again.
			back.Pictures = nil
			small, err := tagsWrite(t, out, back, &WriteOptions{Padding: -1})
			if err != nil {
				t.Fatal(err)
			}
			// Opus and FLAC keep the space as padding (under 1 MiB);
			// Vorbis has none.
			if name == "t.ogg" && len(small) >= len(file)+100 || name != "t.ogg" && len(small) != len(out) {
				t.Errorf("%d bytes after removing pictures, was %d", len(small), len(out))
			}
			tagsWriteOggAudio(t, file, small)
			if b := tagsMust(tagsRead(t, small, nil)); len(b.Pictures) != 0 || b.Title != tg.Title {
				t.Errorf("%+v", b)
			}
		})
	}
}

// TestTagsWriteOggKeeps checks the vendor string, the Vorbis setup
// header and other FLAC blocks are kept, and kept pictures stay.
func TestTagsWriteOggKeeps(t *testing.T) {
	for _, name := range []string{"t.ogg", "t.oga", "t.opus"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			lay := func(b []byte) *oggLayout {
				s := newState(bytes.NewReader(b), int64(len(b)), &Options{SkipPictures: true})
				s.lay = &layout{v1: -1}
				if err := s.run(); err != nil {
					t.Fatal(err)
				}
				return s.lay.ogg
			}
			tg := tagsMust(tagsRead(t, file, &Options{SkipPictures: true}))
			tg.Title = "kept"
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			a, b := lay(file), lay(out)
			// The same header packets, but for the comments and FLAC
			// padding.
			kinds := func(l *oggLayout) []byte {
				var k []byte
				for _, p := range l.packets {
					if l.codec != "flac" || len(k) == 0 || p[0]&0x7F != 1 {
						k = append(k, p[0]&0x7F)
					}
				}
				return k
			}
			if a.codec != b.codec || !bytes.Equal(kinds(a), kinds(b)) {
				t.Errorf("header packets %v, was %v", kinds(b), kinds(a))
			}
			if !bytes.Equal(a.packets[0], b.packets[0]) && a.codec != "flac" {
				t.Error("identification header changed")
			}
			if a.codec == "vorbis" && !bytes.Equal(a.packets[2], b.packets[2]) {
				t.Error("setup header changed")
			}
			if a.codec == "flac" {
				n := int(binary.BigEndian.Uint16(b.packets[0][7:]))
				if n != 0 && n != len(b.packets)-1 {
					t.Errorf("header count %d, %d packets", n, len(b.packets))
				}
			}
			ra, rb := newState(bytes.NewReader(file), int64(len(file)), nil), newState(bytes.NewReader(out), int64(len(out)), nil)
			ra.lay, rb.lay = &layout{v1: -1}, &layout{v1: -1}
			_, _ = ra.run(), rb.run()
			if ra.lay.vendor != rb.lay.vendor || ra.lay.vendor == "" {
				t.Errorf("vendor %q, was %q", rb.lay.vendor, ra.lay.vendor)
			}
			orig, back := tagsMust(tagsRead(t, file, nil)), tagsMust(tagsRead(t, out, nil))
			if back.Title != "kept" || !tagsWritePicsEqual(orig.Pictures, back.Pictures) {
				t.Errorf("title %q, %d pictures", back.Title, len(back.Pictures))
			}
			tagsWriteOggAudio(t, file, out)
		})
	}
}

// TestTagsWriteOggOpusPadding writes in place into OpusTags padding,
// and re-pages with renumbered audio pages when the tags outgrow it.
func TestTagsWriteOggOpusPadding(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.opus")
	orig := tagsWriteOpus(t, 600, "TITLE=x", "ARTIST=y")
	if err := os.WriteFile(name, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	st0, _ := os.Stat(name)
	tg := tagsMust(ReadFile(name, nil))
	tg.Title = "A longer title that still fits"
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(name)
	if !os.SameFile(st0, st1) || st1.Size() != st0.Size() {
		t.Errorf("not in place: %d -> %d bytes", st0.Size(), st1.Size())
	}
	b1, _ := os.ReadFile(name)
	tagsWriteOggAudio(t, orig, b1)
	if tagsMust(ReadFile(name, nil)).Title != tg.Title {
		t.Error("title not written")
	}

	// A picture over the padding and over a page: the header grows by
	// pages and the audio pages are renumbered.
	tg.Pictures = []Picture{{Type: PictureFrontCover, MIME: "image/png", Data: bytes.Repeat([]byte{9}, 200000)}}
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	b2, _ := os.ReadFile(name)
	if n, m := len(tagsWriteOggPages(t, b2)), len(tagsWriteOggPages(t, orig)); n <= m {
		t.Errorf("%d pages, was %d", n, m)
	}
	tagsWriteOggAudio(t, orig, b2)

	// Removing it again: the padding is reused only up to 1 MiB of
	// slack, so this stays in place.
	st2, _ := os.Stat(name)
	tg.Pictures = nil
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	st3, _ := os.Stat(name)
	if !os.SameFile(st2, st3) || st2.Size() != st3.Size() {
		t.Error("not in place after removing the picture")
	}
	b3, _ := os.ReadFile(name)
	tagsWriteOggAudio(t, orig, b3)
	if b := tagsMust(ReadFile(name, nil)); len(b.Pictures) != 0 || b.Title != tg.Title {
		t.Errorf("%+v", b)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("%d files in the folder", len(ents))
	}
}

// TestTagsWriteOggUnsupported refuses streams whose header pages carry
// other data, and Ogg files Read cannot use.
func TestTagsWriteOggUnsupported(t *testing.T) {
	tags := append([]byte("OpusTags"), tagsVorbisComments("TITLE=x")...)
	audio := []byte{0xF8, 0xFF, 0xFE}
	// Comment header and audio on one page.
	shared := tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead}, 0)
	b, err := oggPaginate([][]byte{tags, audio}, 77, 1, ogg.FlagEOS)
	if err != nil {
		t.Fatal(err)
	}
	shared = append(shared, b...)
	if _, err := tagsWrite(t, shared, &Tags{Title: "y"}, nil); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("shared page: %v", err)
	}
	// A page of another stream between the header pages.
	big := append([]byte("OpusTags"), tagsVorbisComments("TITLE=x", "X="+string(bytes.Repeat([]byte{'a'}, 70000)))...)
	file := tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead, big}, 2)
	pages := tagsWriteOggPages(t, file)
	var other bytes.Buffer
	if err := ogg.NewPageWriter(&other).WritePage(&ogg.Page{Serial: 5, Flags: ogg.FlagBOS, Segments: []byte{1}, Data: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	cut := 27 + len(pages[0].segs) + len(pages[0].data) + 27 + len(pages[1].segs) + len(pages[1].data)
	mixed := slices.Concat(file[:cut], other.Bytes(), file[cut:])
	if _, err := tagsRead(t, mixed, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tagsWrite(t, mixed, &Tags{Title: "y"}, nil); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("interleaved: %v", err)
	}
	// No comment header at all.
	if _, err := tagsWrite(t, tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead}, 2), &Tags{Title: "y"}, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("no comments: %v", err)
	}
}

// TestTagsWriteOggOtherStreams renumbers only the tagged stream when the
// header grows, and copies another stream's pages as they are.
func TestTagsWriteOggOtherStreams(t *testing.T) {
	file := tagsWriteOpus(t, 0, "TITLE=x")
	pages := tagsWriteOggPages(t, file)
	cut := 0
	for _, p := range pages[:3] {
		cut += 27 + len(p.segs) + len(p.data)
	}
	var other bytes.Buffer
	pw := ogg.NewPageWriter(&other)
	for i := range 3 {
		pg := &ogg.Page{Serial: 5, Sequence: uint32(i), Granule: int64(i), Segments: []byte{2}, Data: []byte{'o', byte(i)}}
		if i == 0 {
			pg.Flags = ogg.FlagBOS
		}
		if err := pw.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
	mixed := slices.Concat(file[:cut], other.Bytes(), []byte("junk"), file[cut:])
	tg := tagsMust(tagsRead(t, mixed, nil))
	tg.Comment = string(bytes.Repeat([]byte{'c'}, 100000))
	out, err := tagsWrite(t, mixed, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, slices.Concat(other.Bytes(), []byte("junk"))) {
		t.Error("other stream changed")
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Comment != tg.Comment {
		t.Error("comment not written")
	}
	// Strip the junk to check pages strictly.
	i := bytes.Index(out, []byte("junk"))
	tagsWriteOggAudio(t, slices.Concat(mixed[:bytes.Index(mixed, []byte("junk"))], mixed[bytes.Index(mixed, []byte("junk"))+4:]),
		slices.Concat(out[:i], out[i+4:]))
}

// FuzzWriteOgg writes tags to arbitrary Ogg files: Write must not
// panic, and what it writes must read back with the new tags and the
// same duration.
func FuzzWriteOgg(f *testing.F) {
	for _, name := range []string{"t.ogg", "t.oga", "t.opus"} {
		b, _ := os.ReadFile(filepath.Join("testdata", name))
		f.Add(b, 0, false)
	}
	f.Add(tagsWriteOpus(f, 300, "TITLE=x"), 100, true)
	f.Add(tagsWriteOpus(f, 0, "TITLE=x", "METADATA_BLOCK_PICTURE=AAAAAw=="), 3000, false)
	f.Add(tagsSkeleton(f, "x", 0), 16000, false)
	f.Fuzz(func(t *testing.T, b []byte, grow int, keep bool) {
		lim := &Options{MaxBytes: 1 << 20, MaxFields: 64, MaxPictures: 4}
		tg, err := tagsRead(t, b, lim)
		if err != nil || tg.Format != FormatOgg {
			return
		}
		tg.Title = "Changed" + string(bytes.Repeat([]byte{'x'}, grow&0x3FFF))
		out, err := tagsWrite(t, b, tg, &WriteOptions{Limits: lim, KeepPictures: keep, Padding: grow % 5000})
		if err != nil {
			return
		}
		back, err := tagsRead(t, out, nil)
		if err != nil {
			t.Fatalf("written file unreadable: %v", err)
		}
		if back.Title != tg.Title || back.Duration != tg.Duration {
			t.Fatalf("title %q duration %v, want %v", back.Title, back.Duration, tg.Duration)
		}
	})
}
