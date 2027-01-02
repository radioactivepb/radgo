package tags

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/media"
)

// box is an MP4 box header.
type box struct {
	typ        string
	hdr        int64 // the box header
	start, end int64 // payload
}

// boxes lists the child boxes in [start, end), up to limit of them.
func (s *state) boxes(start, end int64, limit int) ([]box, error) {
	var out []box
	for pos := start; pos+8 <= end; {
		if len(out) >= limit {
			return nil, fmt.Errorf("%w: too many MP4 boxes", ErrTooLarge)
		}
		h, err := s.readFree(pos, 8)
		if err != nil {
			return nil, err
		}
		size := int64(binary.BigEndian.Uint32(h))
		b := box{typ: string(h[4:8]), hdr: pos, start: pos + 8}
		switch size {
		case 0:
			size = end - pos
		case 1:
			x, err := s.readFree(pos+8, 8)
			if err != nil {
				return nil, err
			}
			u := binary.BigEndian.Uint64(x)
			if u > uint64(end-pos) {
				return nil, fmt.Errorf("%w: MP4 box past its parent", ErrFormat)
			}
			size = int64(u)
			b.start += 8
		}
		if size < b.start-pos || size > end-pos {
			return nil, fmt.Errorf("%w: MP4 box size", ErrFormat)
		}
		b.end = pos + size
		out = append(out, b)
		pos = b.end
	}
	return out, nil
}

func findBox(bs []box, typ string) (box, bool) {
	for _, b := range bs {
		if b.typ == typ {
			return b, true
		}
	}
	return box{}, false
}

// readMP4 reads moov/mvhd and moov/udta/meta/ilst.
func (s *state) readMP4() error {
	s.format = FormatMP4
	top, err := s.boxes(0, s.size, 1<<16)
	if err != nil {
		return err
	}
	moov, ok := findBox(top, "moov")
	if !ok {
		return fmt.Errorf("%w: no moov box", ErrFormat)
	}
	kids, err := s.boxes(moov.start, moov.end, 1<<16)
	if err != nil {
		return err
	}
	var ml *mp4Layout
	if s.lay != nil {
		ml = &mp4Layout{moov: moov}
		s.lay.mp4 = ml
		for i, b := range top {
			switch b.typ {
			case "meta":
				ml.metas = append(ml.metas, b)
			case "meco": // more meta boxes
				if bs, err := s.boxes(b.start, b.end, 1<<10); err == nil {
					for _, m := range bs {
						if m.typ == "meta" {
							ml.metas = append(ml.metas, m)
						}
					}
				}
			}
			ml.fragmented = ml.fragmented || b.typ == "moof"
			if b == moov && i+1 < len(top) && (top[i+1].typ == "free" || top[i+1].typ == "skip") {
				ml.free = &top[i+1]
			}
		}
		_, mvex := findBox(kids, "mvex")
		ml.fragmented = ml.fragmented || mvex
	}
	if mvhd, ok := findBox(kids, "mvhd"); ok && mvhd.end-mvhd.start >= 32 {
		b, err := s.readFree(mvhd.start, 32)
		if err != nil {
			return err
		}
		var scale, dur int64
		if b[0] == 1 {
			scale = int64(binary.BigEndian.Uint32(b[20:]))
			dur = int64(binary.BigEndian.Uint64(b[24:]) & (1<<63 - 1))
		} else {
			scale = int64(binary.BigEndian.Uint32(b[12:]))
			dur = int64(binary.BigEndian.Uint32(b[16:]))
			if dur == 0xFFFFFFFF {
				dur = 0
			}
		}
		if scale > 0 {
			s.duration = media.ToDuration(dur, scale)
		}
	}
	p := &part{source: SourceMP4}
	s.parts = append(s.parts, p)
	udta, ok := findBox(kids, "udta")
	if !ok {
		return nil
	}
	kids, err = s.boxes(udta.start, udta.end, 1<<12)
	if err != nil {
		return err
	}
	meta, ok := findBox(kids, "meta")
	if !ok {
		return nil
	}
	// ISO meta is a full box (4 bytes of version and flags); QuickTime's
	// is not. Tell them apart by where the hdlr box sits.
	start := meta.start
	if h, err := s.readFree(start, min(12, meta.end-start)); err == nil && len(h) == 12 && string(h[8:12]) == "hdlr" {
		start += 4
	}
	kids, err = s.boxes(start, meta.end, 1<<12)
	if err != nil {
		return err
	}
	ilst, ok := findBox(kids, "ilst")
	if !ok {
		return nil
	}
	items, err := s.boxes(ilst.start, ilst.end, s.opt.MaxFields+s.opt.MaxPictures)
	if err != nil {
		return err
	}
	for _, it := range items {
		n := s.nfields
		bad, err := s.mp4Item(p, it)
		if err != nil {
			return err
		}
		if ml != nil && it.typ != "covr" {
			// An item none of whose values became a Field is kept
			// as it is; one only partly read cannot be rewritten.
			ml.bad = ml.bad || bad && s.nfields > n
			if s.nfields == n {
				ml.keep = append(ml.keep, it.hdr)
			}
		}
	}
	return nil
}

// mp4Keys maps ilst item types to canonical keys.
var mp4Keys = map[string]string{
	"\xa9nam": kTitle, "\xa9ART": kArtist, "aART": kAlbumArtist, "\xa9alb": kAlbum,
	"\xa9day": kDate, "\xa9gen": kGenre, "\xa9wrt": kComposer, "\xa9cmt": kComment,
}

// mp4Item reads an ilst item. It reports bad when part of the item
// could not be read: a value of a type it does not know, or a freeform
// item's name.
func (s *state) mp4Item(p *part, it box) (bad bool, err error) {
	if it.typ == "covr" && s.opt.SkipPictures {
		return false, nil
	}
	kids, err := s.boxes(it.start, it.end, 1<<10)
	if err != nil {
		return false, err
	}
	key := strings.ReplaceAll(latin1([]byte(it.typ)), "\u00a9", "©")
	if it.typ == "----" {
		var mean, name string
		for _, k := range kids {
			if (k.typ == "mean" || k.typ == "name") && k.end-k.start >= 4 && k.end-k.start <= 1024 {
				b, err := s.read(k.start+4, k.end-k.start-4)
				if err != nil {
					return false, err
				}
				if k.typ == "mean" {
					mean = string(b)
				} else {
					name = string(b)
				}
			}
		}
		bad = mean == "" || name == "" || strings.Contains(mean, ":") ||
			!utf8.ValidString(mean) || !utf8.ValidString(name)
		key = "----:" + strings.ToValidUTF8(mean, "") + ":" + strings.ToValidUTF8(name, "")
	}
	for _, k := range kids {
		if k.typ != "data" {
			continue
		}
		if k.end-k.start < 8 {
			bad = true
			continue
		}
		b, err := s.read(k.start, k.end-k.start)
		if err != nil {
			return false, err
		}
		typ := binary.BigEndian.Uint32(b) & 0xFFFFFF
		b = b[8:]
		if it.typ == "covr" {
			mime := ""
			switch typ {
			case 13:
				mime = "image/jpeg"
			case 14:
				mime = "image/png"
			case 27:
				mime = "image/bmp"
			}
			if err := s.picture(p, Picture{Type: PictureFrontCover, MIME: mime, Data: b}); err != nil {
				return false, err
			}
			continue
		}
		var v string
		switch {
		case typ == 1:
			v = string(b) // as stored; shown with U+FFFD below
		case typ == 2:
			u := make([]uint16, len(b)/2)
			for i := range u {
				u[i] = binary.BigEndian.Uint16(b[2*i:])
			}
			v = string(utf16.Decode(u))
		case it.typ == "trkn" || it.typ == "disk":
			if len(b) < 6 {
				bad = true
				continue
			}
			n, total := binary.BigEndian.Uint16(b[2:]), binary.BigEndian.Uint16(b[4:])
			v = strconv.Itoa(int(n))
			if total > 0 {
				v += "/" + strconv.Itoa(int(total))
			}
			if it.typ == "trkn" {
				p.add(kTrack, v)
			} else {
				p.add(kDisc, v)
			}
		case it.typ == "gnre":
			if len(b) < 2 {
				continue
			}
			n := int(binary.BigEndian.Uint16(b))
			if n < 1 || n > len(id3v1Genres) {
				bad = true
				continue
			}
			v = id3v1Genres[n-1]
			p.add(kGenre, v)
		case typ == 21 && len(b) >= 1 && len(b) <= 8: // signed big-endian integer
			var n int64
			for _, c := range b {
				n = n<<8 | int64(c)
			}
			n <<= 64 - 8*uint(len(b))
			n >>= 64 - 8*uint(len(b))
			v = strconv.FormatInt(n, 10)
		default:
			bad = true
			continue
		}
		record := s.field
		if typ == 1 {
			record = s.textField // Write keeps the stored bytes (#575)
		}
		if err := record(SourceMP4, key, v); err != nil {
			return false, err
		}
		if typ == 1 {
			v = strings.ToValidUTF8(v, "\uFFFD")
		}
		if k := mp4Keys[it.typ]; k != "" {
			p.add(k, v)
		}
		if strings.HasPrefix(key, "----:") {
			_, name, _ := strings.Cut(key[5:], ":")
			if k := txxxKey(name); k != "" {
				p.add(k, v)
			}
		}
	}
	return bad, nil
}
