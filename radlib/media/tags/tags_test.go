package tags

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

func tagsRead(t testing.TB, b []byte, opt *Options) (*Tags, error) {
	t.Helper()
	return Read(bytes.NewReader(b), int64(len(b)), opt)
}

func tagsFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTagsFFmpeg checks the files testdata/gen.sh writes with FFmpeg
// against the values it set (ffprobe.txt shows FFmpeg reads them back
// the same way). Durations are the real 1 s of audio, which FFmpeg's
// gapless reader also reports; ffprobe's container estimate for MP3
// without a LAME header (v24.mp3) is 1.045 s, as is ours.
func TestTagsFFmpeg(t *testing.T) {
	for _, c := range []struct {
		file, format string
		sources      []string
		duration     time.Duration
		pics         int
		rg           bool
	}{
		{"v23.mp3", FormatMP3, []string{SourceID3v23, SourceID3v1}, time.Second, 1, true},
		{"v24.mp3", FormatMP3, []string{SourceID3v24}, 1045 * time.Millisecond, 0, true},
		{"t.flac", FormatFLAC, []string{SourceVorbis}, time.Second, 1, true},
		{"t.ogg", FormatOgg, []string{SourceVorbis}, time.Second, 0, true},
		{"t.oga", FormatOgg, []string{SourceVorbis}, time.Second, 0, true},
		{"t.opus", FormatOgg, []string{SourceVorbis}, time.Second, 0, true},
		{"t.m4a", FormatMP4, []string{SourceMP4}, time.Second, 1, false},
		{"t.mka", FormatMatroska, []string{SourceMatroska}, 1008 * time.Millisecond, 1, true},
	} {
		t.Run(c.file, func(t *testing.T) {
			tg, err := ReadFile(filepath.Join("testdata", c.file), nil)
			if err != nil {
				t.Fatal(err)
			}
			if tg.Format != c.format || strings.Join(tg.Sources, ",") != strings.Join(c.sources, ",") {
				t.Errorf("format %q sources %v", tg.Format, tg.Sources)
			}
			want := Tags{Title: "Tïtle", Artist: "Artist", Album: "Album", AlbumArtist: "AlbumArtist",
				Composer: "Composer", Genre: "Rock", Comment: "Hello", Date: "2019-04-05", Year: 2019,
				Track: 3, TrackTotal: 12, Disc: 1, DiscTotal: 2}
			got := *tg
			got.Format, got.Sources, got.Fields, got.Pictures, got.Duration, got.ReplayGain = "", nil, nil, nil, 0, ReplayGain{}
			if !tagsEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
			if d := tg.Duration - c.duration; d < -time.Millisecond || d > time.Millisecond {
				t.Errorf("duration %v, want %v", tg.Duration, c.duration)
			}
			if c.rg && (!tg.ReplayGain.HasTrack || tg.ReplayGain.TrackGain != -6.5 || tg.ReplayGain.HasAlbum) {
				t.Errorf("replaygain %+v", tg.ReplayGain)
			}
			cover := tagsFile(t, "cover.png")
			if len(tg.Pictures) != c.pics {
				t.Fatalf("%d pictures", len(tg.Pictures))
			}
			if c.pics > 0 {
				p := tg.Cover()
				if p.Type != PictureFrontCover || p.MIME != "image/png" || !bytes.Equal(p.Data, cover) {
					t.Errorf("cover %v %q %d bytes", p.Type, p.MIME, len(p.Data))
				}
			}
			if len(tg.Fields) == 0 {
				t.Error("no raw fields")
			}
			// Without pictures.
			tg2, err := ReadFile(filepath.Join("testdata", c.file), &Options{SkipPictures: true})
			if err != nil || len(tg2.Pictures) != 0 || tg2.Title != tg.Title {
				t.Errorf("SkipPictures: %v, %d pictures", err, len(tg2.Pictures))
			}
		})
	}
}

func tagsEqual(a, b Tags) bool {
	return a.Title == b.Title && a.Artist == b.Artist && a.Album == b.Album && a.AlbumArtist == b.AlbumArtist &&
		a.Composer == b.Composer && a.Genre == b.Genre && a.Comment == b.Comment && a.Date == b.Date &&
		a.Year == b.Year && a.Track == b.Track && a.TrackTotal == b.TrackTotal && a.Disc == b.Disc &&
		a.DiscTotal == b.DiscTotal
}

// tagsMP3Audio returns the MP3 frames of v24.mp3 without its ID3v2 tag.
func tagsMP3Audio(t testing.TB) []byte {
	b := tagsFile(t, "v24.mp3")
	return b[10+syncsafe(b[6:10]):]
}

// tagsAPE builds an APEv2 tag with a header and footer.
func tagsAPE(items [][3]string) []byte {
	var body bytes.Buffer
	for _, it := range items {
		var flags uint32
		if it[2] == "bin" {
			flags = 1 << 1
		}
		binary.Write(&body, binary.LittleEndian, uint32(len(it[1])))
		binary.Write(&body, binary.LittleEndian, flags)
		body.WriteString(it[0] + "\x00" + it[1])
	}
	hf := func(header bool) []byte {
		var b bytes.Buffer
		b.WriteString("APETAGEX")
		binary.Write(&b, binary.LittleEndian, uint32(2000))
		binary.Write(&b, binary.LittleEndian, uint32(body.Len()+32))
		binary.Write(&b, binary.LittleEndian, uint32(len(items)))
		flags := uint32(1 << 31)
		if header {
			flags |= 1 << 29
		}
		binary.Write(&b, binary.LittleEndian, flags)
		b.Write(make([]byte, 8))
		return b.Bytes()
	}
	return append(append(hf(true), body.Bytes()...), hf(false)...)
}

func tagsID3v1(title string, track byte, genre byte) []byte {
	b := make([]byte, 128)
	copy(b, "TAG")
	copy(b[3:], title)
	copy(b[33:], "V1 Artist")
	copy(b[93:], "1999")
	b[126] = track
	b[127] = genre
	return b
}

func TestTagsAPEv2(t *testing.T) {
	audio := tagsMP3Audio(t)
	cover := tagsFile(t, "cover.png")
	ape := tagsAPE([][3]string{
		{"Title", "APE Title", ""},
		{"Album", "APE Album", ""},
		{"Artist", "One\x00Two", ""},
		{"Track", "7/9", ""},
		{"REPLAYGAIN_ALBUM_GAIN", "+1.25 dB", ""},
		{"REPLAYGAIN_ALBUM_PEAK", "0.5", ""},
		{"Cover Art (Front)", "front.png\x00" + string(cover), "bin"},
	})
	lyrics := []byte("LYRICSBEGININD00002110" + "000022LYRICS200")
	file := append(append(append(append([]byte{}, audio...), ape...), lyrics...), tagsID3v1("V1 Title", 4, 17)...)
	tg, err := tagsRead(t, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tg.Sources, ",") != "apev2,id3v1" || tg.Format != FormatMP3 {
		t.Errorf("sources %v format %q", tg.Sources, tg.Format)
	}
	if tg.Title != "APE Title" || tg.Album != "APE Album" || tg.Artist != "One; Two" || tg.Track != 7 ||
		tg.TrackTotal != 9 || tg.Genre != "Rock" || tg.Year != 1999 {
		t.Errorf("%+v", tg)
	}
	if rg := tg.ReplayGain; !rg.HasAlbum || rg.AlbumGain != 1.25 || rg.AlbumPeak != 0.5 || rg.HasTrack {
		t.Errorf("replaygain %+v", rg)
	}
	if c := tg.Cover(); c == nil || c.Type != PictureFrontCover || c.MIME != "image/png" || c.Description != "front.png" ||
		!bytes.Equal(c.Data, cover) {
		t.Errorf("cover %+v", c)
	}
	// The duration covers the audio only, not the tags at the end.
	if d := tg.Duration - 1045*time.Millisecond; d < -2*time.Millisecond || d > 2*time.Millisecond {
		t.Errorf("duration %v", tg.Duration)
	}
	// ID3v1 alone, and APEv2 alone in a file with no other known header.
	tg, err = tagsRead(t, append(bytes.Repeat([]byte{1}, 100), tagsID3v1("Only", 0, 255)...), nil)
	if err != nil || tg.Title != "Only" || tg.Format != "" || tg.Genre != "" || tg.Track != 0 {
		t.Errorf("ID3v1 only: %v %+v", err, tg)
	}
	tg, err = tagsRead(t, append([]byte("MAC \x96\x0f"), ape...), nil)
	if err != nil || tg.Title != "APE Title" {
		t.Errorf("APE only: %v %+v", err, tg)
	}
}

// tagsID3Frame builds an ID3v2.3 or 2.4 frame.
func tagsID3Frame(ver byte, id string, flags uint16, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	n := uint32(len(data))
	if ver == 4 {
		n = n&0x7f | (n>>7&0x7f)<<8 | (n>>14&0x7f)<<16 | (n>>21&0x7f)<<24
	}
	binary.Write(&b, binary.BigEndian, n)
	binary.Write(&b, binary.BigEndian, flags)
	b.Write(data)
	return b.Bytes()
}

func tagsID3Tag(ver, flags byte, frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	body = append(body, make([]byte, 16)...) // padding
	n := len(body)
	return append([]byte{'I', 'D', '3', ver, 0, flags, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}, body...)
}

func tagsUTF16(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

func TestTagsID3v24Frames(t *testing.T) {
	audio := tagsMP3Audio(t)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write([]byte("\x03Compressed Album"))
	zw.Close()
	comp := append([]byte{0, 0, 0, 17}, z.Bytes()...) // data length indicator
	// Unsynchronised data: 0xFF 0x00 0xE0 stands for 0xFF 0xE0.
	pic := append([]byte("\x00image/jpeg\x00\x04back\x00"), 0xFF, 0x00, 0xD8, 0xFF, 0x00, 0xE0)
	tag := tagsID3Tag(4, 0,
		tagsID3Frame(4, "TIT2", 0, append([]byte{1}, tagsUTF16("Ünïcode")...)),
		tagsID3Frame(4, "TPE1", 0, []byte("\x03A\x00B\x00")),
		tagsID3Frame(4, "TALB", 0x0009, comp),
		tagsID3Frame(4, "TCON", 0, []byte("\x00(17)(RX)")),
		tagsID3Frame(4, "TXXX", 0, []byte("\x00REPLAYGAIN_TRACK_PEAK\x000.98")),
		tagsID3Frame(4, "COMM", 0, []byte("\x00engiTunNORM\x00 000")),
		tagsID3Frame(4, "COMM", 0, []byte("\x00eng\x00real comment")),
		tagsID3Frame(4, "TRCK", 0x0040, []byte("\x01\x0012")), // grouping byte 1 first; read as the encoding it would make the text UTF-16
		tagsID3Frame(4, "XYZW", 0x0004, []byte("\x01secret")), // encrypted: skipped
		tagsID3Frame(4, "APIC", 0x0002, pic),
	)
	tg, err := tagsRead(t, append(tag, audio...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "Ünïcode" || tg.Artist != "A; B" || tg.Album != "Compressed Album" || tg.Genre != "Rock; Remix" ||
		tg.Comment != "real comment" || tg.Track != 12 || tg.ReplayGain.TrackPeak != 0.98 {
		t.Errorf("%+v", tg)
	}
	if v, ok := tg.Get("comm:itunnorm"); !ok || v != " 000" {
		t.Errorf("Get COMM:iTunNORM = %q %v", v, ok)
	}
	if len(tg.Pictures) != 1 || tg.Pictures[0].Type != PictureBackCover || !bytes.Equal(tg.Pictures[0].Data, []byte{0xFF, 0xD8, 0xFF, 0xE0}) {
		t.Errorf("pictures %+v", tg.Pictures)
	}
	if tg.Cover() != &tg.Pictures[0] {
		t.Error("Cover does not fall back to the first picture")
	}
	if d := tg.Duration - 1045*time.Millisecond; d < -2*time.Millisecond || d > 2*time.Millisecond {
		t.Errorf("duration %v", tg.Duration)
	}

	// iTunes-style ID3v2.4 with plain (not syncsafe) frame sizes.
	big := "\x00" + strings.Repeat("x", 200)
	plain := func(id, data string) []byte {
		b := []byte(id)
		b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
		return append(append(b, 0, 0), data...)
	}
	tag = tagsID3Tag(4, 0, plain("TIT2", big), plain("TPE1", "\x00After"))
	tg, err = tagsRead(t, append(tag, audio...), nil)
	if err != nil || tg.Title != big[1:] || tg.Artist != "After" {
		t.Errorf("plain sizes: %v %q %q", err, tg.Title, tg.Artist)
	}
}

func TestTagsID3v23Unsync(t *testing.T) {
	// A whole-tag unsynchronised ID3v2.3 tag with an extended header.
	frames := tagsID3Frame(3, "TIT2", 0, []byte("\x00\xFFtitle"))
	frames = append([]byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}, frames...)
	body := bytes.ReplaceAll(frames, []byte{0xFF}, []byte{0xFF, 0})
	tag := tagsID3Tag(3, 0xC0, body)
	tg, err := tagsRead(t, append(tag, tagsMP3Audio(t)...), nil)
	if err != nil || tg.Title != "ÿtitle" || tg.Sources[0] != SourceID3v23 {
		t.Errorf("%v %+v", err, tg)
	}
}

func TestTagsID3v22(t *testing.T) {
	frame := func(id string, data []byte) []byte {
		n := len(data)
		return append([]byte{id[0], id[1], id[2], byte(n >> 16), byte(n >> 8), byte(n)}, data...)
	}
	cover := tagsFile(t, "cover.png")
	tag := tagsID3Tag(2, 0,
		frame("TT2", append([]byte{1}, tagsUTF16("Old")...)),
		frame("TCO", []byte("\x00(17)Rock & Roll")),
		frame("TYE", []byte("\x001987")),
		frame("PIC", append([]byte("\x00PNG\x03\x00"), cover...)),
	)
	tg, err := tagsRead(t, append(tag, tagsMP3Audio(t)...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "Old" || tg.Genre != "Rock & Roll" || tg.Year != 1987 || tg.Sources[0] != SourceID3v22 {
		t.Errorf("%+v", tg)
	}
	if c := tg.Cover(); c == nil || c.MIME != "image/png" || !bytes.Equal(c.Data, cover) {
		t.Errorf("cover %+v", c)
	}
}

func TestTagsID3BeforeFLAC(t *testing.T) {
	tag := tagsID3Tag(4, 0,
		tagsID3Frame(4, "TIT2", 0, []byte("\x00ID3 title")),
		tagsID3Frame(4, "TCOM", 0, []byte("\x00ID3 composer")))
	flac := tagsFile(t, "t.flac")
	// Vorbis comments win; ID3v2 fills what they lack.
	tg, err := tagsRead(t, append(tag, flac...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Format != FormatFLAC || strings.Join(tg.Sources, ",") != "vorbis,id3v2.4" || tg.Title != "Tïtle" ||
		tg.Duration != time.Second {
		t.Errorf("%+v", tg)
	}
	if v, _ := tg.Get("TCOM"); v != "ID3 composer" {
		t.Errorf("TCOM %q", v)
	}
}

// tagsOggPages splits packets into Ogg pages of one stream.
func tagsOggPages(t testing.TB, packets [][]byte, granule int64) []byte {
	var buf bytes.Buffer
	pw := ogg.NewPageWriter(&buf)
	seq := uint32(0)
	for i, p := range packets {
		continued := false
		for first := true; first || len(p) > 0; first = false {
			var segs []uint8
			var data []byte
			for len(segs) < 255 {
				n := min(len(p), 255)
				segs = append(segs, uint8(n))
				data = append(data, p[:n]...)
				p = p[n:]
				if n < 255 {
					break
				}
			}
			pg := &ogg.Page{Serial: 77, Sequence: seq, Segments: segs, Data: data, Granule: -1}
			if seq == 0 {
				pg.Flags |= ogg.FlagBOS
			}
			if continued {
				pg.Flags |= ogg.FlagContinued
			}
			if segs[len(segs)-1] < 255 {
				pg.Granule = 0
				if i == len(packets)-1 {
					pg.Granule = granule
					pg.Flags |= ogg.FlagEOS
				}
			}
			if err := pw.WritePage(pg); err != nil {
				t.Fatal(err)
			}
			seq++
			continued = true
			if segs[len(segs)-1] < 255 && len(p) == 0 {
				break
			}
		}
	}
	return buf.Bytes()
}

func tagsFLACPicture(typ uint32, mime, desc string, w, h uint32, data []byte) []byte {
	var b []byte
	b = binary.BigEndian.AppendUint32(b, typ)
	b = binary.BigEndian.AppendUint32(b, uint32(len(mime)))
	b = append(b, mime...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(desc)))
	b = append(b, desc...)
	for _, v := range []uint32{w, h, 24, 0, uint32(len(data))} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return append(b, data...)
}

func tagsVorbisComments(kv ...string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 4)
	b = append(b, "test"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(kv)))
	for _, s := range kv {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	return b
}

func tagsOpusFile(t testing.TB, kv ...string) []byte {
	head := []byte("OpusHead\x01\x01\x38\x01\x80\xbb\x00\x00\x00\x00\x00")
	comments := append([]byte("OpusTags"), tagsVorbisComments(kv...)...)
	audio := []byte{0xF8, 0xFF, 0xFE}
	return tagsOggPages(t, [][]byte{head, comments, audio}, 2*48000+312)
}

func TestTagsOpusPicture(t *testing.T) {
	// A picture big enough to span several pages.
	img := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 100000)...)
	pic := base64.StdEncoding.EncodeToString(tagsFLACPicture(3, "", "front", 640, 480, img))
	file := tagsOpusFile(t, "TITLE=Opus", "R128_TRACK_GAIN=-1280", "R128_ALBUM_GAIN=256",
		"REPLAYGAIN_ALBUM_GAIN=-3 dB", "METADATA_BLOCK_PICTURE="+pic,
		"COVERART="+base64.StdEncoding.EncodeToString([]byte{0xFF, 0xD8, 0xFF, 0xE0}), "COVERARTMIME=image/jpeg")
	tg, err := tagsRead(t, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Title != "Opus" || tg.Duration != 2*time.Second {
		t.Errorf("%+v", tg)
	}
	// R128 gain -5 dB relative to -23 LUFS is 0 dB of ReplayGain;
	// REPLAYGAIN_ALBUM_GAIN wins over R128_ALBUM_GAIN.
	if rg := tg.ReplayGain; !rg.HasTrack || rg.TrackGain != 0 || !rg.HasAlbum || rg.AlbumGain != -3 {
		t.Errorf("replaygain %+v", rg)
	}
	if len(tg.Pictures) != 2 {
		t.Fatalf("%d pictures", len(tg.Pictures))
	}
	p := tg.Pictures[0]
	if p.Type != PictureFrontCover || p.MIME != "image/png" || p.Width != 640 || p.Height != 480 ||
		p.Description != "front" || !bytes.Equal(p.Data, img) {
		t.Errorf("picture %v %q %dx%d %q", p.Type, p.MIME, p.Width, p.Height, p.Description)
	}
	if p := tg.Pictures[1]; p.MIME != "image/jpeg" || len(p.Data) != 4 {
		t.Errorf("COVERART %+v", p)
	}
	if _, ok := tg.Get("METADATA_BLOCK_PICTURE"); ok {
		t.Error("picture data in Fields")
	}
}

func TestTagsMP4Freeform(t *testing.T) {
	box := func(typ string, kids ...[]byte) []byte {
		body := bytes.Join(kids, nil)
		return append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), append([]byte(typ), body...)...)
	}
	data := func(typ uint32, v []byte) []byte {
		return box("data", binary.BigEndian.AppendUint32(nil, typ), []byte{0, 0, 0, 0}, v)
	}
	full := func(b []byte) []byte { return append([]byte{0, 0, 0, 0}, b...) }
	ilst := box("ilst",
		box("----", box("mean", full([]byte("com.apple.iTunes"))), box("name", full([]byte("replaygain_track_gain"))),
			data(1, []byte("-2.00 dB"))),
		box("gnre", data(0, []byte{0, 18})),
		box("tmpo", data(21, []byte{0, 120})),
		box("\xa9nam", data(2, []byte{0, 'H', 0, 'i'})),
	)
	// QuickTime-style meta without version and flags.
	moov := box("moov", box("udta", box("meta", box("hdlr", make([]byte, 25)), ilst)))
	file := append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), moov...)
	tg, err := tagsRead(t, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tg.Genre != "Rock" || tg.Title != "Hi" || !tg.ReplayGain.HasTrack || tg.ReplayGain.TrackGain != -2 {
		t.Errorf("%+v", tg)
	}
	if v, ok := tg.Get("tmpo"); !ok || v != "120" {
		t.Errorf("tmpo %q", v)
	}
	if _, ok := tg.Get("----:com.apple.iTunes:replaygain_track_gain"); !ok {
		t.Errorf("freeform key: %q", tg.Fields)
	}
}

func TestTagsLimits(t *testing.T) {
	for _, name := range []string{"v23.mp3", "t.flac", "t.m4a", "t.mka", "t.ogg"} {
		b := tagsFile(t, name)
		_, err := tagsRead(t, b, &Options{MaxBytes: 50})
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%s MaxBytes: %v", name, err)
		}
		_, err = tagsRead(t, b, &Options{MaxFields: 2})
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s MaxFields: %v", name, err)
		}
	}
	file := tagsOpusFile(t, "COVERART=/9j/", "COVERART=/9j/", "COVERART=/9j/")
	if _, err := tagsRead(t, file, &Options{MaxPictures: 2}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPictures: %v", err)
	}
	// A compressed ID3v2 frame that inflates past the budget.
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(append([]byte{0}, bytes.Repeat([]byte("a"), 1<<20)...))
	zw.Close()
	tag := tagsID3Tag(4, 0, tagsID3Frame(4, "TIT2", 0x0009, append([]byte{0, 0x10, 0, 0}, z.Bytes()...)))
	if _, err := tagsRead(t, append(tag, tagsMP3Audio(t)...), &Options{MaxBytes: 64 << 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zlib bomb: %v", err)
	}
}

func TestTagsUnknown(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("abc"), bytes.Repeat([]byte{0}, 1000), []byte("RIFF\x00\x00\x00\x00WAVE")} {
		_, err := tagsRead(t, b, nil)
		if !errors.Is(err, ErrUnknownFormat) || !errors.Is(err, errors.ErrUnsupported) || !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%q: %v", b, err)
		}
	}
	if _, err := ReadFile(filepath.Join(t.TempDir(), "missing.mp3"), nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestTagsGenre(t *testing.T) {
	for in, want := range map[string]string{
		"17": "Rock", "(17)": "Rock", "(17)(18)": "Rock; Techno", "(17)Rock & Roll": "Rock & Roll",
		"(RX)(CR)": "Remix; Cover", "Polka": "Polka", "(999)": "999", "((Silly))": "(Silly))", "(x)": "(x)",
		"191": "Psybient", "192": "192",
	} {
		if got := id3Genre(in); got != want {
			t.Errorf("id3Genre(%q) = %q, want %q", in, got, want)
		}
	}
	if PictureFrontCover.String() != "front cover" || PictureType(99).String() != "type 99" {
		t.Error("PictureType.String")
	}
}

// TestTagsDamaged reads every prefix of each test file, random damage,
// and a size larger than the data, checking only that Read returns.
func TestTagsDamaged(t *testing.T) {
	names, _ := filepath.Glob("testdata/*.*")
	rng := rand.New(rand.NewSource(1))
	for _, name := range names {
		if strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".txt") {
			continue
		}
		b, _ := os.ReadFile(name)
		step := 1
		if testing.Short() {
			step = 7
		}
		for n := 0; n < len(b); n += step {
			tagsRead(t, b[:n], nil)
		}
		for i := 0; i < 300; i++ {
			c := append([]byte{}, b...)
			for j := 0; j < 1+rng.Intn(8); j++ {
				c[rng.Intn(min(len(c), 4096))] = byte(rng.Intn(256))
			}
			tagsRead(t, c, nil)
		}
		Read(bytes.NewReader(b), int64(len(b))+1000, nil)
	}
}

func FuzzRead(f *testing.F) {
	names, _ := filepath.Glob("testdata/*.*")
	for _, name := range names {
		if strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".png") {
			continue
		}
		b, _ := os.ReadFile(name)
		f.Add(b)
	}
	f.Add(tagsAPE([][3]string{{"Title", "x", ""}, {"Cover Art (Back)", "a\x00b", "bin"}}))
	f.Add(tagsOpusFile(f, "TITLE=x", "METADATA_BLOCK_PICTURE=AAAAAw=="))
	f.Add(tagsID3Tag(2, 0, []byte("TT2\x00\x00\x02\x00x")))
	f.Add(tagsVendor386())
	f.Fuzz(func(t *testing.T, b []byte) {
		opt := &Options{MaxBytes: 1 << 20, MaxFields: 64, MaxPictures: 4}
		tg, err := tagsRead(t, b, opt)
		if err != nil {
			return
		}
		if len(tg.Fields) > 64 || len(tg.Pictures) > 4 {
			t.Fatalf("limits exceeded: %d fields, %d pictures", len(tg.Fields), len(tg.Pictures))
		}
		total := 0
		for _, p := range tg.Pictures {
			total += len(p.Data)
		}
		if total > 1<<20 {
			t.Fatalf("%d bytes of pictures", total)
		}
	})
}

func TestTagsID3BeforeOther(t *testing.T) {
	// An ID3v2 tag in front of ADTS AAC: tags, but no container or
	// duration claimed.
	tag := tagsID3Tag(3, 0, tagsID3Frame(3, "TIT2", 0, []byte("\x00aac")))
	tg, err := tagsRead(t, append(tag, bytes.Repeat([]byte{0xFF, 0xF1, 0x50, 0x80, 0, 0x1F, 0xFC}, 50)...), nil)
	if err != nil || tg.Format != "" || tg.Title != "aac" || tg.Duration != 0 {
		t.Errorf("%v %+v", err, tg)
	}
}

// tagsEBML encodes one EBML element with an 8-byte size.
func tagsEBML(id uint32, data ...[]byte) []byte {
	var b []byte
	for s := 24; s >= 0; s -= 8 {
		if c := byte(id >> s); c != 0 || len(b) > 0 {
			b = append(b, c)
		}
	}
	body := bytes.Join(data, nil)
	b = append(b, 0x01) // size marker for 7 more bytes
	b = append(b, binary.BigEndian.AppendUint64(nil, uint64(len(body)))[1:]...)
	return append(b, body...)
}

// tagsSeekHead is a SeekHead with one entry; the position is 8 bytes so
// that its length does not depend on the value.
func tagsSeekHead(id uint32, pos int) []byte {
	return tagsEBML(mkvSeekHead, tagsEBML(mkvSeek,
		tagsEBML(mkvSeekID, binary.BigEndian.AppendUint32(nil, id)),
		tagsEBML(mkvSeekPosition, binary.BigEndian.AppendUint64(nil, uint64(pos)))))
}

// TestTagsMatroskaNestedSeekHead reads Tags placed after the Clusters and
// reachable only through a second SeekHead, which the first points to,
// as mkvmerge and others write when the front SeekHead has no room.
func TestTagsMatroskaNestedSeekHead(t *testing.T) {
	tagsEl := tagsEBML(mkvTags, tagsEBML(mkvTag, tagsEBML(mkvSimpleTag,
		tagsEBML(mkvTagName, []byte("TITLE")), tagsEBML(mkvTagString, []byte("Behind the clusters")))))
	cluster := tagsEBML(mkvCluster, make([]byte, 32))
	head1Len := len(tagsSeekHead(mkvSeekHead, 0))
	head2At := head1Len + len(cluster)
	head2 := tagsSeekHead(mkvTags, head2At+len(tagsSeekHead(mkvTags, 0)))
	seg := bytes.Join([][]byte{tagsSeekHead(mkvSeekHead, head2At), cluster, head2, tagsEl}, nil)
	file := append(tagsEBML(mkvEBML, tagsEBML(0x4282, []byte("matroska"))), tagsEBML(mkvSegment, seg)...)
	tg, err := tagsRead(t, file, nil)
	if err != nil || tg.Title != "Behind the clusters" {
		t.Errorf("%v %+v", err, tg)
	}
}

// tagsVendor386 is a FLAC whose Vorbis vendor length is 2^31 or more.
func tagsVendor386() []byte {
	body := make([]byte, 16)
	binary.LittleEndian.PutUint32(body, 0x80000010)
	f := []byte("fLaC")
	f = append(f, 0x84, 0, 0, byte(len(body))) // last block, VORBIS_COMMENT
	return append(f, body...)
}

// TestTagsVorbisHugeLengths: a vendor length or comment count of 2^31 or
// more turned negative as an int on 32-bit systems and panicked (#546).
// Run it with GOARCH=386 too.
func TestTagsVorbisHugeLengths(t *testing.T) {
	if _, err := tagsRead(t, tagsVendor386(), nil); err != nil {
		t.Errorf("vendor: %v", err)
	}
	vc := tagsVorbisComments("TITLE=x")
	binary.LittleEndian.PutUint32(vc[8:], 0x80000001) // the count
	f := append([]byte("fLaC\x84"), byte(len(vc)>>16), byte(len(vc)>>8), byte(len(vc)))
	tg, err := tagsRead(t, append(f, vc...), nil)
	if err != nil || tg.Title != "x" {
		t.Errorf("count: %v, %q", err, tg.Title)
	}
}

func tagsSyncsafe4(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// tagsAllocated returns the bytes allocated by f, and the bytes still
// live after it.
func tagsAllocated(f func()) (total, live int64) {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	f()
	runtime.ReadMemStats(&m1)
	total = int64(m1.TotalAlloc - m0.TotalAlloc)
	runtime.GC()
	runtime.ReadMemStats(&m1)
	return total, int64(m1.HeapAlloc) - int64(m0.HeapAlloc)
}

// TestTagsTXXXAmplify: one TXXX frame with a long description and many
// values must not keep a copy of the description per value (#547).
func TestTagsTXXXAmplify(t *testing.T) {
	const D, K = 64 << 10, 4000
	fr := []byte{0}
	fr = append(fr, bytes.Repeat([]byte{'a'}, D)...)
	fr = append(fr, 0)
	for i := 0; i < K; i++ {
		fr = append(fr, 'x', 0)
	}
	body := append([]byte("TXXX"), tagsSyncsafe4(len(fr))...)
	body = append(body, 0, 0)
	body = append(body, fr...)
	f := append([]byte("ID3\x04\x00\x00"), tagsSyncsafe4(len(body))...)
	f = append(f, body...)
	var tg *Tags
	var err error
	total, live := tagsAllocated(func() { tg, err = tagsRead(t, f, nil) })
	if err != nil {
		t.Fatal(err)
	}
	if n := len(tg.Fields); n != K {
		t.Errorf("%d fields, want %d", n, K)
	}
	if live > 16*int64(len(f)) || total > 64*int64(len(f)) {
		t.Errorf("Read keeps %d bytes (allocates %d) for a %d-byte file", live, total, len(f))
	}
	runtime.KeepAlive(tg)
}

func tagsEBMLSized(id, payload []byte) []byte {
	out := append(append([]byte{}, id...), 0x01)
	var sz [7]byte
	for i, n := 6, uint64(len(payload)); i >= 0; i, n = i-1, n>>8 {
		sz[i] = byte(n)
	}
	return append(append(out, sz[:]...), payload...)
}

// tagsMKVNested is a Matroska file with one SimpleTag whose TagName is D
// bytes long and which holds K child SimpleTags; the children have the
// given TagString, or none.
func tagsMKVNested(D, K int, text string) []byte {
	inner := tagsEBMLSized([]byte{0x45, 0xA3}, bytes.Repeat([]byte{'a'}, D)) // TagName
	child := []byte{0x67, 0xC8, 0x80}                                        // empty SimpleTag
	if text != "" {
		child = tagsEBMLSized([]byte{0x67, 0xC8}, tagsEBMLSized([]byte{0x44, 0x87}, []byte(text)))
	}
	for i := 0; i < K; i++ {
		inner = append(inner, child...)
	}
	tag := tagsEBMLSized([]byte{0x73, 0x73}, tagsEBMLSized([]byte{0x67, 0xC8}, inner))
	seg := tagsEBMLSized([]byte{0x18, 0x53, 0x80, 0x67}, tagsEBMLSized([]byte{0x12, 0x54, 0xC3, 0x67}, tag))
	return append(tagsEBMLSized([]byte{0x1A, 0x45, 0xDF, 0xA3}, nil), seg...)
}

// TestTagsMatroskaNestedKeys: child SimpleTags under a long TagName must
// not copy the name once each for free (#547). Empty children cost no
// copy at all; children with text are charged to the budget.
func TestTagsMatroskaNestedKeys(t *testing.T) {
	f := tagsMKVNested(128<<10, 10000, "")
	total, _ := tagsAllocated(func() {
		if _, err := tagsRead(t, f, nil); err != nil {
			t.Fatal(err)
		}
	})
	if total > 64*int64(len(f)) {
		t.Errorf("Read allocates %d bytes for a %d-byte file", total, len(f))
	}
	f = tagsMKVNested(128<<10, 1000, "v")
	_, err := tagsRead(t, f, &Options{MaxBytes: 16 << 20})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("1000 keys of 128 KiB under a 16 MiB budget: %v", err)
	}
	f = tagsMKVNested(16, 100, "v")
	tg, err := tagsRead(t, f, nil)
	if err != nil || len(tg.Fields) != 100 || tg.Fields[0].Key != strings.Repeat("a", 16)+"/" {
		t.Errorf("small nested tags: %v, %d fields", err, len(tg.Fields))
	}
}
