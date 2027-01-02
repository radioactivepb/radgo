package tags

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// readMP3OrFLAC reads an ID3v2 tag at the start, then the FLAC or MP3
// stream after it.
func (s *state) readMP3OrFLAC() error {
	hdr, err := s.readFree(0, min(s.size, 10))
	if err != nil {
		return err
	}
	if len(hdr) < 10 {
		return fmt.Errorf("%w: short ID3v2 header", ErrFormat)
	}
	size := syncsafe(hdr[6:10])
	end := 10 + size
	if hdr[3] == 4 && hdr[5]&0x10 != 0 {
		end += 10
	}
	if size < 0 || end > s.size {
		return fmt.Errorf("%w: ID3v2 tag past the end of the file", ErrFormat)
	}
	if s.lay != nil {
		s.lay.id3 = &id3Layout{end: end, ver: hdr[3]}
	}
	body, err := s.read(10, size)
	if err != nil {
		return err
	}
	if err := s.parseID3v2(hdr, body); err != nil {
		return err
	}
	// Some writers leave padding or a second tag; find the stream.
	start, kind := s.findStream(end)
	if kind == FormatFLAC {
		return s.readFLAC(start)
	}
	s.format = kind
	audioEnd, err := s.readEndTags()
	if err != nil {
		return err
	}
	if kind == FormatMP3 {
		s.mp3Duration(start, audioEnd)
	}
	return nil
}

// findStream looks for "fLaC" or an MP3 frame within 64 KiB of off and
// returns its offset and FormatFLAC or FormatMP3, or "" when there is
// neither (an ID3v2 tag in front of something else, such as AAC).
func (s *state) findStream(off int64) (int64, string) {
	b, err := s.readFree(off, min(s.size-off, 64<<10))
	if err != nil {
		return off, ""
	}
	for i := 0; i+4 <= len(b); i++ {
		if string(b[i:i+4]) == "fLaC" {
			return off + int64(i), FormatFLAC
		}
		if h, ok := mp3Header(b[i:]); ok {
			// Check that a second frame follows, as a cheap guard
			// against a false sync inside junk.
			if j := i + h.frameLen; j+4 <= len(b) {
				if _, ok := mp3Header(b[j:]); !ok {
					continue
				}
			}
			return off + int64(i), FormatMP3
		}
	}
	return off, ""
}

func syncsafe(b []byte) int64 {
	return int64(b[0]&0x7f)<<21 | int64(b[1]&0x7f)<<14 | int64(b[2]&0x7f)<<7 | int64(b[3]&0x7f)
}

// unsync undoes ID3v2 unsynchronisation: 0xFF 0x00 becomes 0xFF. The
// copy it makes is counted against the budget.
func (s *state) unsync(b []byte) ([]byte, error) {
	if !bytes.Contains(b, []byte{0xFF, 0x00}) {
		return b, nil
	}
	if err := s.spend(int64(len(b))); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xFF && i+1 < len(b) && b[i+1] == 0 {
			i++
		}
	}
	return out, nil
}

// id3v22Frames maps ID3v2.2 frame IDs to their ID3v2.3 names.
var id3v22Frames = map[string]string{
	"TT2": "TIT2", "TP1": "TPE1", "TP2": "TPE2", "TAL": "TALB", "TRK": "TRCK",
	"TPA": "TPOS", "TYE": "TYER", "TCO": "TCON", "TCM": "TCOM", "COM": "COMM",
	"TXX": "TXXX", "PIC": "APIC", "TLE": "TLEN", "TT1": "TIT1", "TT3": "TIT3",
	"TP3": "TPE3", "TP4": "TPE4", "TXT": "TEXT", "TOR": "TORY", "TRC": "TSRC",
	"TBP": "TBPM", "TPB": "TPUB", "TCR": "TCOP", "TEN": "TENC", "ULT": "USLT",
}

// parseID3v2 reads the frames of an ID3v2 tag; hdr is its 10-byte header
// and body the size bytes after it.
func (s *state) parseID3v2(hdr, body []byte) error {
	ver, flags := hdr[3], hdr[5]
	p := &part{}
	switch ver {
	case 2:
		p.source = SourceID3v22
		if flags&0x40 != 0 {
			return nil // compression was never defined; skip the tag
		}
	case 3:
		p.source = SourceID3v23
	case 4:
		p.source = SourceID3v24
	default:
		return nil // unknown major version: skip it, as the spec says
	}
	s.parts = append(s.parts, p)
	var lay *id3Layout
	if s.lay != nil {
		lay = s.lay.id3
		lay.read, lay.unsync = true, flags&0x80 != 0
	}
	if flags&0x80 != 0 && ver < 4 {
		var err error
		if body, err = s.unsync(body); err != nil {
			return err
		}
	}
	if flags&0x40 != 0 && ver >= 3 { // extended header
		if len(body) < 4 {
			return nil // lay.clean stays false: the frames are not read
		}
		n := int64(binary.BigEndian.Uint32(body)) + 4
		if ver == 4 {
			n = syncsafe(body)
		}
		if n > int64(len(body)) {
			return nil
		}
		body = body[n:]
	}
	idLen, hdrLen := 4, 10
	if ver == 2 {
		idLen, hdrLen = 3, 6
	}
	pos := 0
	clean := false // the frames end at padding or the end of the tag
	for {
		if pos+hdrLen > len(body) {
			clean = !slices.ContainsFunc(body[pos:], func(c byte) bool { return c != 0 })
			break
		}
		h := body[pos : pos+hdrLen]
		if h[0] == 0 {
			clean = true // padding
			break
		}
		id := string(h[:idLen])
		if !validFrameID(id) {
			break
		}
		var size int64
		var fflags uint16
		switch ver {
		case 2:
			size = int64(h[3])<<16 | int64(h[4])<<8 | int64(h[5])
		case 3:
			size = int64(binary.BigEndian.Uint32(h[4:]))
			fflags = binary.BigEndian.Uint16(h[8:])
		case 4:
			size = syncsafe(h[4:8])
			// iTunes wrote ID3v2.4 sizes without syncsafe coding; take
			// the plain size when only it lands on a frame boundary.
			if plain := int64(binary.BigEndian.Uint32(h[4:])); plain != size &&
				!frameBoundary(body, pos+hdrLen+int(min(size, int64(len(body)))), idLen) &&
				frameBoundary(body, pos+hdrLen+int(min(plain, int64(len(body)))), idLen) {
				size = plain
			}
			fflags = binary.BigEndian.Uint16(h[8:])
		}
		pos += hdrLen
		if size > int64(len(body)-pos) {
			break
		}
		data := body[pos : pos+int(size)]
		pos += int(size)
		var raw *rawFrame
		if lay != nil {
			lay.frames = append(lay.frames, rawFrame{id: id, flags: fflags, raw: data})
			raw = &lay.frames[len(lay.frames)-1]
		}
		if ver == 2 {
			var ok bool
			if id, ok = id3v22Frames[id]; !ok {
				continue
			}
		}
		data, ok, err := s.frameData(ver, fflags, flags, data)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if raw != nil {
			raw.decoded = true
			if (id == "COMM" || id == "USLT") && len(data) >= 4 {
				raw.lang = string(data[1:4])
				if v := id3Strings(data[0], data[4:]); len(v) >= 2 {
					key := id
					if v[0] != "" {
						key += ":" + v[0]
					}
					raw.text = key + "\x00" + strings.TrimRight(v[1], "\x00")
				}
			}
		}
		if err := s.id3Frame(p, ver, id, data); err != nil {
			return err
		}
	}
	if lay != nil {
		lay.clean = clean
	}
	mergeTDAT(p)
	return nil
}

// mergeTDAT joins the ID3v2.3 date parts: TYER "2019" and TDAT "0504"
// (DDMM) become "2019-04-05".
func mergeTDAT(p *part) {
	if d := p.vals[kDate]; len(d) == 1 && len(d[0]) == 4 && len(p.vals[kTDAT]) > 0 {
		if t := p.vals[kTDAT][0]; len(t) == 4 && atoi(t) > 0 {
			d[0] += "-" + t[2:] + "-" + t[:2]
		}
	}
	delete(p.vals, kTDAT)
	delete(p.vals, kTIME)
}

func validFrameID(id string) bool {
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// frameBoundary reports whether a frame header or the end of the frames
// starts at pos.
func frameBoundary(body []byte, pos, idLen int) bool {
	if pos == len(body) {
		return true
	}
	if pos > len(body) {
		return false
	}
	if body[pos] == 0 {
		return true
	}
	return pos+idLen <= len(body) && validFrameID(string(body[pos:pos+idLen]))
}

// frameData undoes a frame's flags; ok is false for frames to skip.
func (s *state) frameData(ver byte, fflags uint16, tagFlags byte, data []byte) ([]byte, bool, error) {
	compressed := false
	switch ver {
	case 3:
		if fflags&0x0040 != 0 { // encrypted
			return nil, false, nil
		}
		if fflags&0x0080 != 0 {
			if len(data) < 4 {
				return nil, false, nil
			}
			data = data[4:]
			compressed = true
		}
		if fflags&0x0020 != 0 {
			if len(data) < 1 {
				return nil, false, nil
			}
			data = data[1:]
		}
	case 4:
		if fflags&0x0004 != 0 {
			return nil, false, nil
		}
		if fflags&0x0040 != 0 {
			if len(data) < 1 {
				return nil, false, nil
			}
			data = data[1:]
		}
		if fflags&0x0001 != 0 {
			if len(data) < 4 {
				return nil, false, nil
			}
			data = data[4:]
		}
		if fflags&0x0002 != 0 || tagFlags&0x80 != 0 {
			var err error
			if data, err = s.unsync(data); err != nil {
				return nil, false, err
			}
		}
		compressed = fflags&0x0008 != 0
	}
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, false, nil
		}
		out, err := io.ReadAll(io.LimitReader(zr, s.budget+1))
		if err != nil {
			return nil, false, nil
		}
		if err := s.spend(int64(len(out))); err != nil {
			return nil, false, err
		}
		data = out
	}
	return data, true, nil
}

// id3Frame handles one frame.
func (s *state) id3Frame(p *part, ver byte, id string, data []byte) error {
	src := p.source
	switch {
	case id == "TXXX":
		if len(data) < 1 {
			return nil
		}
		vals := id3Strings(data[0], data[1:])
		if len(vals) < 2 {
			return nil
		}
		// One key for all of the frame's values: the values share its
		// bytes, and they are charged to the budget once (#547).
		desc := vals[0]
		key := "TXXX:" + desc
		if err := s.spend(int64(len(key))); err != nil {
			return err
		}
		canon := txxxKey(desc)
		for _, v := range vals[1:] {
			if err := s.field(src, key, v); err != nil {
				return err
			}
			if canon != "" {
				p.add(canon, v)
			}
		}
	case id[0] == 'T':
		if len(data) < 1 {
			return nil
		}
		vals := id3Strings(data[0], data[1:])
		if ver < 4 && len(vals) > 1 {
			vals = vals[:1] // v2.3 has one value; the rest is junk
		}
		for _, v := range vals {
			if err := s.field(src, id, v); err != nil {
				return err
			}
			if id == "TCON" {
				v = id3Genre(v)
			}
			if k := id3Keys[id]; k != "" {
				p.add(k, v)
			}
		}
	case id == "COMM":
		if len(data) < 4 {
			return nil
		}
		vals := id3Strings(data[0], data[4:])
		if len(vals) < 2 {
			return nil
		}
		desc := vals[0]
		key := "COMM"
		if desc != "" {
			key += ":" + desc
		}
		if err := s.field(src, key, vals[1]); err != nil {
			return err
		}
		if desc == "" {
			p.add(kComment, vals[1])
		}
	case id == "USLT":
		if len(data) < 4 {
			return nil
		}
		if vals := id3Strings(data[0], data[4:]); len(vals) >= 2 {
			key := "USLT"
			if vals[0] != "" {
				key += ":" + vals[0]
			}
			return s.field(src, key, vals[1])
		}
	case id == "APIC":
		return s.id3Picture(p, ver, data)
	}
	return nil
}

// id3Keys maps text frames to canonical keys.
var id3Keys = map[string]string{
	"TIT2": kTitle, "TPE1": kArtist, "TALB": kAlbum, "TPE2": kAlbumArtist,
	"TCOM": kComposer, "TCON": kGenre, "TRCK": kTrack, "TPOS": kDisc,
	"TDRC": kDate, "TYER": kDate, "TDAT": kTDAT, "TIME": kTIME,
}

// txxxKey maps TXXX descriptions to canonical keys.
func txxxKey(desc string) string {
	switch strings.ToUpper(desc) {
	case "REPLAYGAIN_TRACK_GAIN":
		return kRGTrackGain
	case "REPLAYGAIN_TRACK_PEAK":
		return kRGTrackPeak
	case "REPLAYGAIN_ALBUM_GAIN":
		return kRGAlbumGain
	case "REPLAYGAIN_ALBUM_PEAK":
		return kRGAlbumPeak
	case "TOTALTRACKS", "TRACKTOTAL":
		return kTrackTotal
	case "TOTALDISCS", "DISCTOTAL":
		return kDiscTotal
	case "COMMENT":
		return kComment // FFmpeg writes comments to ID3v2.3 this way
	}
	return ""
}

func (s *state) id3Picture(p *part, ver byte, data []byte) error {
	if s.opt.SkipPictures || len(data) < 2 {
		return nil
	}
	enc := data[0]
	data = data[1:]
	var mime string
	if ver == 2 {
		if len(data) < 4 {
			return nil
		}
		mime, data = string(data[:3]), data[3:]
		if mime == "-->" {
			return nil
		}
	} else {
		i := bytes.IndexByte(data, 0)
		if i < 0 {
			return nil
		}
		mime, data = latin1(data[:i]), data[i+1:]
		if mime == "-->" {
			return nil // a link, not data
		}
	}
	if len(data) < 1 {
		return nil
	}
	typ := PictureType(data[0])
	desc, rest, ok := id3CutString(enc, data[1:])
	if !ok {
		return nil
	}
	return s.picture(p, Picture{Type: typ, MIME: strings.ToLower(mime), Description: desc, Data: rest})
}

// id3CutString splits off one terminated string in the given encoding.
func id3CutString(enc byte, b []byte) (string, []byte, bool) {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				return decodeID3(enc, b[:i]), b[i+2:], true
			}
		}
		return "", nil, false
	}
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return "", nil, false
	}
	return decodeID3(enc, b[:i]), b[i+1:], true
}

// id3Strings splits text in the given encoding at its terminators.
func id3Strings(enc byte, b []byte) []string {
	var out []string
	for len(b) > 0 {
		s, rest, ok := id3CutString(enc, b)
		if !ok {
			out = append(out, decodeID3(enc, b))
			break
		}
		out = append(out, s)
		b = rest
	}
	// Drop the empty value after a final terminator.
	for len(out) > 1 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// decodeID3 decodes text: 0 ISO-8859-1, 1 UTF-16 with BOM, 2 UTF-16BE,
// 3 UTF-8.
func decodeID3(enc byte, b []byte) string {
	switch enc {
	case 1, 2:
		be := enc == 2
		if len(b) >= 2 {
			switch {
			case b[0] == 0xFF && b[1] == 0xFE:
				be, b = false, b[2:]
			case b[0] == 0xFE && b[1] == 0xFF:
				be, b = true, b[2:]
			}
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			if be {
				u[i] = binary.BigEndian.Uint16(b[2*i:])
			} else {
				u[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
		}
		return string(utf16.Decode(u))
	case 3:
		return strings.ToValidUTF8(string(b), "\uFFFD")
	}
	return latin1(b)
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// id3Genre resolves "(17)", "17", "(17)Rock & Roll", "(RX)" and "(CR)".
func id3Genre(v string) string {
	if n, err := strconv.Atoi(v); err == nil {
		return genreName(n, v)
	}
	var out []string
	for strings.HasPrefix(v, "(") && !strings.HasPrefix(v, "((") {
		ref, rest, ok := strings.Cut(v[1:], ")")
		if !ok {
			break
		}
		switch ref {
		case "RX":
			out = append(out, "Remix")
		case "CR":
			out = append(out, "Cover")
		default:
			n, err := strconv.Atoi(ref)
			if err != nil {
				return v
			}
			out = append(out, genreName(n, ref))
		}
		v = rest
	}
	if v != "" {
		// A refinement replaces the number it follows.
		if len(out) > 0 {
			out = out[:len(out)-1]
		}
		out = append(out, strings.TrimPrefix(v, "("))
	}
	return strings.Join(out, "; ")
}

func genreName(n int, fallback string) string {
	if n >= 0 && n < len(id3v1Genres) {
		return id3v1Genres[n]
	}
	return fallback
}

// readEndTags reads APEv2 and ID3v1 (skipping Lyrics3v2) at the end of
// the file and returns where the audio ends.
func (s *state) readEndTags() (int64, error) {
	end := s.size
	var v1 *part
	if end >= 128 {
		b, err := s.readFree(end-128, 128)
		if err != nil {
			return 0, err
		}
		// A file that ends in an APEv2 footer has no ID3v1, whatever
		// stands 128 bytes from its end: a short file with a new APE tag
		// can have "TAG" of its audio there.
		if string(b[:3]) == "TAG" && string(b[96:104]) != "APETAGEX" {
			v1, err = s.parseID3v1(b)
			if err != nil {
				return 0, err
			}
			end -= 128
			if s.lay != nil {
				s.lay.v1 = end
			}
		}
	}
	// Lyrics3v2: "<6-digit size>LYRICS200" before ID3v1.
	if end >= 15 {
		b, err := s.readFree(end-15, 15)
		if err != nil {
			return 0, err
		}
		if string(b[6:]) == "LYRICS200" {
			if n, err := strconv.Atoi(string(b[:6])); err == nil && int64(n)+15 <= end {
				end -= int64(n) + 15
			}
		}
	}
	apeEnd, err := s.readAPE(end)
	if err != nil {
		return 0, err
	}
	if v1 != nil {
		s.parts = append(s.parts, v1)
	}
	return apeEnd, nil
}

func (s *state) parseID3v1(b []byte) (*part, error) {
	p := &part{source: SourceID3v1}
	str := func(b []byte) string {
		if i := bytes.IndexByte(b, 0); i >= 0 {
			b = b[:i]
		}
		// The specification says ISO-8859-1, but many taggers write
		// UTF-8; text that is valid UTF-8 is almost never meant as
		// Latin-1.
		if utf8.Valid(b) {
			return strings.TrimSpace(string(b))
		}
		return strings.TrimSpace(latin1(b))
	}
	comment := b[97:127]
	vals := [][2]string{
		{"title", str(b[3:33])}, {"artist", str(b[33:63])}, {"album", str(b[63:93])},
		{"year", str(b[93:97])},
	}
	if comment[28] == 0 && comment[29] != 0 { // ID3v1.1 track number
		vals = append(vals, [2]string{"comment", str(comment[:28])}, [2]string{"track", strconv.Itoa(int(comment[29]))})
	} else {
		vals = append(vals, [2]string{"comment", str(comment)})
	}
	if g := int(b[127]); g < len(id3v1Genres) {
		vals = append(vals, [2]string{"genre", id3v1Genres[g]})
	}
	keys := map[string]string{"title": kTitle, "artist": kArtist, "album": kAlbum,
		"year": kDate, "comment": kComment, "track": kTrack, "genre": kGenre}
	for _, kv := range vals {
		if err := s.field(SourceID3v1, kv[0], kv[1]); err != nil {
			return nil, err
		}
		p.add(keys[kv[0]], kv[1])
	}
	return p, nil
}
