package mp4

import (
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/chapters"
)

// trackMeta is what a track's boxes say about it beside how to decode it.
type trackMeta struct {
	width, height int // from the track header

	enabled  bool
	chapters []uint32 // the tracks that "tref" names as its chapters
}

// parseUserData reads the title and the forced mark of a track's "udta".
func parseUserData(t *media.Track, p []byte) {
	cs, _ := children(p)
	for _, c := range cs {
		switch c.typ {
		case "name":
			if name := chapters.Title(c.data); name != "" {
				t.Name = name
			}
		case "kind":
			// A full box with the scheme and the value, each ended by a zero.
			if len(c.data) < 4 {
				continue
			}
			scheme, value, _ := strings.Cut(string(c.data[4:]), "\x00")
			value, _, _ = strings.Cut(value, "\x00")
			if scheme == "urn:mpeg:dash:role:2011" && value == "forced-subtitle" {
				t.Forced = true
			}
		}
	}
}

// ilst returns the entries of the iTunes list in a "udta" box.
func ilst(udta []byte) []child {
	cs, _ := children(udta)
	meta := find(cs, "meta")
	if len(meta) < 8 {
		return nil
	}
	// "meta" is a full box in MP4 and a plain one in QuickTime.
	if string(meta[4:8]) != "hdlr" {
		meta = meta[4:]
	}
	ms, _ := children(meta)
	out, _ := children(find(ms, "ilst"))
	return out
}

// sbrDelay is how much later than its core an HE-AAC decoder gives the sound,
// in samples of the core. iTunes leaves it out of its numbers.
const sbrDelay = 481

// gapless reads what iTunes writes about the encoder's delay and padding of
// AAC, for players to leave out: hexadecimal numbers, of which the second is
// the delay, the third the padding and the fourth the length without them.
// They count in the track's time base. An edit list that says something of
// the kind goes first.
func (rd *Reader) gapless(items []child) {
	var text string
	for _, c := range items {
		if c.typ != "----" {
			continue
		}
		cs, _ := children(c.data)
		mean, name, data := find(cs, "mean"), find(cs, "name"), find(cs, "data")
		if len(data) > 8 && len(name) > 4 && string(name[4:]) == "iTunSMPB" && len(mean) > 4 && string(mean[4:]) == "com.apple.iTunes" {
			text = string(data[8:min(len(data), 8+256)])
			break
		}
	}
	f := strings.Fields(text)
	if len(f) < 4 {
		return
	}
	var v [3]int64
	for i := range v {
		n, err := strconv.ParseUint(f[i+1], 16, 40)
		if err != nil {
			return
		}
		v[i] = int64(n)
	}
	// The numbers don't say which track they are for.
	at := -1
	for i, t := range rd.tracks {
		if t.Kind == media.KindAudio {
			if at >= 0 {
				return
			}
			at = i
		}
	}
	if at < 0 || rd.fragmented {
		return
	}
	t := &rd.tracks[at]
	delay, length := v[0], v[2]
	// Numbers that don't add up to the packets are left from another file
	// or another encoder.
	if t.Codec != media.CodecAAC || t.CodecDelay != 0 || t.SampleRate <= 0 || length == 0 || delay+v[1]+length != t.Duration {
		return
	}
	if _, _, sbr, _ := aacInfo(t.CodecPrivate); sbr && v[1] >= sbrDelay {
		delay += sbrDelay
	}
	t.CodecDelay = delay * int64(t.SampleRate) / max(t.Timescale, 1)
	t.Duration, t.ExactEnd = length, true
}

// parseMovieData reads the movie's title and its chapter list of the Nero
// kind from the "udta" of "moov".
func (rd *Reader) parseMovieData(udta []byte) {
	items := ilst(udta)
	rd.gapless(items)
	if name := find(items, "\xa9nam"); len(name) > 0 {
		cs, _ := children(name)
		if d := find(cs, "data"); len(d) > 8 {
			rd.Title = chapters.Title(d[8:])
		}
	}
	cs, _ := children(udta)
	// QuickTime has it in "udta" itself, after a length and a language.
	if name := find(cs, "\xa9nam"); rd.Title == "" && len(name) > 4 {
		n := int(binary.BigEndian.Uint16(name))
		rd.Title = chapters.Title(name[4:min(len(name), 4+n)])
	}
	chpl := find(cs, "chpl")
	if chpl == nil {
		return
	}
	r := bits{b: chpl}
	if v, _ := r.fullBox(); v != 0 {
		r.skip(4)
	}
	n := int(r.u8())
	for range n {
		start := r.u64() // in 100 ns
		title := r.bytes(int(r.u8()))
		if r.err || start > 1<<62/100 || len(rd.chpl) >= chapters.Max {
			return
		}
		rd.chpl = append(rd.chpl, media.Chapter{Start: time.Duration(start) * 100, Title: chapters.Title(title)})
	}
}

// linkTracks sets what one track says about another: which text tracks are
// chapter lists, and which tracks are the default ones.
func (rd *Reader) linkTracks() {
	meta := rd.meta
	for _, m := range meta {
		for _, id := range m.chapters {
			ts := rd.byID[id]
			if ts == nil {
				continue
			}
			t := &rd.tracks[ts.idx]
			// A chapter list is a text track; a "tref" can also name a
			// track of pictures for the chapters.
			if t.Kind == media.KindSubtitle {
				t.Kind = media.KindData
				if rd.chapterTrack == nil {
					rd.chapterTrack = ts
				}
			}
		}
	}
	// The enabled tracks of a kind are the default ones. Files that enable
	// none say nothing.
	var any [media.KindData + 1]bool
	for i, t := range rd.tracks {
		any[t.Kind] = any[t.Kind] || meta[i].enabled
	}
	for i := range rd.tracks {
		t := &rd.tracks[i]
		t.Default = meta[i].enabled || !any[t.Kind]
	}
}

// readChapterTrack reads the titles of the chapter track, whose samples are
// spread over the file. It needs a seekable input, and leaves what it cannot
// read out.
func (rd *Reader) readChapterTrack() {
	ts := rd.chapterTrack
	if ts == nil || rd.rs == nil {
		return
	}
	language := rd.tracks[ts.idx].Language
	n := 0
	for i := range ts.runs {
		r := &ts.runs[i]
		for k := uint32(0); k < r.n; k++ {
			if n++; n > chapters.Max {
				return
			}
			s := r.at(k)
			if s.size < 2 || s.off < 0 || rd.size >= 0 && s.off+int64(s.size) > rd.size {
				continue
			}
			data := make([]byte, min(int(s.size), 2+chapters.MaxTitle))
			if _, err := rd.rs.Seek(s.off, io.SeekStart); err != nil {
				return
			}
			if _, err := io.ReadFull(rd.rs, data); err != nil {
				return
			}
			title := data[2:]
			title = title[:min(int(binary.BigEndian.Uint16(data)), len(title))]
			start := media.ToDuration(s.dts-ts.shift, int64(ts.timescale))
			end := media.ToDuration(s.dts-ts.shift+int64(s.dur), int64(ts.timescale))
			rd.chapterList = append(rd.chapterList, media.Chapter{
				Start: max(start, 0), End: max(end, 0), Title: chapterTitle(title), Language: language,
			})
		}
	}
}

// chapterTitle reads the text of a chapter sample, which QuickTime may write
// as UTF-16 with a byte order mark.
func chapterTitle(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xfe && b[1] == 0xff || b[0] == 0xff && b[1] == 0xfe) {
		var order binary.ByteOrder = binary.BigEndian
		if b[0] == 0xff {
			order = binary.LittleEndian
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, order.Uint16(b[i:]))
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00")
	}
	return chapters.Title(b)
}

// Chapters returns the file's chapters, ordered by their start: those of a
// chapter track (QuickTime), which needs a seekable input, or else of the
// "chpl" box (Nero).
//
// Experimental: new in 1.3.
func (rd *Reader) Chapters() []media.Chapter {
	ch := rd.chapterList
	if len(ch) == 0 {
		ch = rd.chpl
	}
	var total time.Duration
	for _, t := range rd.tracks {
		total = max(total, media.ToDuration(t.Duration, t.Timescale))
	}
	return chapters.Finish(ch, total)
}

// macLanguages are the first of the Macintosh language codes, which old
// QuickTime files have in place of ISO 639-2.
var macLanguages = [...]string{"eng", "fra", "deu", "ita", "nld", "swe", "spa", "dan", "por", "nor", "heb", "jpn", "ara", "fin", "ell", "isl", "mlt", "tur", "hrv", "zho", "urd", "hin", "tha", "kor", "lit", "pol", "hun", "est", "lav"}

// language returns the code that an "mdhd" box holds. In a QuickTime file 0
// is English; other writers that leave 0 mean none.
func language(v uint16, quickTime bool) string {
	switch {
	case v == 0x7fff:
		return ""
	case v < 0x400:
		if (v > 0 || quickTime) && int(v) < len(macLanguages) {
			return macLanguages[v]
		}
		return ""
	}
	return string([]byte{byte(v>>10&31) + 0x60, byte(v>>5&31) + 0x60, byte(v&31) + 0x60})
}
