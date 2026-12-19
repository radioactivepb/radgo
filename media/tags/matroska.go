package tags

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
)

// Matroska element IDs.
const (
	mkvEBML          = 0x1A45DFA3
	mkvSegment       = 0x18538067
	mkvSeekHead      = 0x114D9B74
	mkvSeek          = 0x4DBB
	mkvSeekID        = 0x53AB
	mkvSeekPosition  = 0x53AC
	mkvInfo          = 0x1549A966
	mkvTimestampScal = 0x2AD7B1
	mkvDuration      = 0x4489
	mkvTitle         = 0x7BA9
	mkvTracks        = 0x1654AE6B
	mkvCluster       = 0x1F43B675
	mkvTags          = 0x1254C367
	mkvTag           = 0x7373
	mkvTargets       = 0x63C0
	mkvTargetTypeVal = 0x68CA
	mkvTagTrackUID   = 0x63C5
	mkvTagEditionUID = 0x63C9
	mkvTagChapterUID = 0x63C4
	mkvTagAttachUID  = 0x63C6
	mkvSimpleTag     = 0x67C8
	mkvTagName       = 0x45A3
	mkvTagString     = 0x4487
	mkvAttachments   = 0x1941A469
	mkvAttachedFile  = 0x61A7
	mkvFileDesc      = 0x467E
	mkvFileName      = 0x466E
	mkvFileMIME      = 0x4660
	mkvFileData      = 0x465C
)

// ebml is an element header.
type ebml struct {
	id         uint32
	start, end int64 // payload; end is -1 for an unknown size
}

// vint decodes an EBML variable-length integer; id keeps the marker bit.
func vint(b []byte, id bool) (v uint64, n int, ok bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	n = 1
	for m := byte(0x80); b[0]&m == 0; m >>= 1 {
		n++
	}
	if len(b) < n || (id && n > 4) {
		return 0, 0, false
	}
	v = uint64(b[0])
	if !id {
		v &= 0xFF >> n
	}
	allOnes := v == uint64(0xFF>>n)
	for _, c := range b[1:n] {
		v = v<<8 | uint64(c)
		allOnes = allOnes && c == 0xFF
	}
	if !id && allOnes {
		return math.MaxUint64, n, true // unknown size
	}
	return v, n, true
}

// header reads an element header at pos, within end.
func (s *state) header(pos, end int64) (ebml, error) {
	b, err := s.readFree(pos, min(12, end-pos))
	if err != nil {
		return ebml{}, err
	}
	id, n, ok := vint(b, true)
	if !ok {
		return ebml{}, fmt.Errorf("%w: bad EBML ID", ErrFormat)
	}
	size, m, ok := vint(b[n:], false)
	if !ok {
		return ebml{}, fmt.Errorf("%w: bad EBML size", ErrFormat)
	}
	e := ebml{id: uint32(id), start: pos + int64(n+m), end: -1}
	if size != math.MaxUint64 {
		if size > uint64(end-e.start) {
			return ebml{}, fmt.Errorf("%w: EBML element past its parent", ErrFormat)
		}
		e.end = e.start + int64(size)
	}
	return e, nil
}

// children parses the elements of an in-memory master element.
func children(b []byte) []ebml {
	var out []ebml
	for pos := 0; pos < len(b); {
		id, n, ok := vint(b[pos:], true)
		if !ok {
			break
		}
		size, m, ok := vint(b[pos+n:], false)
		if !ok || size > uint64(len(b)-pos-n-m) {
			break
		}
		st := int64(pos + n + m)
		out = append(out, ebml{id: uint32(id), start: st, end: st + int64(size)})
		pos = int(st) + int(size)
	}
	return out
}

func ebmlUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// readMatroska reads Info, Tags and Attachments of the first Segment.
func (s *state) readMatroska() error {
	s.format = FormatMatroska
	e, err := s.header(0, s.size)
	if err != nil {
		return err
	}
	if e.end < 0 {
		return fmt.Errorf("%w: EBML header of unknown size", ErrFormat)
	}
	seg, err := s.header(e.end, s.size)
	if err != nil {
		return err
	}
	if seg.id != mkvSegment {
		return fmt.Errorf("%w: no Segment", ErrFormat)
	}
	if seg.end < 0 {
		seg.end = s.size
	}
	p := &part{source: SourceMatroska}
	info := &part{source: sourceContainer}
	s.parts = append(s.parts, p, info)
	done := map[int64]bool{}
	var seeks, heads []int64
	// seekHead collects the Info, Tags and Attachments a SeekHead points
	// to, and, when nested is true, the further SeekHeads it points to
	// (a SeekHead placed after the Clusters is reachable only that way).
	seekHead := func(el ebml, nested bool) error {
		b, err := s.read(el.start, el.end-el.start)
		if err != nil {
			return err
		}
		for _, sk := range children(b) {
			if sk.id != mkvSeek {
				continue
			}
			var id, off uint64
			for _, c := range children(b[sk.start:sk.end]) {
				v := ebmlUint(b[sk.start:sk.end][c.start:c.end])
				switch c.id {
				case mkvSeekID:
					id = v
				case mkvSeekPosition:
					off = v
				}
			}
			if off >= uint64(seg.end-seg.start) {
				continue
			}
			switch {
			case (id == mkvInfo || id == mkvTags || id == mkvAttachments) && len(seeks) < 64:
				seeks = append(seeks, seg.start+int64(off))
			case id == mkvSeekHead && nested && len(heads) < 4:
				heads = append(heads, seg.start+int64(off))
			}
		}
		return nil
	}
	walked := 0
	for pos := seg.start; pos < seg.end; {
		if walked++; walked > 1<<16 {
			break
		}
		el, err := s.header(pos, seg.end)
		if err != nil {
			return err
		}
		if el.id == mkvCluster || el.end < 0 {
			break // media data: the rest is found through SeekHead
		}
		switch el.id {
		case mkvSeekHead:
			done[el.start] = true
			if err := seekHead(el, true); err != nil {
				return err
			}
		case mkvInfo, mkvTags, mkvAttachments:
			if !done[el.start] {
				done[el.start] = true
				if err := s.mkvElement(p, info, el); err != nil {
					return err
				}
			}
		}
		pos = el.end
	}
	for _, off := range heads {
		el, err := s.header(off, seg.end)
		if err != nil || el.end < 0 || el.id != mkvSeekHead || done[el.start] {
			continue // a stale SeekHead entry is not fatal
		}
		done[el.start] = true
		if err := seekHead(el, false); err != nil {
			return err
		}
	}
	for _, off := range seeks {
		el, err := s.header(off, seg.end)
		if err != nil || el.end < 0 || done[el.start] {
			continue // a stale SeekHead entry is not fatal
		}
		done[el.start] = true
		if err := s.mkvElement(p, info, el); err != nil {
			return err
		}
	}
	return nil
}

func (s *state) mkvElement(p, info *part, el ebml) error {
	switch el.id {
	case mkvInfo:
		b, err := s.read(el.start, el.end-el.start)
		if err != nil {
			return err
		}
		scale, dur := uint64(1000000), 0.0
		for _, c := range children(b) {
			v := b[c.start:c.end]
			switch c.id {
			case mkvTimestampScal:
				if x := ebmlUint(v); x > 0 {
					scale = x
				}
			case mkvDuration:
				switch len(v) {
				case 4:
					dur = float64(math.Float32frombits(binary.BigEndian.Uint32(v)))
				case 8:
					dur = math.Float64frombits(binary.BigEndian.Uint64(v))
				}
			case mkvTitle:
				info.add(kTitle, strings.ToValidUTF8(string(v), "\uFFFD"))
			}
		}
		if ns := dur * float64(scale); ns > 0 && ns < float64(math.MaxInt64) {
			s.duration = time.Duration(ns)
		}
	case mkvTags:
		b, err := s.read(el.start, el.end-el.start)
		if err != nil {
			return err
		}
		return s.mkvTags(p, b)
	case mkvAttachments:
		return s.mkvAttachments(p, el)
	}
	return nil
}

// mkvTags reads whole-file, album and track level tags. Tags at level 50
// or above (album) name the album when the file also has track level
// tags; in a file with one level only, they describe the file itself.
func (s *state) mkvTags(p *part, b []byte) error {
	type simple struct {
		level      uint64
		name, text string
	}
	var all []simple
	hasTrackLevel := false
	for _, tag := range children(b) {
		if tag.id != mkvTag {
			continue
		}
		tb := b[tag.start:tag.end]
		level, other := uint64(50), false
		for _, c := range children(tb) {
			if c.id != mkvTargets {
				continue
			}
			for _, t := range children(tb[c.start:c.end]) {
				switch t.id {
				case mkvTargetTypeVal:
					level = ebmlUint(tb[c.start:c.end][t.start:t.end])
				case mkvTagEditionUID, mkvTagChapterUID, mkvTagAttachUID:
					other = true
				}
			}
		}
		if other {
			continue
		}
		var walk func(b []byte, prefix string, depth int) error
		walk = func(b []byte, prefix string, depth int) error {
			if depth > maxDepth {
				return fmt.Errorf("%w: SimpleTag nesting too deep", ErrTooLarge)
			}
			for _, st := range children(b) {
				if st.id != mkvSimpleTag {
					continue
				}
				sb := b[st.start:st.end]
				var name, text string
				nested := false
				for _, c := range children(sb) {
					switch c.id {
					case mkvSimpleTag:
						nested = true
					case mkvTagName:
						name = strings.ToValidUTF8(string(sb[c.start:c.end]), "\uFFFD")
					case mkvTagString:
						text = strings.ToValidUTF8(string(sb[c.start:c.end]), "\uFFFD")
					}
				}
				// The joined key is built only when a field or a nested
				// SimpleTag needs it, and its bytes are charged to the
				// budget: a long TagName with many children must not be
				// copied once per child for free (#547).
				full := name
				if prefix != "" && (strings.TrimRight(text, "\x00") != "" || nested) {
					full = prefix + "/" + name
					if err := s.spend(int64(len(full))); err != nil {
						return err
					}
				}
				if err := s.field(SourceMatroska, full, text); err != nil {
					return err
				}
				if prefix == "" {
					all = append(all, simple{level, strings.ToUpper(name), text})
					if level < 50 {
						hasTrackLevel = true
					}
				}
				if nested {
					if err := walk(sb, full, depth+1); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err := walk(tb, "", 0); err != nil {
			return err
		}
	}
	for _, t := range all {
		k := mkvKeys[t.name]
		if hasTrackLevel && t.level >= 50 {
			switch t.name {
			case "TITLE":
				k = kAlbum
			case "ARTIST":
				k = kAlbumArtist
			case "PART_NUMBER":
				k = kDisc
			case "TOTAL_PARTS":
				k = kTrackTotal
			}
		}
		if k != "" {
			p.add(k, t.text)
		}
	}
	return nil
}

var mkvKeys = map[string]string{
	"TITLE": kTitle, "ARTIST": kArtist, "ALBUM": kAlbum, "ALBUM_ARTIST": kAlbumArtist,
	"ALBUMARTIST": kAlbumArtist, "COMPOSER": kComposer, "GENRE": kGenre, "COMMENT": kComment,
	"DESCRIPTION": kComment, "DATE_RELEASED": kDate, "DATE_RECORDED": kDate, "DATE": kDate,
	"PART_NUMBER": kTrack, "TRACK": kTrack, "TOTAL_PARTS": kTrackTotal, "DISC": kDisc,
	"REPLAYGAIN_GAIN": kRGTrackGain, "REPLAYGAIN_PEAK": kRGTrackPeak,
	"REPLAYGAIN_TRACK_GAIN": kRGTrackGain, "REPLAYGAIN_TRACK_PEAK": kRGTrackPeak,
	"REPLAYGAIN_ALBUM_GAIN": kRGAlbumGain, "REPLAYGAIN_ALBUM_PEAK": kRGAlbumPeak,
}

// mkvAttachments reads image attachments, loading only their headers
// and the data of images.
func (s *state) mkvAttachments(p *part, el ebml) error {
	if s.opt.SkipPictures {
		return nil
	}
	n := 0
	for pos := el.start; pos < el.end; {
		if n++; n > 1<<12 {
			return fmt.Errorf("%w: too many attachments", ErrTooLarge)
		}
		af, err := s.header(pos, el.end)
		if err != nil || af.end < 0 {
			return err
		}
		pos = af.end
		if af.id != mkvAttachedFile {
			continue
		}
		var name, mime, desc string
		var data ebml
		m := 0
		for q := af.start; q < af.end; {
			if m++; m > 64 {
				break
			}
			c, err := s.header(q, af.end)
			if err != nil || c.end < 0 {
				return err
			}
			q = c.end
			switch c.id {
			case mkvFileName, mkvFileMIME, mkvFileDesc:
				if c.end-c.start > 4096 {
					continue
				}
				b, err := s.read(c.start, c.end-c.start)
				if err != nil {
					return err
				}
				v := strings.ToValidUTF8(string(b), "\uFFFD")
				switch c.id {
				case mkvFileName:
					name = v
				case mkvFileMIME:
					mime = strings.ToLower(v)
				default:
					desc = v
				}
			case mkvFileData:
				data = c
			}
		}
		if !strings.HasPrefix(mime, "image/") || data.end <= data.start {
			continue
		}
		b, err := s.read(data.start, data.end-data.start)
		if err != nil {
			return err
		}
		typ := PictureOther
		ln := strings.ToLower(name)
		switch {
		case strings.HasPrefix(ln, "cover"), strings.HasPrefix(ln, "small_cover"):
			typ = PictureFrontCover
		}
		if desc == "" {
			desc = name
		}
		if err := s.picture(p, Picture{Type: typ, MIME: mime, Description: desc, Data: b}); err != nil {
			return err
		}
	}
	return nil
}
