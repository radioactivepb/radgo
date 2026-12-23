package tags

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// apeFamily is the APEv2 naming.
func apeFamily() *family {
	names := [gDate + 1]string{gTitle: "Title", gArtist: "Artist", gAlbum: "Album", gAlbumArtist: "Album Artist",
		gComposer: "Composer", gGenre: "Genre", gComment: "Comment", gDate: "Year"}
	nums := func(g int, n, total int) []Field {
		key := "Track"
		if g == gDisc {
			key = "Disc"
		}
		if v := numText(n, total); v != "" {
			return []Field{{Key: key, Value: v}}
		}
		return nil
	}
	return &family{
		has: func(src string) bool { return src == SourceAPEv2 },
		canon: func(key, val string) (string, string) {
			return apeKeys[strings.ToLower(key)], val
		},
		emit:  simpleEmit(names, nums, func(name string) string { return name }),
		keyOK: apeKeyOK,
		name:  "n APEv2",
	}
}

// apeKeyOK reports whether k is a valid APEv2 item key.
func apeKeyOK(k string) bool {
	if len(k) < 2 || len(k) > 255 {
		return false
	}
	switch strings.ToUpper(k) {
	case "ID3", "TAG", "OGGS", "MP+":
		return false
	}
	for i := 0; i < len(k); i++ {
		if c := k[i]; c < 0x20 || c > 0x7E {
			return false
		}
	}
	return true
}

// apeCoverKey is the item key of a picture of type t.
func apeCoverKey(t PictureType) string {
	switch t {
	case PictureFrontCover:
		return "Cover Art (Front)"
	case PictureBackCover:
		return "Cover Art (Back)"
	}
	return "Cover Art (Other)"
}

// ape builds the APEv2 tag at the end of the file.
func (w *writer) ape(main bool) (edit, error) {
	al := w.lay.ape
	fields, err := w.fields(apeFamily(), main)
	if err != nil {
		return edit{}, err
	}
	fields = w.stored(fields)
	var body bytes.Buffer
	count := 0
	used := map[string]bool{}
	item := func(key string, flags uint32, val []byte) {
		body.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(val))))
		body.Write(binary.LittleEndian.AppendUint32(nil, flags))
		body.WriteString(key)
		body.WriteByte(0)
		body.Write(val)
		used[strings.ToLower(key)] = true
		count++
	}
	// Text items, one per key (keys are case-insensitive) in first-seen
	// order, values separated by NUL.
	var order []string
	vals := map[string][]string{}
	spell := map[string]string{}
	for _, f := range fields {
		lk := strings.ToLower(f.Key)
		if _, ok := vals[lk]; !ok {
			order = append(order, lk)
			spell[lk] = f.Key
		}
		vals[lk] = append(vals[lk], f.Value)
	}
	// A text item keeps its read-only flag (bit 0).
	ro := map[string]uint32{}
	for _, it := range al.items {
		if it.flags>>1&3 == 0 {
			ro[strings.ToLower(it.key)] |= it.flags & 1
		}
	}
	for _, lk := range order {
		item(spell[lk], ro[lk], []byte(strings.Join(vals[lk], "\x00")))
	}
	// Binary and external items, and text items with no value (which
	// Read made no Field of, #575), as they were.
	for _, it := range al.items {
		lk := strings.ToLower(it.key)
		kind := it.flags >> 1 & 3
		if kind == 0 && strings.Trim(string(it.val), "\x00") != "" || used[lk] ||
			kind == 1 && strings.HasPrefix(lk, "cover art (") && !w.keepPics {
			continue
		}
		item(it.key, it.flags&^(1<<29|1<<30|1<<31), it.val)
	}
	for _, p := range w.pictures() {
		if err := checkPicture(&p); err != nil {
			return edit{}, err
		}
		key := apeCoverKey(p.Type)
		if used[strings.ToLower(key)] {
			continue // one picture per key
		}
		item(key, 1<<1, append([]byte(p.Description+"\x00"), p.Data...))
	}
	size := int64(body.Len()) + 32
	if size > 1<<32-1 {
		return edit{}, fmt.Errorf("%w: APEv2 tag over 4 GiB", ErrInvalid)
	}
	hf := func(flags uint32) []byte {
		b := append([]byte("APETAGEX"), 0xD0, 0x07, 0, 0) // version 2000
		b = binary.LittleEndian.AppendUint32(b, uint32(size))
		b = binary.LittleEndian.AppendUint32(b, uint32(count))
		b = binary.LittleEndian.AppendUint32(b, flags)
		return append(b, make([]byte, 8)...)
	}
	tag := hf(1<<31 | 1<<29)
	tag = append(tag, body.Bytes()...)
	tag = append(tag, hf(1<<31)...)
	return edit{off: al.start, n: al.end - al.start, data: tag}, nil
}
