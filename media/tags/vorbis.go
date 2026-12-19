package tags

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/media"
)

// vorbisComments parses a Vorbis comment block (vendor string, count,
// KEY=value entries; no framing bit) into p.
func (s *state) vorbisComments(p *part, b []byte) error {
	// bad marks a block Write cannot rewrite without losing what Read
	// could not parse.
	bad := func() error {
		if s.lay != nil {
			s.lay.vorbisBad = true
		}
		return nil
	}
	if len(b) == 0 {
		return nil
	}
	if len(b) < 8 {
		return bad()
	}
	// Compare as int64: on 32-bit systems a length of 2^31 or more
	// would turn negative as an int (#546).
	n := int64(binary.LittleEndian.Uint32(b))
	if n > int64(len(b)-8) {
		return bad()
	}
	if s.lay != nil {
		s.lay.vendor = string(b[4 : 4+n])
	}
	b = b[4+n:]
	count64 := int64(binary.LittleEndian.Uint32(b))
	b = b[4:]
	if count64 > int64(len(b)/4) {
		count64 = int64(len(b) / 4)
	}
	count := int(count64)
	var coverMIME string
	var coverData []string
	for i := 0; i < count && len(b) >= 4; i++ {
		n := int64(binary.LittleEndian.Uint32(b))
		b = b[4:]
		if n > int64(len(b)) {
			bad()
			break
		}
		kv := string(b[:n])
		b = b[n:]
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			bad() // Write would drop it
			continue
		}
		uk := strings.ToUpper(key)
		if s.lay != nil && (uk == "METADATA_BLOCK_PICTURE" || uk == "COVERART" || uk == "COVERARTMIME") {
			s.lay.picComments = append(s.lay.picComments, kv)
		}
		switch uk {
		case "METADATA_BLOCK_PICTURE":
			if s.opt.SkipPictures {
				continue
			}
			raw, err := s.base64(val)
			if err != nil {
				return err
			}
			if raw != nil {
				if err := s.flacPicture(p, raw); err != nil {
					return err
				}
			}
			continue
		case "COVERART":
			coverData = append(coverData, val)
			continue
		case "COVERARTMIME":
			coverMIME = val
			continue
		}
		if err := s.textField(SourceVorbis, key, val); err != nil {
			return err
		}
		if s.lay != nil && strings.TrimRight(val, "\x00") == "" {
			// Kept by Write, so counted as a field: many tiny "A="
			// comments must not cost a string each without bound.
			if s.nfields >= s.opt.MaxFields {
				return fmt.Errorf("%w: more than %d fields", ErrTooLarge, s.opt.MaxFields)
			}
			s.nfields++
			s.lay.vorbisEmpty = append(s.lay.vorbisEmpty, kv)
		}
		val = strings.ToValidUTF8(val, "\uFFFD")
		if k := vorbisKeys[uk]; k != "" {
			p.add(k, val)
		}
	}
	if len(b) >= 4 && !allZero(b) {
		// Bytes past the count that could hold another comment (at
		// least a length): more comments than the count says, which
		// Write would drop. A stray framing byte (0x01, as an Ogg packet
		// carries), a few loose bytes or zero padding cannot hold one,
		// and Write may leave them out.
		bad()
	}
	if !s.opt.SkipPictures {
		for _, c := range coverData {
			raw, err := s.base64(c)
			if err != nil {
				return err
			}
			if err := s.picture(p, Picture{Type: PictureFrontCover, MIME: coverMIME, Data: raw}); err != nil {
				return err
			}
		}
	}
	return nil
}

// base64 decodes a picture, counting it against the budget; nil for
// data that is not base64.
func (s *state) base64(v string) ([]byte, error) {
	enc := base64.StdEncoding
	if len(v)%4 != 0 {
		enc = base64.RawStdEncoding
		v = strings.TrimRight(v, "=")
	}
	if err := s.spend(int64(enc.DecodedLen(len(v)))); err != nil {
		return nil, err
	}
	raw, err := enc.DecodeString(v)
	if err != nil {
		return nil, nil
	}
	return raw, nil
}

var vorbisKeys = map[string]string{
	"TITLE": kTitle, "ARTIST": kArtist, "ALBUM": kAlbum, "ALBUMARTIST": kAlbumArtist,
	"ALBUM ARTIST": kAlbumArtist, "ALBUM_ARTIST": kAlbumArtist, "COMPOSER": kComposer,
	"GENRE": kGenre, "COMMENT": kComment, "DESCRIPTION": kComment, "DATE": kDate, "YEAR": kDate,
	"TRACKNUMBER": kTrack, "TRACKTOTAL": kTrackTotal, "TOTALTRACKS": kTrackTotal,
	"DISCNUMBER": kDisc, "DISCTOTAL": kDiscTotal, "TOTALDISCS": kDiscTotal,
	"REPLAYGAIN_TRACK_GAIN": kRGTrackGain, "REPLAYGAIN_TRACK_PEAK": kRGTrackPeak,
	"REPLAYGAIN_ALBUM_GAIN": kRGAlbumGain, "REPLAYGAIN_ALBUM_PEAK": kRGAlbumPeak,
	"R128_TRACK_GAIN": kR128Track, "R128_ALBUM_GAIN": kR128Album,
}

// flacPicture parses a FLAC PICTURE block body.
func (s *state) flacPicture(p *part, b []byte) error {
	if s.opt.SkipPictures {
		return nil
	}
	u32 := func() (uint32, bool) {
		if len(b) < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(b)
		b = b[4:]
		return v, true
	}
	str := func() (string, bool) {
		n, ok := u32()
		if !ok || int64(n) > int64(len(b)) {
			return "", false
		}
		v := string(b[:n])
		b = b[n:]
		return v, true
	}
	typ, ok1 := u32()
	mime, ok2 := str()
	desc, ok3 := str()
	w, ok4 := u32()
	h, ok5 := u32()
	_, ok6 := u32() // depth
	_, ok7 := u32() // colours
	n, ok8 := u32()
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8) || int64(n) > int64(len(b)) {
		return nil
	}
	if typ > 255 {
		typ = 0
	}
	pic := Picture{Type: PictureType(typ), MIME: strings.ToLower(mime), Description: strings.ToValidUTF8(desc, "\uFFFD"), Data: b[:n]}
	if w <= 1<<20 && h <= 1<<20 {
		pic.Width, pic.Height = int(w), int(h)
	}
	if pic.MIME == "-->" {
		return nil
	}
	return s.picture(p, pic)
}

// streamInfo returns the sample rate and total samples of a STREAMINFO
// block body.
func streamInfo(b []byte) (rate, samples int64) {
	if len(b) < 18 {
		return 0, 0
	}
	v := binary.BigEndian.Uint64(b[10:])
	return int64(v >> 44), int64(v & (1<<36 - 1))
}

// readFLAC reads the metadata blocks of a native FLAC stream at off.
func (s *state) readFLAC(off int64) error {
	s.format = FormatFLAC
	if s.lay != nil {
		s.lay.flac = &flacLayout{start: off}
	}
	p := &part{source: SourceVorbis}
	// Vorbis comments outrank an ID3v2 tag in front of the stream.
	s.parts = append([]*part{p}, s.parts...)
	pos := off + 4
	for i := 0; ; i++ {
		if i > s.opt.MaxFields+s.opt.MaxPictures+1024 {
			return fmt.Errorf("%w: too many FLAC metadata blocks", ErrTooLarge)
		}
		h, err := s.readFree(pos, 4)
		if err != nil {
			return err
		}
		typ, last := h[0]&0x7F, h[0]&0x80 != 0
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		pos += 4
		if s.lay != nil {
			s.lay.flac.blocks = append(s.lay.flac.blocks, flacBlock{typ: typ, off: pos, n: n})
			s.lay.flac.end = pos + n
		}
		switch {
		case typ == 0:
			b, err := s.read(pos, n)
			if err != nil {
				return err
			}
			if rate, samples := streamInfo(b); rate > 0 {
				s.duration = media.ToDuration(samples, rate)
			}
		case typ == 4:
			b, err := s.read(pos, n)
			if err != nil {
				return err
			}
			if err := s.vorbisComments(p, b); err != nil {
				return err
			}
		case typ == 6 && !s.opt.SkipPictures:
			b, err := s.read(pos, n)
			if err != nil {
				return err
			}
			if err := s.flacPicture(p, b); err != nil {
				return err
			}
		case typ == 127:
			return fmt.Errorf("%w: invalid FLAC metadata block", ErrFormat)
		}
		pos += n
		if last {
			return nil
		}
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
