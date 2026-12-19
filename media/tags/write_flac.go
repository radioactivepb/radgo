package tags

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// maxFLACBlock is the largest FLAC metadata block body: 24 bits.
const maxFLACBlock = 1<<24 - 1

// defaultVendor is the Vorbis comment vendor string of a FLAC file that
// had none.
const defaultVendor = "radlib-go media/tags"

// vorbisFamily is the Vorbis comment naming.
func vorbisFamily() *family {
	names := [gDate + 1]string{gTitle: "TITLE", gArtist: "ARTIST", gAlbum: "ALBUM", gAlbumArtist: "ALBUMARTIST",
		gComposer: "COMPOSER", gGenre: "GENRE", gComment: "COMMENT", gDate: "DATE"}
	nums := func(g int, n, total int) []Field {
		kn, kt := "TRACKNUMBER", "TRACKTOTAL"
		if g == gDisc {
			kn, kt = "DISCNUMBER", "DISCTOTAL"
		}
		var out []Field
		if n > 0 {
			out = append(out, Field{Key: kn, Value: fmt.Sprint(n)})
		}
		if total > 0 {
			out = append(out, Field{Key: kt, Value: fmt.Sprint(total)})
		}
		return out
	}
	return &family{
		has: func(src string) bool { return src == SourceVorbis },
		canon: func(key, val string) (string, string) {
			return vorbisKeys[strings.ToUpper(key)], val
		},
		emit:  simpleEmit(names, nums, func(name string) string { return name }),
		keyOK: vorbisKeyOK,
		name:  " Vorbis comment",
	}
}

// vorbisBlock encodes a Vorbis comment block (no framing bit). With
// pics, the pictures to write are added as METADATA_BLOCK_PICTURE
// comments, as Ogg Vorbis and Opus store them.
func (w *writer) vorbisBlock(main, pics bool) ([]byte, error) {
	fields, err := w.fields(vorbisFamily(), main)
	if err != nil {
		return nil, err
	}
	vendor := w.lay.vendor
	if vendor == "" {
		vendor = defaultVendor
	}
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	b = append(b, vendor...)
	var entries []string
	keys := map[string]bool{}
	for _, f := range fields {
		if !w.origin[f] {
			keys[strings.ToUpper(f.Key)] = true
		}
	}
	for _, f := range w.stored(fields) {
		entries = append(entries, f.Key+"="+f.Value)
	}
	// Comments with no value are kept as stored, after the others,
	// unless a new value is written under the same key (#575).
	for _, kv := range w.lay.vorbisEmpty {
		if k, _, _ := strings.Cut(kv, "="); !keys[strings.ToUpper(k)] {
			entries = append(entries, kv)
		}
	}
	if w.keepPics {
		entries = append(entries, w.lay.picComments...)
	} else if pics {
		for _, p := range w.pictures() {
			c, err := pictureComment(&p)
			if err != nil {
				return nil, err
			}
			entries = append(entries, c)
		}
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(entries)))
	for _, e := range entries {
		if len(e) > maxFLACBlock {
			return nil, fmt.Errorf("%w: Vorbis comment over 16 MiB", ErrInvalid)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e)))
		b = append(b, e...)
	}
	return b, nil
}

// vorbisKeyOK reports whether k is a valid Vorbis comment field name:
// printable ASCII other than '='.
func vorbisKeyOK(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		if c := k[i]; c < 0x20 || c > 0x7D || c == '=' {
			return false
		}
	}
	return true
}

// flacPictureBody encodes a PICTURE block body.
func flacPictureBody(p *Picture) ([]byte, error) {
	if err := checkPicture(p); err != nil {
		return nil, err
	}
	if p.Width < 0 || p.Height < 0 || int64(p.Width) > 1<<32-1 || int64(p.Height) > 1<<32-1 {
		return nil, fmt.Errorf("%w: picture size %dx%d", ErrInvalid, p.Width, p.Height)
	}
	b := binary.BigEndian.AppendUint32(nil, uint32(p.Type))
	b = binary.BigEndian.AppendUint32(b, uint32(len(p.MIME)))
	b = append(b, p.MIME...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(p.Description)))
	b = append(b, p.Description...)
	for _, v := range []uint32{uint32(p.Width), uint32(p.Height), 0, 0, uint32(len(p.Data))} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return append(b, p.Data...), nil
}

// flac builds the metadata blocks of a FLAC stream.
func (w *writer) flac() (edit, error) {
	fl := w.lay.flac
	if fl.end > w.size || len(fl.blocks) == 0 || fl.blocks[0].typ != 0 {
		return edit{}, fmt.Errorf("%w: FLAC metadata", ErrFormat)
	}
	type block struct {
		typ  byte
		body []byte
	}
	var blocks []block
	add := func(typ byte, body []byte) error {
		if len(body) > maxFLACBlock {
			return fmt.Errorf("%w: FLAC metadata block over 16 MiB", ErrInvalid)
		}
		blocks = append(blocks, block{typ, body})
		return nil
	}
	for _, b := range fl.blocks {
		switch {
		case b.typ == 1 || b.typ == 4: // padding, comments
			continue
		case b.typ == 6 && !w.keepPics:
			continue
		}
		body, err := w.load(b.off, b.n)
		if err != nil {
			return edit{}, err
		}
		if err := add(b.typ, body); err != nil {
			return edit{}, err
		}
	}
	vc, err := w.vorbisBlock(true, false)
	if err != nil {
		return edit{}, err
	}
	if err := add(4, vc); err != nil {
		return edit{}, err
	}
	for _, p := range w.pictures() {
		body, err := flacPictureBody(&p)
		if err != nil {
			return edit{}, err
		}
		if err := add(6, body); err != nil {
			return edit{}, err
		}
	}
	var need int64
	for _, b := range blocks {
		need += 4 + int64(len(b.body))
	}
	old := fl.end - (fl.start + 4)
	pad := int64(-1) // no PADDING block
	if w.fits(need, old, true) {
		if old > need {
			pad = old - need - 4
		}
	} else if p := w.padding(); p > 0 {
		pad = p
	}
	if pad >= 0 {
		blocks = append(blocks, block{1, make([]byte, pad)})
	}
	var out []byte
	for i, b := range blocks {
		h := b.typ
		if i == len(blocks)-1 {
			h |= 0x80
		}
		n := len(b.body)
		out = append(out, h, byte(n>>16), byte(n>>8), byte(n))
		out = append(out, b.body...)
	}
	return edit{off: fl.start + 4, n: old, data: out}, nil
}
