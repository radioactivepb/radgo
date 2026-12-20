package tags

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// maxID3Size bounds an ID3v2 tag (after its header) and each frame: the
// 28 bits of a syncsafe size.
const maxID3Size = 1<<28 - 1

// id3Family is the ID3v2 naming, for writing version ver (3 or 4).
func id3Family(ver byte) *family {
	names := [gDate + 1]string{gTitle: "TIT2", gArtist: "TPE1", gAlbum: "TALB", gAlbumArtist: "TPE2",
		gComposer: "TCOM", gGenre: "TCON", gComment: "COMM", gDate: "TDRC"}
	nums := func(g int, n, total int) []Field {
		key := "TRCK"
		if g == gDisc {
			key = "TPOS"
		}
		if v := numText(n, total); v != "" {
			return []Field{{Key: key, Value: v}}
		}
		return nil
	}
	emit := simpleEmit(names, nums, func(name string) string { return "TXXX:" + name })
	f := &family{
		has: func(src string) bool {
			return src == SourceID3v22 || src == SourceID3v23 || src == SourceID3v24
		},
		canon: func(key, val string) (string, string) {
			switch {
			case strings.HasPrefix(key, "TXXX:"):
				return txxxKey(key[5:]), val
			case key == "COMM":
				return kComment, val
			case key == "TCON":
				return kGenre, id3Genre(val)
			case len(key) == 4 && key[0] == 'T':
				return id3Keys[key], val
			}
			return "", ""
		},
		emit: emit,
	}
	if ver == 4 {
		f.stale = func(key string) bool {
			return key == "TYER" || key == "TDAT" || key == "TIME" || key == "TRDA"
		}
	} else {
		f.stale = func(key string) bool { return key == "TDRC" }
	}
	f.emit = func(g int, t *Tags) []Field {
		switch {
		case g == gGenre && strings.HasPrefix(t.Genre, "("):
			// "(" starts a genre reference; "((" escapes it.
			return []Field{{Key: "TCON", Value: "(" + t.Genre}}
		case g == gDate && ver == 3 && t.Date != "":
			var out []Field
			yr, dm, hm := id3v23Date(t.Date)
			for _, kv := range [...][2]string{{"TYER", yr}, {"TDAT", dm}, {"TIME", hm}} {
				if kv[1] != "" {
					out = append(out, Field{Key: kv[0], Value: kv[1]})
				}
			}
			return out
		}
		return emit(g, t)
	}
	return f
}

// id3v23Date splits a date into the ID3v2.3 frames TYER ("2019"),
// TDAT ("0504", DDMM) and TIME ("1030", HHMM): each one is set only
// when the date has it in ISO 8601 form ("2019-04-05T10:30") and every
// part before it is valid. A date whose year does not parse goes into
// TYER whole, so that it still reads back.
func id3v23Date(d string) (yr, dm, hm string) {
	y := parseYear(d)
	if y == 0 {
		return d, "", ""
	}
	yr = fmt.Sprintf("%04d", y)
	num := func(s string, lo, hi int) bool {
		return len(s) == 2 && digits(s) && atoi(s) >= lo && atoi(s) <= hi
	}
	if len(d) < 10 || d[4] != '-' || d[7] != '-' || !num(d[5:7], 1, 12) || !num(d[8:10], 1, 31) {
		return yr, "", ""
	}
	dm = d[8:10] + d[5:7]
	if len(d) < 16 || (d[10] != 'T' && d[10] != ' ') || d[13] != ':' || !num(d[11:13], 0, 23) || !num(d[14:16], 0, 59) {
		return yr, dm, ""
	}
	return yr, dm, d[11:13] + d[14:16]
}

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// id3 builds the ID3v2 tag at the start of the file; main says whether
// it is the file's main tag.
func (w *writer) id3(main bool) (edit, error) {
	old := w.lay.id3
	ver := byte(4)
	var oldEnd int64
	if old != nil {
		oldEnd = old.end
		if old.read && (old.ver == 3 || old.ver == 4) {
			ver = old.ver
		}
	}
	fields, err := w.fields(id3Family(ver), main)
	if err != nil {
		return edit{}, err
	}
	body, err := w.id3Frames(ver, fields)
	if err != nil {
		return edit{}, err
	}
	if old == nil && len(body) == 0 {
		return edit{}, nil
	}
	need := int64(10 + len(body))
	total := need + w.padding()
	if w.fits(need, oldEnd, false) {
		total = oldEnd
	}
	if total-10 > maxID3Size {
		return edit{}, fmt.Errorf("%w: ID3v2 tag over 256 MiB", ErrInvalid)
	}
	tag := make([]byte, total)
	n := uint32(total - 10)
	copy(tag, []byte{'I', 'D', '3', ver, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)})
	copy(tag[10:], body)
	return edit{off: 0, n: oldEnd, data: tag}, nil
}

// id3Frames encodes the frames of an ID3v2 tag.
func (w *writer) id3Frames(ver byte, fields []Field) ([]byte, error) {
	var out []byte
	frame := func(id string, flags uint16, data []byte) error {
		if len(data) > maxID3Size {
			return fmt.Errorf("%w: ID3v2 frame %s over 256 MiB", ErrInvalid, id)
		}
		out = append(out, id...)
		n := uint32(len(data))
		if ver == 4 {
			n = n&0x7f | (n>>7&0x7f)<<8 | (n>>14&0x7f)<<16 | (n>>21&0x7f)<<24
		}
		out = binary.BigEndian.AppendUint32(out, n)
		out = binary.BigEndian.AppendUint16(out, flags)
		out = append(out, data...)
		return nil
	}
	old := w.lay.id3
	// COMM and USLT languages by key and text, in frame order: the
	// n-th frame written with a key and text gets the n-th one's.
	langs := map[string][]string{}
	if old != nil {
		for _, f := range old.frames {
			if f.text != "" {
				langs[f.text] = append(langs[f.text], f.lang)
			}
		}
	}

	// Text frames, one per key in first-seen order.
	var order []string
	vals := map[string][]string{}
	for _, f := range fields {
		if _, ok := vals[f.Key]; !ok {
			order = append(order, f.Key)
		}
		vals[f.Key] = append(vals[f.Key], f.Value)
	}
	written := map[string]bool{}
	for _, key := range order {
		vs := vals[key]
		switch {
		case strings.HasPrefix(key, "TXXX:"):
			desc := key[5:]
			if err := checkText(desc); err != nil {
				return nil, err
			}
			if ver == 3 {
				vs = []string{strings.Join(vs, "; ")}
			}
			enc := id3Enc(ver, append([]string{desc}, vs...))
			if err := frame("TXXX", 0, id3Text(enc, append([]string{desc}, vs...))); err != nil {
				return nil, err
			}
			written["TXXX"] = true
		case key == "COMM" || strings.HasPrefix(key, "COMM:") || key == "USLT" || strings.HasPrefix(key, "USLT:"):
			id, desc := key[:4], ""
			if len(key) > 5 {
				desc = key[5:]
			}
			if err := checkText(desc); err != nil {
				return nil, err
			}
			for _, v := range vs {
				lang := "XXX"
				if l := langs[key+"\x00"+v]; len(l) > 0 {
					if len(l[0]) == 3 {
						lang = l[0]
					}
					langs[key+"\x00"+v] = l[1:]
				}
				enc := id3Enc(ver, []string{desc, v})
				data := append([]byte{enc}, lang...)
				data = append(data, id3Text(enc, []string{desc, v})[1:]...)
				if err := frame(id, 0, data); err != nil {
					return nil, err
				}
			}
			written[id] = true
		case len(key) == 4 && key[0] == 'T' && key != "TXXX" && validFrameID(key):
			if ver == 3 {
				vs = []string{strings.Join(vs, "; ")}
			}
			if err := frame(key, 0, id3Text(id3Enc(ver, vs), vs)); err != nil {
				return nil, err
			}
			written[key] = true
		default:
			return nil, fmt.Errorf("%w: %q is not an ID3v2 text frame key", ErrInvalid, key)
		}
	}

	// Frames the summary and Fields do not cover, as they were.
	if old != nil {
		discard := uint16(0x8000)
		if old.ver == 4 {
			discard = 0x4000
		}
		for _, f := range old.frames {
			if old.ver != ver {
				// An upgraded ID3v2.2 tag: frames do not carry over,
				// except kept pictures.
				if old.ver == 2 && f.id == "PIC" && f.decoded && w.keepPics && len(f.raw) >= 5 {
					if err := frame("APIC", 0, picToAPIC(f.raw)); err != nil {
						return nil, err
					}
				}
				continue
			}
			switch {
			case f.flags&discard != 0:
			case f.id == "APIC":
				if w.keepPics {
					if err := frame(f.id, w.rawFlags(f), f.raw); err != nil {
						return nil, err
					}
				}
			case f.decoded && (f.id[0] == 'T' || f.id == "COMM" || f.id == "USLT"):
			case written[f.id]:
			default:
				if err := frame(f.id, w.rawFlags(f), f.raw); err != nil {
					return nil, err
				}
			}
		}
	}

	for _, p := range w.pictures() {
		if err := checkPicture(&p); err != nil {
			return nil, err
		}
		enc := id3Enc(ver, []string{p.Description})
		data := append([]byte{enc}, p.MIME...)
		data = append(data, 0, byte(p.Type))
		data = append(data, id3Text(enc, []string{p.Description})[1:]...)
		data = append(data, id3Term(enc)...)
		data = append(data, p.Data...)
		if err := frame("APIC", 0, data); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// rawFlags returns the flags of a kept frame: one from an ID3v2.4 tag
// that was unsynchronised as a whole is marked unsynchronised itself,
// as the new tag is not.
func (w *writer) rawFlags(f rawFrame) uint16 {
	if w.lay.id3.ver == 4 && w.lay.id3.unsync {
		return f.flags | 0x0002
	}
	return f.flags
}

// picToAPIC turns an ID3v2.2 PIC frame into an APIC frame.
func picToAPIC(b []byte) []byte {
	mime := sniffImage(nil, string(b[1:4]))
	if !strings.Contains(mime, "/") {
		mime = "image/" + strings.ToLower(latin1(b[1:4]))
	}
	out := append([]byte{b[0]}, mime...)
	out = append(out, 0)
	return append(out, b[4:]...)
}

// id3Enc picks the text encoding of a frame: UTF-8 in ID3v2.4;
// ISO-8859-1 in ID3v2.3, or UTF-16 for text outside it.
func id3Enc(ver byte, vs []string) byte {
	if ver == 4 {
		return 3
	}
	for _, v := range vs {
		for _, r := range v {
			if r > 0xFF {
				return 1
			}
		}
	}
	return 0
}

func id3Term(enc byte) []byte {
	if enc == 1 {
		return []byte{0, 0}
	}
	return []byte{0}
}

// id3Text encodes the encoding byte and the strings, separated by
// terminators.
func id3Text(enc byte, vs []string) []byte {
	out := []byte{enc}
	for i, v := range vs {
		if i > 0 {
			out = append(out, id3Term(enc)...)
		}
		switch enc {
		case 0:
			for _, r := range v {
				out = append(out, byte(r))
			}
		case 1:
			out = append(out, 0xFF, 0xFE)
			for _, u := range utf16.Encode([]rune(v)) {
				out = append(out, byte(u), byte(u>>8))
			}
		default:
			out = append(out, v...)
		}
	}
	return out
}

// id3v1 builds the 128-byte ID3v1 tag from the summary.
func (w *writer) id3v1() []byte {
	t := w.tgt
	b := make([]byte, 128)
	copy(b, "TAG")
	put := func(dst []byte, s string) {
		latin := true
		for _, r := range s {
			if r > 0xFF {
				latin = false
				break
			}
		}
		if latin {
			i := 0
			for _, r := range s {
				if i == len(dst) {
					break
				}
				dst[i] = byte(r)
				i++
			}
			return
		}
		for len(s) > len(dst) {
			_, n := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-n]
		}
		copy(dst, s)
	}
	put(b[3:33], t.Title)
	put(b[33:63], t.Artist)
	put(b[63:93], t.Album)
	if t.Year > 0 {
		copy(b[93:97], fmt.Sprintf("%04d", t.Year))
	}
	if t.Track > 0 && t.Track < 256 {
		put(b[97:125], t.Comment)
		b[126] = byte(t.Track)
	} else {
		put(b[97:127], t.Comment)
	}
	b[127] = 255
	for i, g := range id3v1Genres {
		if strings.EqualFold(g, t.Genre) {
			b[127] = byte(i)
			break
		}
	}
	return b
}
