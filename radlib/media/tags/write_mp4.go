package tags

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// mp4Layout is where the tags of an MP4 file are.
type mp4Layout struct {
	moov       box
	free       *box    // a free or skip box right after moov
	metas      []box   // the meta boxes outside moov
	fragmented bool    // moof boxes or moov/mvex
	bad        bool    // an ilst item only partly read
	keep       []int64 // ilst items (header offsets) Read made no Field of
}

// mp4IntItems are the ilst items stored as integers (data type 21,
// signed big-endian), by their width in bytes.
var mp4IntItems = map[string]int{
	"cpil": 1, "pgap": 1, "pcst": 1, "hdvd": 1, "stik": 1, "rtng": 1, "akID": 1, "shwm": 1,
	"tmpo": 2, "\xa9mvi": 2, "\xa9mvc": 2, "tves": 4, "tvsn": 4, "sfID": 4, "atID": 4, "cnID": 4, "geID": 4, "cmID": 4, "plID": 8,
}

// mp4Type returns the ilst item type of a Field key: four Latin-1
// characters ("©nam"), or "----" for a freeform "----:mean:name" key.
// It takes any Latin-1 character, control characters too, since Read
// makes a key of any item type a file holds; keyOK is stricter for keys
// a caller adds.
func mp4Type(key string) (string, bool) {
	if strings.HasPrefix(key, "----:") {
		mean, name, ok := strings.Cut(key[5:], ":")
		return "----", ok && mean != "" && name != ""
	}
	b := make([]byte, 0, 4)
	for _, r := range key {
		if r > 0xFF || len(b) == 4 {
			return "", false
		}
		b = append(b, byte(r))
	}
	return string(b), len(b) == 4
}

// mp4Family is the iTunes ilst naming.
func mp4Family() *family {
	names := [gDate + 1]string{gTitle: "©nam", gArtist: "©ART", gAlbum: "©alb", gAlbumArtist: "aART",
		gComposer: "©wrt", gGenre: "©gen", gComment: "©cmt", gDate: "©day"}
	nums := func(g int, n, total int) []Field {
		key := "trkn"
		if g == gDisc {
			key = "disk"
		}
		if v := numText(n, total); v != "" {
			return []Field{{Key: key, Value: v}}
		}
		return nil
	}
	return &family{
		has: func(src string) bool { return src == SourceMP4 },
		canon: func(key, val string) (string, string) {
			switch key {
			case "trkn":
				return kTrack, val
			case "disk":
				return kDisc, val
			case "gnre":
				return kGenre, val
			}
			if strings.HasPrefix(key, "----:") {
				_, name, _ := strings.Cut(key[5:], ":")
				return txxxKey(name), val
			}
			typ, _ := mp4Type(key)
			return mp4Keys[typ], val
		},
		emit: simpleEmit(names, nums, func(name string) string { return "----:com.apple.iTunes:" + name }),
		keyOK: func(key string) bool {
			_, ok := mp4Type(key)
			return ok && !strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 })
		},
		name: "n MP4 item",
	}
}

// mp4Box encodes a box.
func mp4Box(typ string, body ...[]byte) []byte {
	n := 8
	for _, b := range body {
		n += len(b)
	}
	out := make([]byte, 0, n)
	out = binary.BigEndian.AppendUint32(out, uint32(n))
	out = append(out, typ...)
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

// mp4Data encodes a data box of the given type.
func mp4Data(typ uint32, v []byte) []byte {
	return mp4Box("data", binary.BigEndian.AppendUint32(nil, typ), []byte{0, 0, 0, 0}, v)
}

// mp4Value encodes the data of one value of an item.
func mp4Value(typ, key, v string) ([]byte, error) {
	bad := func() ([]byte, error) {
		return nil, fmt.Errorf("%w: %q is not a valid %s value", ErrInvalid, v, key)
	}
	switch typ {
	case "trkn", "disk":
		ns, ts, _ := strings.Cut(v, "/")
		n, err1 := strconv.Atoi(strings.TrimSpace(ns))
		t := 0
		var err2 error
		if ts != "" {
			t, err2 = strconv.Atoi(strings.TrimSpace(ts))
		}
		if err1 != nil || err2 != nil || n < 0 || n > 0xFFFF || t < 0 || t > 0xFFFF {
			return bad()
		}
		b := []byte{0, 0, byte(n >> 8), byte(n), byte(t >> 8), byte(t)}
		if typ == "trkn" {
			b = append(b, 0, 0)
		}
		return mp4Data(0, b), nil
	case "gnre":
		for i, g := range id3v1Genres {
			if g == v {
				return mp4Data(0, []byte{byte((i + 1) >> 8), byte(i + 1)}), nil
			}
		}
		return bad()
	}
	if width := mp4IntItems[typ]; width > 0 {
		// Signed, as Read decodes type 21: 200 in one byte would
		// read back as -56.
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || width < 8 && (n < -1<<(8*width-1) || n >= 1<<(8*width-1)) {
			return bad()
		}
		b := binary.BigEndian.AppendUint64(nil, uint64(n))
		return mp4Data(21, b[8-width:]), nil
	}
	return mp4Data(1, []byte(v)), nil
}

// ilst builds the items: those Read made no Field of as they were
// (unless a Field of the same key replaces them), the Fields, then the
// pictures.
// old is the moov box, which starts at offset base of the file, and
// items the old items, by their offsets in it.
func (w *writer) ilst(old []byte, base int64, items []box) ([]byte, error) {
	fields, err := w.fields(mp4Family(), true)
	if err != nil {
		return nil, err
	}
	fields = w.stored(fields)
	// One item per key, its values as data boxes, in the order the
	// keys come.
	var keys []string
	vals := map[string][][]byte{}
	written := map[string]bool{} // item types, and "----:mean:name" keys
	for _, f := range fields {
		typ, ok := mp4Type(f.Key)
		if !ok {
			// keyOK checks a caller's keys and Read makes only
			// keys mp4Type takes, so this is a bug; never write an
			// item with no type.
			return nil, fmt.Errorf("%w: %q is not an MP4 item key", ErrInvalid, f.Key)
		}
		if typ == "gnre" {
			if _, err := mp4Value(typ, f.Key, f.Value); err != nil {
				typ, f.Key = "\xa9gen", "©gen" // not an ID3v1 genre
			}
		}
		d, err := mp4Value(typ, f.Key, f.Value)
		if err != nil {
			return nil, err
		}
		if _, ok := vals[f.Key]; !ok {
			keys = append(keys, f.Key)
		}
		vals[f.Key] = append(vals[f.Key], d)
		if typ == "----" {
			written[f.Key] = true
		} else {
			written[typ] = true
		}
	}
	keep := map[int64]bool{}
	for _, off := range w.lay.mp4.keep {
		keep[off] = true
	}
	var out []byte
	for _, it := range items {
		if it.typ == "covr" && w.keepPics || it.typ != "covr" && keep[base+it.hdr] && !written[mp4RawKey(old, it)] {
			n := len(out)
			out = append(out, old[it.hdr:it.end]...)
			if binary.BigEndian.Uint32(out[n:]) == 0 {
				// Sized to the end of ilst: give its size, as
				// items may follow it now.
				binary.BigEndian.PutUint32(out[n:], uint32(it.end-it.hdr))
			}
		}
	}
	for _, k := range keys {
		typ, _ := mp4Type(k)
		body := vals[k]
		if typ == "----" {
			mean, name, _ := strings.Cut(k[5:], ":")
			body = append([][]byte{mp4Box("mean", []byte{0, 0, 0, 0}, []byte(mean)),
				mp4Box("name", []byte{0, 0, 0, 0}, []byte(name))}, body...)
		}
		out = append(out, mp4Box(typ, body...)...)
	}
	if pics := w.pictures(); len(pics) > 0 {
		var body [][]byte
		for _, p := range pics {
			if err := checkPicture(&p); err != nil {
				return nil, err
			}
			typ := uint32(0)
			switch p.MIME {
			case "image/jpeg":
				typ = 13
			case "image/png":
				typ = 14
			case "image/bmp":
				typ = 27
			}
			body = append(body, mp4Data(typ, p.Data))
		}
		out = append(out, mp4Box("covr", body...)...)
	}
	if int64(len(out)) > 1<<32-1-8 {
		return nil, fmt.Errorf("%w: MP4 tags over 4 GiB", ErrInvalid)
	}
	return mp4Box("ilst", out), nil
}

// mp4RawKey is the item type of the ilst item it in old, or for a
// freeform item its "----:mean:name" key.
func mp4RawKey(old []byte, it box) string {
	if it.typ != "----" {
		return it.typ
	}
	var mean, name string
	for p := it.start; p+8 <= it.end; {
		n := int64(binary.BigEndian.Uint32(old[p:]))
		if n < 8 || n > it.end-p {
			break
		}
		if n >= 12 {
			switch string(old[p+4 : p+8]) {
			case "mean":
				mean = string(old[p+12 : p+n])
			case "name":
				name = string(old[p+12 : p+n])
			}
		}
		p += n
	}
	return "----:" + mean + ":" + name
}

// mp4Free is a free box of n bytes in all (8 <= n <= 16 MiB or so:
// padding or slack, never a free box of the file).
func mp4Free(n int64) []byte {
	b := make([]byte, n)
	binary.BigEndian.PutUint32(b, uint32(n))
	copy(b[4:], "free")
	return b
}

// mp4 builds the edits of an MP4 file: the new moov box (or the new
// ilst when it fits in the space of the old one and the free boxes after
// it) and, when data moves, the top-level meta boxes that say where it
// is, in the order they are in the file.
func (w *writer) mp4() ([]edit, error) {
	ml := w.lay.mp4
	switch {
	case ml.fragmented:
		return nil, fmt.Errorf("%w: fragmented MP4 (moof boxes)", ErrWriteUnsupported)
	case ml.bad:
		return nil, fmt.Errorf("%w: MP4 item with values that cannot be read", ErrFormat)
	}
	base := ml.moov.hdr
	mv, err := w.load(base, ml.moov.end-base)
	if err != nil {
		return nil, err
	}
	// Parse the moov copy; offsets are in it, but the ilst items are
	// matched with the file's by base.
	ms := newState(bytes.NewReader(mv), int64(len(mv)), nil)
	sub := func(b box, limit int) ([]box, error) { return ms.boxes(b.start, b.end, limit) }
	moov := box{typ: "moov", hdr: 0, start: ml.moov.start - base, end: int64(len(mv))}
	kids, err := sub(moov, 1<<16)
	if err != nil {
		return nil, err
	}
	anc := []box{moov} // boxes whose size changes with the tags
	var items []box
	var rs, re int64 // the range replaced
	var wrap func(ilst []byte) []byte
	hdlr := mp4Box("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	// A box is added at the end of its parent only where Read finds
	// it there: when the parent's children fill it exactly, none of
	// them sized "to the end".
	tiled := func(bs []box, start, end int64) error {
		last := start
		for _, b := range bs {
			if binary.BigEndian.Uint32(mv[b.hdr:]) == 0 {
				return fmt.Errorf("%w: MP4 box sized to the end of its parent", ErrWriteUnsupported)
			}
			last = b.end
		}
		if last != end {
			return fmt.Errorf("%w: stray bytes in an MP4 box", ErrFormat)
		}
		return nil
	}
	udta, ok := findBox(kids, "udta")
	if !ok {
		if err := tiled(kids, moov.start, moov.end); err != nil {
			return nil, err
		}
		rs, re = moov.end, moov.end
		wrap = func(ilst []byte) []byte { return mp4Box("udta", mp4Box("meta", make([]byte, 4), hdlr, ilst)) }
	} else {
		anc = append(anc, udta)
		uk, err := sub(udta, 1<<12)
		if err != nil {
			return nil, err
		}
		meta, ok := findBox(uk, "meta")
		if !ok {
			// QuickTime ends udta with a 32-bit 0: the new meta
			// goes before it.
			end := udta.end
			if n := len(uk); end-4 >= udta.start && (n == 0 || uk[n-1].end == end-4) &&
				binary.BigEndian.Uint32(mv[end-4:]) == 0 {
				end -= 4
			}
			if err := tiled(uk, udta.start, end); err != nil {
				return nil, err
			}
			rs, re = end, end
			wrap = func(ilst []byte) []byte { return mp4Box("meta", make([]byte, 4), hdlr, ilst) }
		} else {
			anc = append(anc, meta)
			start := meta.start
			if meta.end-start >= 12 && string(mv[start+8:start+12]) == "hdlr" {
				start += 4 // ISO full box
			}
			mk, err := ms.boxes(start, meta.end, 1<<12)
			if err != nil {
				return nil, err
			}
			rs, re = meta.end, meta.end
			wrap = func(ilst []byte) []byte { return ilst }
			for i, b := range mk {
				if b.typ != "ilst" {
					continue
				}
				if items, err = sub(b, 1<<16); err != nil {
					return nil, err
				}
				rs, re = b.hdr, b.end
				for _, f := range mk[i+1:] {
					if f.typ != "free" && f.typ != "skip" {
						break
					}
					re = f.end
				}
				break
			}
			if rs == meta.end {
				if err := tiled(mk, start, meta.end); err != nil {
					return nil, err
				}
			}
		}
	}
	ilst, err := w.ilst(mv, base, items)
	if err != nil {
		return nil, err
	}
	repl := wrap(ilst)
	old := re - rs
	// In place: the new tags and a free box (or nothing) fill the old
	// range exactly.
	if spare := old - int64(len(repl)); spare == 0 || spare >= 8 && spare <= max(maxSlack, w.padding()) {
		if spare > 0 {
			repl = append(repl, mp4Free(spare)...)
		}
		return []edit{{off: base + rs, n: old, data: repl}}, nil
	}
	if p := w.padding(); p >= 8 {
		repl = wrap(append(ilst, mp4Free(p)...)) // inside meta, to be reused
	}
	delta := int64(len(repl)) - old
	for _, a := range anc {
		if err := mp4Grow(mv, a.hdr, delta); err != nil {
			return nil, err
		}
	}
	// A free box right after moov takes up the change if it can; else
	// the media data after moov moves and the chunk offsets with it.
	// When moov shrinks, the free box may grow to max(maxSlack,
	// Padding), the slack allowed in place (#574); past that the file
	// is rewritten, unless the free box was already larger (a file
	// with gigabytes reserved after moov is not rewritten to give back
	// a little of it: the rewrite would keep that box anyway). The new
	// moov and the free box's new header are written, and when moov
	// shrank the old moov's tail and the old free header after them
	// are zeroed, so removed data (a cover) does not stay in the file.
	// The old free payload is kept as it is.
	var hdr []byte
	shift := delta
	if f := ml.free; f != nil {
		switch size := f.end - f.hdr - delta; {
		case delta < 0 && size > max(maxSlack, w.padding()) && f.end-f.hdr <= max(maxSlack, w.padding()):
			// Too much slack: shift.
		case size == 0:
			hdr = []byte{}
		case size >= 8 && size <= 1<<32-1:
			hdr = append(binary.BigEndian.AppendUint32(nil, uint32(size)), "free"...)
		case size >= 16: // a 64-bit size
			hdr = binary.BigEndian.AppendUint64(append([]byte{0, 0, 0, 1}, "free"...), uint64(size))
		}
		if hdr != nil {
			shift = 0
		}
	}
	var around []edit // of boxes outside moov
	if delta != 0 || shift != 0 {
		mm := mp4Moves{tagsEnd: base + re, moovEnd: base + int64(len(mv)), delta: delta, shift: shift}
		if around, err = w.mp4Move(ms, kids, mv, mm); err != nil {
			return nil, err
		}
	}
	out := make([]byte, 0, int64(len(mv))+delta+int64(len(hdr)))
	out = append(out, mv[:rs]...)
	out = append(out, repl...)
	out = append(out, mv[re:]...)
	e := edit{off: base, n: int64(len(mv)), data: out}
	if hdr != nil {
		out = append(out, hdr...)
		if stale := ml.free.start - base; int64(len(out)) < stale {
			out = append(out, make([]byte, stale-int64(len(out)))...)
		}
		e = edit{off: base, n: int64(len(out)), data: out}
	}
	edits := append(around, e)
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.off, b.off) })
	return edits, nil
}

// mp4Move corrects every file offset that mm changes: those of the
// tracks and of the items of meta boxes in the moov copy mv, whose
// children are kids, and those of the meta boxes outside moov, for which
// it returns edits.
func (w *writer) mp4Move(ms *state, kids []box, mv []byte, mm mp4Moves) ([]edit, error) {
	if err := mp4Tracks(ms, kids, mv, mm); err != nil {
		return nil, err
	}
	// Meta boxes in moov: its own, a track's and those in their udta.
	var metas []box
	var find func(bs []box, deeper bool) error
	find = func(bs []box, deeper bool) error {
		for _, b := range bs {
			switch {
			case b.typ == "meta":
				metas = append(metas, b)
			case b.typ == "udta" || b.typ == "trak" && deeper:
				sub, err := ms.boxes(b.start, b.end, 1<<12)
				if err != nil {
					continue // nothing in it can be found
				}
				if err := find(sub, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := find(kids, true); err != nil {
		return nil, err
	}
	for _, m := range metas {
		// The payload is a part of mv: changed in place.
		if _, _, err := mp4Items(ms, m, func(b box) ([]byte, error) { return mv[b.start:b.end], nil }, mm); err != nil {
			return nil, err
		}
	}
	var edits []edit
	file := newState(w.r, w.size, nil)
	for _, m := range w.lay.mp4.metas {
		iloc, data, err := mp4Items(file, m, func(b box) ([]byte, error) { return w.load(b.start, b.end-b.start) }, mm)
		if err != nil {
			return nil, err
		}
		if data != nil {
			edits = append(edits, edit{off: iloc.start, n: int64(len(data)), data: data})
		}
	}
	return edits, nil
}

// mp4Grow adds delta to the size of the box whose header is at hdr.
func mp4Grow(mv []byte, hdr, delta int64) error {
	if delta == 0 {
		return nil
	}
	size := int64(binary.BigEndian.Uint32(mv[hdr:]))
	switch size {
	case 0: // to the end of the file
		return nil
	case 1:
		big := int64(binary.BigEndian.Uint64(mv[hdr+8:])) + delta
		if big < 16 {
			return fmt.Errorf("%w: MP4 box size", ErrFormat)
		}
		binary.BigEndian.PutUint64(mv[hdr+8:], uint64(big))
		return nil
	}
	size += delta
	if size < 8 || size > 1<<32-1 {
		return fmt.Errorf("%w: MP4 box over 4 GiB", ErrWriteUnsupported)
	}
	binary.BigEndian.PutUint32(mv[hdr:], uint32(size))
	return nil
}
