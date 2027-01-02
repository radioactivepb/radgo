package mpegts

import (
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/annexb"
	"git.radon.win/radon/radgo/radlib/media/internal/mpegvideo"
)

// program is one program of a transport stream.
type program struct {
	number, pid int
	entries     []entry // of its map table
	read        bool
}

type entry struct {
	streamType  byte
	pid         int
	descriptors []byte
}

// section gathers a table section, which can span packets.
type section struct {
	b    []byte
	open bool
}

// add takes the payload of a packet and returns a whole section with a right
// checksum, or nil.
func (s *section) add(payload []byte, start bool) []byte {
	if start {
		if len(payload) < 1 || 1+int(payload[0]) >= len(payload) {
			return nil
		}
		payload = payload[1+int(payload[0]):]
		s.b, s.open = s.b[:0], true
	}
	if !s.open {
		return nil
	}
	s.b = append(s.b, payload...)
	if len(s.b) < 3 {
		return nil
	}
	n := 3 + (int(s.b[1]&15)<<8 | int(s.b[2]))
	if len(s.b) < n {
		return nil
	}
	s.open = false
	if n < 12 || crc32(s.b[:n]) != 0 {
		return nil
	}
	return s.b[:n]
}

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc32 is the checksum of table sections; over a section with its checksum
// it is 0.
func crc32(b []byte) uint32 {
	c := ^uint32(0)
	for _, v := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^v]
	}
	return c
}

// tables reads the program table and the map tables, and picks a program.
func (rd *Reader) tables(want int, limit int64) (*program, error) {
	var pat section
	var programs []*program
	maps := map[int]*section{}
	left := -1 // programs whose map is still to come
	for left != 0 && rd.in.pos()-rd.begin < limit {
		b, _, err := rd.packet()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		pid := int(b[1]&0x1f)<<8 | int(b[2])
		payload, _, _ := split(b)
		if payload == nil || b[3]&0xc0 != 0 {
			continue
		}
		switch {
		case pid == 0 && programs == nil:
			s := pat.add(payload, b[1]&0x40 != 0)
			if s == nil || s[0] != 0 {
				continue
			}
			for p := s[8 : len(s)-4]; len(p) >= 4 && len(programs) < maxPrograms; p = p[4:] {
				number := int(p[0])<<8 | int(p[1])
				if number == 0 || want != 0 && number != want {
					continue
				}
				pr := &program{number: number, pid: int(p[2]&0x1f)<<8 | int(p[3])}
				programs = append(programs, pr)
				maps[pr.pid] = &section{}
			}
			if programs == nil {
				return nil, fmt.Errorf("%w: no such program", ErrFormat)
			}
			left = len(programs)
		case maps[pid] != nil:
			s := maps[pid].add(payload, b[1]&0x40 != 0)
			if s == nil || s[0] != 2 {
				continue
			}
			number := int(s[3])<<8 | int(s[4])
			for _, pr := range programs {
				if pr.pid == pid && pr.number == number && !pr.read {
					pr.entries, pr.read = parseMap(s), true
					left--
				}
			}
		}
	}
	var first *program
	for _, pr := range programs {
		if !pr.read || len(pr.entries) == 0 {
			continue
		}
		if first == nil {
			first = pr
		}
		for _, e := range pr.entries {
			switch e.streamType {
			case 0x01, 0x02, 0x10, 0x1b, 0x24:
				return pr, nil
			}
		}
	}
	if first == nil {
		return nil, fmt.Errorf("%w: no program map table", ErrFormat)
	}
	return first, nil
}

// parseMap reads the streams of a program map section.
func parseMap(s []byte) (out []entry) {
	b := s[8 : len(s)-4]
	if len(b) < 4 {
		return nil
	}
	n := int(b[2]&15)<<8 | int(b[3])
	if 4+n > len(b) {
		return nil
	}
	b = b[4+n:]
	for len(b) >= 5 && len(out) < maxStreams {
		n := int(b[3]&15)<<8 | int(b[4])
		if 5+n > len(b) {
			break
		}
		out = append(out, entry{b[0], int(b[1]&0x1f)<<8 | int(b[2]), append([]byte(nil), b[5:5+n]...)})
		b = b[5+n:]
	}
	return out
}

// describe returns the kind of an entry's stream and the track that it
// makes.
func describe(e entry) (streamKind, media.Track) {
	var t media.Track
	var registration string
	has := map[byte]bool{}
	for d := e.descriptors; len(d) >= 2 && 2+int(d[1]) <= len(d); d = d[2+int(d[1]):] {
		tag, body := d[0], d[2:2+int(d[1])]
		has[tag] = true
		switch {
		case tag == 0x05 && len(body) >= 4:
			registration = string(body[:4])
		case (tag == 0x0a || tag == 0x56 || tag == 0x59) && len(body) >= 3:
			if l := body[:3]; isLanguage(l) {
				t.Language = string(l)
			}
		}
	}
	video := func(k streamKind, codec string) (streamKind, media.Track) {
		t.Kind, t.Codec = media.KindVideo, codec
		return k, t
	}
	audio := func(k streamKind, codec string) (streamKind, media.Track) {
		t.Kind, t.Codec = media.KindAudio, codec
		return k, t
	}
	other := func(kind media.Kind, codec string) (streamKind, media.Track) {
		t.Kind, t.Codec = kind, codec
		return kindOther, t
	}
	switch e.streamType {
	case 0x01:
		return video(kindMPEGVideo, media.CodecMPEG1)
	case 0x02:
		return video(kindMPEGVideo, media.CodecMPEG2)
	case 0x10:
		return video(kindOther, media.CodecMPEG4)
	case 0x1b:
		return video(kindAVC, media.CodecH264)
	case 0x24:
		return video(kindHEVC, media.CodecH265)
	case 0xea:
		return video(kindOther, "vc1")
	case 0x03, 0x04:
		return audio(kindMPEGAudio, media.CodecMP3)
	case 0x0f:
		return audio(kindADTS, media.CodecAAC)
	case 0x11:
		return audio(kindOther, "latm")
	case 0x81:
		return audio(kindAC3, media.CodecAC3)
	case 0x87:
		return audio(kindAC3, media.CodecEAC3)
	case 0x80:
		return audio(kindOther, "pcm_bluray")
	case 0x82, 0x85, 0x86:
		return audio(kindOther, media.CodecDTS)
	case 0x90:
		return other(media.KindSubtitle, media.CodecPGS)
	}
	switch {
	case registration == "AC-3" || has[0x6a]:
		return audio(kindAC3, media.CodecAC3)
	case registration == "EAC3" || has[0x7a]:
		return audio(kindAC3, media.CodecEAC3)
	case registration == "HEVC":
		return video(kindHEVC, media.CodecH265)
	case registration == "DTS1" || registration == "DTS2" || registration == "DTS3" || has[0x7b]:
		return audio(kindOther, media.CodecDTS)
	case registration == "Opus":
		return audio(kindOther, media.CodecOpus)
	case has[0x59]:
		if s := services(kindDVBSub, e.descriptors); len(s) > 0 {
			t.Language, t.CodecPrivate = s[0].language, s[0].setup
		}
		t.Kind, t.Codec = media.KindSubtitle, media.CodecDVBSub
		return kindDVBSub, t
	case has[0x56]:
		if s := services(kindTeletext, e.descriptors); len(s) > 0 {
			t.Language, t.CodecPrivate = s[0].language, s[0].setup
		}
		t.Kind, t.Codec = media.KindSubtitle, media.CodecTeletext
		return kindTeletext, t
	}
	return other(media.KindData, fmt.Sprintf("mpegts:0x%02x", e.streamType))
}

// service is one subtitle service of a DVB subtitle stream, or one subtitle
// page of a teletext stream, as its descriptor has it.
type service struct {
	language string
	setup    []byte // media.Track's CodecPrivate
}

// maxServices bounds the services that one stream makes tracks of.
const maxServices = 16

// services reads the subtitling or teletext descriptors of a stream: for each
// DVB service its language, type, composition page and ancillary page; for
// each teletext page with subtitles its language, type and number.
func services(kind streamKind, descriptors []byte) (out []service) {
	tag, size := byte(0x59), 8
	if kind == kindTeletext {
		tag, size = 0x56, 5
	}
	for d := descriptors; len(d) >= 2 && 2+int(d[1]) <= len(d); d = d[2+int(d[1]):] {
		if d[0] != tag {
			continue
		}
		for b := d[2 : 2+int(d[1])]; len(b) >= size && len(out) < maxServices; b = b[size:] {
			var s service
			if kind == kindDVBSub {
				s.setup = []byte{b[4], b[5], b[6], b[7], b[3]}
			} else {
				// Types 2 and 5 are subtitles, the latter for the
				// hard of hearing.
				if t := b[3] >> 3; t != 2 && t != 5 {
					continue
				}
				s.setup = []byte{b[3], b[4]}
			}
			if isLanguage(b[:3]) {
				s.language = string(b[:3])
			}
			out = append(out, s)
		}
	}
	return out
}

func isLanguage(b []byte) bool {
	for _, c := range b {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// addStreams makes the tracks of a program's streams.
func (rd *Reader) addStreams(pr *program) {
	var have [media.KindData + 1]bool
	for _, e := range pr.entries {
		if rd.streams[e.pid] != nil || e.pid == 0 || e.pid == 0x1fff || e.pid == pr.pid {
			continue
		}
		kind, t := describe(e)
		t.ID, t.Timescale = e.pid, clock
		if t.Kind == media.KindVideo || t.Kind == media.KindAudio {
			t.Default = !have[t.Kind]
			have[t.Kind] = true
		}
		s := &stream{pid: e.pid, idx: len(rd.tracks), kind: kind, cc: -1}
		switch kind {
		case kindDVBSub, kindTeletext:
			s.ready = true
		case kindAVC, kindHEVC:
			s.annex = &annexb.Stream{HEVC: kind == kindHEVC}
		case kindMPEGVideo:
			s.video = &mpegvideo.Splitter{MaxPicture: rd.maxPacket}
		case kindOther:
			s.ready = true
		}
		rd.streams[e.pid] = s
		rd.order = append(rd.order, s)
		rd.tracks = append(rd.tracks, t)
		// One stream can carry several services: each further one is a
		// track of its own, and gets the stream's packets too.
		if kind == kindDVBSub || kind == kindTeletext {
			for i, other := range services(kind, e.descriptors) {
				if i == 0 {
					continue
				}
				t.ID, t.Language, t.CodecPrivate = e.pid|i<<16, other.language, other.setup
				s.also = append(s.also, t.ID)
				rd.tracks = append(rd.tracks, t)
			}
		}
	}
}
