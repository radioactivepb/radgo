package tags

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// readAPE reads an APEv2 (or APEv1) tag whose footer ends at end and
// returns where the tag starts, or end when there is none.
func (s *state) readAPE(end int64) (int64, error) {
	if end < 32 {
		return end, nil
	}
	f, err := s.readFree(end-32, 32)
	if err != nil {
		return 0, err
	}
	if string(f[:8]) != "APETAGEX" {
		return end, nil
	}
	ver := binary.LittleEndian.Uint32(f[8:])
	size := int64(binary.LittleEndian.Uint32(f[12:])) // items + footer
	count := int64(binary.LittleEndian.Uint32(f[16:]))
	flags := binary.LittleEndian.Uint32(f[20:])
	if size < 32 || size > end {
		return 0, fmt.Errorf("%w: APEv2 tag size", ErrFormat)
	}
	start := end - size
	if ver >= 2000 && flags&(1<<31) != 0 { // has a 32-byte header
		start -= 32
		if start < 0 {
			return 0, fmt.Errorf("%w: APEv2 tag size", ErrFormat)
		}
	}
	items, err := s.read(end-size, size-32)
	if err != nil {
		return 0, err
	}
	if count > int64(len(items))/9 {
		return 0, fmt.Errorf("%w: APEv2 item count", ErrFormat)
	}
	p := &part{source: SourceAPEv2}
	s.parts = append(s.parts, p)
	if s.lay != nil {
		s.lay.ape = &apeLayout{start: start, end: end}
	}
	i := int64(0)
	for ; i < count && len(items) >= 9; i++ {
		n := int64(binary.LittleEndian.Uint32(items))
		iflags := binary.LittleEndian.Uint32(items[4:])
		items = items[8:]
		k := bytes.IndexByte(items, 0)
		if k < 0 || n > int64(len(items)-k-1) {
			break
		}
		key := string(items[:k])
		val := items[k+1 : k+1+int(n)]
		items = items[k+1+int(n):]
		if s.lay != nil {
			s.lay.ape.items = append(s.lay.ape.items, apeRaw{key: key, flags: iflags, val: val})
		}
		if err := s.apeItem(p, key, (iflags>>1)&3, val); err != nil {
			return 0, err
		}
	}
	if s.lay != nil {
		s.lay.ape.clean = i == count && len(items) == 0 // no item past the count
	}
	return start, nil
}

func (s *state) apeItem(p *part, key string, kind uint32, val []byte) error {
	lk := strings.ToLower(key)
	switch kind {
	case 0: // UTF-8 text, values separated by NUL
		for _, raw := range strings.Split(string(val), "\x00") {
			if err := s.textField(SourceAPEv2, key, raw); err != nil {
				return err
			}
			v := strings.ToValidUTF8(raw, "\uFFFD")
			if k := apeKeys[lk]; k != "" {
				p.add(k, v)
			}
		}
	case 1: // binary
		if !strings.HasPrefix(lk, "cover art (") {
			return nil
		}
		desc, data, ok := bytes.Cut(val, []byte{0})
		if !ok {
			return nil
		}
		typ := PictureOther
		switch lk {
		case "cover art (front)":
			typ = PictureFrontCover
		case "cover art (back)":
			typ = PictureBackCover
		}
		return s.picture(p, Picture{Type: typ, Description: strings.ToValidUTF8(string(desc), "\uFFFD"), Data: data})
	}
	return nil
}

var apeKeys = map[string]string{
	"title": kTitle, "artist": kArtist, "album": kAlbum, "album artist": kAlbumArtist,
	"albumartist": kAlbumArtist, "composer": kComposer, "genre": kGenre, "comment": kComment,
	"year": kDate, "track": kTrack, "disc": kDisc,
	"replaygain_track_gain": kRGTrackGain, "replaygain_track_peak": kRGTrackPeak,
	"replaygain_album_gain": kRGAlbumGain, "replaygain_album_peak": kRGAlbumPeak,
}
