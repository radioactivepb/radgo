package meta

import (
	"bytes"
	"encoding/binary"
)

// box is an ISO base media file format box.
type box struct {
	typ  string
	data []byte // payload
}

// boxes splits b into boxes, stopping at a malformed one.
func boxes(b []byte) []box {
	var out []box
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b))
		typ := string(b[4:8])
		hdr := uint64(8)
		switch size {
		case 0:
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return out
			}
			size, hdr = binary.BigEndian.Uint64(b[8:]), 16
		}
		if size < hdr || size > uint64(len(b)) {
			return out
		}
		out = append(out, box{typ, b[hdr:size]})
		b = b[size:]
	}
	return out
}

func find(bs []box, typ string) []byte {
	for _, b := range bs {
		if b.typ == typ {
			return b.data
		}
	}
	return nil
}

// readHEIF reads the Exif and XMP items and the ICC colour property of a
// HEIF (HEIC, AVIF) file.
func readHEIF(file []byte) (*Metadata, error) {
	top := boxes(file)
	ftyp := find(top, "ftyp")
	if len(ftyp) < 4 {
		return nil, ErrFormat
	}
	m := &Metadata{Format: "heif"}
	metaBox := find(top, "meta")
	if len(metaBox) < 4 {
		return m, nil
	}
	mb := boxes(metaBox[4:]) // full box: skip version and flags
	type item struct {
		typ, mime string
	}
	items := map[uint32]item{}
	if iinf := find(mb, "iinf"); len(iinf) >= 6 {
		rest := iinf[6:]
		if iinf[0] != 0 {
			if len(iinf) < 8 {
				rest = nil
			} else {
				rest = iinf[8:]
			}
		}
		for _, e := range boxes(rest) {
			if e.typ != "infe" || len(e.data) < 4 {
				continue
			}
			v, d := e.data[0], e.data[4:]
			var id uint32
			switch {
			case v == 2 && len(d) >= 8:
				id, d = uint32(binary.BigEndian.Uint16(d)), d[2:]
			case v == 3 && len(d) >= 10:
				id, d = binary.BigEndian.Uint32(d), d[4:]
			default:
				continue
			}
			d = d[2:] // protection index
			it := item{typ: string(d[:4])}
			d = d[4:]
			if i := bytes.IndexByte(d, 0); i >= 0 { // item name
				d = d[i+1:]
				if it.typ == "mime" {
					if j := bytes.IndexByte(d, 0); j >= 0 {
						it.mime = string(d[:j])
					} else {
						it.mime = string(d)
					}
				}
			}
			items[id] = it
		}
	}
	idat := find(mb, "idat")
	locs := parseIloc(find(mb, "iloc"))
	// itemSpans checks an item's extents and returns them as slices of
	// the file or idat, without copying, so that an item rejected on
	// its first bytes costs nothing more (#391).
	itemSpans := func(id uint32) (spans [][]byte, total int) {
		l, ok := locs[id]
		if !ok {
			return nil, 0
		}
		src := file
		if l.method == 1 {
			src = idat
		} else if l.method != 0 {
			return nil, 0
		}
		for _, e := range l.extents {
			o, n := l.base+e[0], e[1]
			if n == 0 && len(l.extents) == 1 {
				n = uint64(len(src)) - min(o, uint64(len(src)))
			}
			if o > uint64(len(src)) || n > uint64(len(src))-o || total+int(n) > 1<<26 {
				return nil, 0
			}
			spans = append(spans, src[o:o+n])
			total += int(n)
		}
		return spans, total
	}
	// itemData copies bytes [from, to) of an item's spans.
	itemData := func(spans [][]byte, from, to int) []byte {
		want := max(to-from, 0)
		out := make([]byte, 0, want)
		for _, sp := range spans {
			if len(out) == want {
				break
			}
			if from >= len(sp) {
				from -= len(sp)
				continue
			}
			sp = sp[from:]
			from = 0
			out = append(out, sp[:min(len(sp), want-len(out))]...)
		}
		return out
	}
	for id, it := range items {
		switch {
		case it.typ == "Exif" && m.EXIF == nil:
			spans, total := itemSpans(id)
			if total >= 4 {
				var hdr [4]byte
				copy(hdr[:], itemData(spans, 0, 4))
				off := uint64(binary.BigEndian.Uint32(hdr[:]))
				if 4+off <= uint64(total) {
					m.EXIF = bytes.TrimPrefix(itemData(spans, 4+int(off), total), []byte(sigExif))
				}
			}
		case it.typ == "mime" && (it.mime == "application/rdf+xml" || it.mime == "application/xmp+xml") && m.XMP == nil:
			if spans, total := itemSpans(id); total > 0 {
				m.XMP = itemData(spans, 0, total)
			}
		}
	}
	if iprp := find(mb, "iprp"); iprp != nil {
		for _, p := range boxes(find(boxes(iprp), "ipco")) {
			if p.typ == "colr" && len(p.data) > 4 && (string(p.data[:4]) == "prof" || string(p.data[:4]) == "rICC") {
				m.ICC = p.data[4:]
				break
			}
		}
	}
	return m, nil
}

type iloc struct {
	method  int
	base    uint64
	extents [][2]uint64 // offset, length
}

func parseIloc(d []byte) map[uint32]iloc {
	out := map[uint32]iloc{}
	if len(d) < 8 {
		return out
	}
	v := d[0]
	offSize, lenSize := int(d[4]>>4), int(d[4]&15)
	baseSize, idxSize := int(d[5]>>4), int(d[5]&15)
	d = d[6:]
	if v < 1 {
		idxSize = 0
	}
	get := func(n int) (uint64, bool) {
		if n != 0 && n != 4 && n != 8 || len(d) < n {
			return 0, false
		}
		var x uint64
		for _, c := range d[:n] {
			x = x<<8 | uint64(c)
		}
		d = d[n:]
		return x, true
	}
	var count uint64
	var ok bool
	if v < 2 {
		count, ok = get2(&d)
	} else {
		count, ok = get(4)
	}
	if !ok {
		return out
	}
	for range count {
		var id uint64
		if v < 2 {
			id, ok = get2(&d)
		} else {
			id, ok = get(4)
		}
		if !ok {
			return out
		}
		var l iloc
		if v >= 1 {
			cm, ok := get2(&d)
			if !ok {
				return out
			}
			l.method = int(cm & 15)
		}
		if _, ok := get2(&d); !ok { // data reference index
			return out
		}
		if l.base, ok = get(baseSize); !ok {
			return out
		}
		n, ok := get2(&d)
		if !ok {
			return out
		}
		// Each extent reads idxSize+offSize+lenSize bytes. When that is
		// zero an extent consumes no input, so more than one is
		// malformed; otherwise the count must fit in what is left.
		// Without this, 2 bytes of count could append 65535 extents.
		if per := uint64(idxSize + offSize + lenSize); per == 0 && n > 1 || n*per > uint64(len(d)) {
			return out
		}
		for range n {
			if idxSize > 0 {
				if _, ok := get(idxSize); !ok {
					return out
				}
			}
			o, ok1 := get(offSize)
			ln, ok2 := get(lenSize)
			if !ok1 || !ok2 {
				return out
			}
			l.extents = append(l.extents, [2]uint64{o, ln})
		}
		out[uint32(id)] = l
	}
	return out
}

func get2(d *[]byte) (uint64, bool) {
	if len(*d) < 2 {
		return 0, false
	}
	x := binary.BigEndian.Uint16(*d)
	*d = (*d)[2:]
	return uint64(x), true
}
