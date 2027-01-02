package tags

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// maxOggHeaderPages bounds the pages the write pass records for the
// header packets of an Ogg stream.
const maxOggHeaderPages = 1 << 16

// oggLayout is where the header packets of the Ogg stream Read used
// are.
type oggLayout struct {
	codec   string
	serial  uint32
	need    int          // header packets the codec has (FLAC: as counted)
	pages   []oggPageRef // the stream's pages, from its BOS page to the last header page
	packets [][]byte     // the header packets, identification header first
	starts  []oggAt      // where each packet starts
	ends    []oggAt      // where each packet ends
}

type oggPageRef struct {
	pos, n int64
	seq    uint32
	flags  byte
}

// oggAt is a page index; edge reports a packet that starts (or ends)
// the page.
type oggAt struct {
	page int
	edge bool
}

// oggRenum renumbers the pages of one stream from an offset on.
type oggRenum struct {
	from   int64
	serial uint32
	delta  uint32 // added to each sequence number (mod 2^32)
}

// copy copies r[from:size) to w with the stream's sequence numbers
// moved by delta and the CRCs of those pages rewritten, up to the
// stream's EOS page. Other bytes, including pages of other streams and
// damaged pages, are copied as they are.
func (o *oggRenum) copy(w io.Writer, r io.ReaderAt, size int64) error {
	pr := ogg.NewPageReader(io.NewSectionReader(r, o.from, size-o.from))
	pw := ogg.NewPageWriter(w)
	pos := o.from
	for {
		pg, err := pr.ReadPage()
		if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
		if pg.Serial != o.serial {
			continue
		}
		at := o.from + pg.Pos
		if err := copyRange(w, r, pos, at); err != nil {
			return err
		}
		pg.Sequence += o.delta
		if err := pw.WritePage(pg); err != nil {
			return err
		}
		pos = at + int64(27+len(pg.Segments)+len(pg.Data))
		if pg.Flags&ogg.FlagEOS != 0 {
			break
		}
	}
	return copyRange(w, r, pos, size)
}

// oggPaged is the size and page count of packets laid out on pages of
// up to 255 lacing values each.
func oggPaged(lens []int) (size int64, pages int) {
	var body, segs int64
	for _, n := range lens {
		body += int64(n)
		segs += int64(n)/255 + 1
	}
	return oggPagedSum(body, segs)
}

// oggPagedSum is oggPaged from the packets' total length and lacing
// value count.
func oggPagedSum(body, segs int64) (size int64, pages int) {
	pages = int((segs + 254) / 255)
	return body + segs + 27*int64(pages), pages
}

// oggPaginate lays packets out on pages of the stream, numbered from
// seq on. A page on which a packet ends has granule position 0, as the
// header pages of Vorbis, Opus and FLAC have; the last page gets the
// flags in last (EOS).
func oggPaginate(packets [][]byte, serial, seq uint32, last byte) ([]byte, error) {
	var lace []byte
	var data []byte
	for _, p := range packets {
		for n := len(p); ; n -= 255 {
			if n < 255 {
				lace = append(lace, byte(n))
				break
			}
			lace = append(lace, 255)
		}
		data = append(data, p...)
	}
	var buf bytes.Buffer
	pw := ogg.NewPageWriter(&buf)
	continued := false
	for len(lace) > 0 {
		segs := lace[:min(len(lace), 255)]
		lace = lace[len(segs):]
		n := 0
		ends := false
		for _, s := range segs {
			n += int(s)
			ends = ends || s < 255
		}
		pg := &ogg.Page{Serial: serial, Sequence: seq, Segments: segs, Data: data[:n], Granule: -1}
		data = data[n:]
		if continued {
			pg.Flags |= ogg.FlagContinued
		}
		if ends {
			pg.Granule = 0
		}
		if len(lace) == 0 {
			pg.Flags |= last
		}
		if err := pw.WritePage(pg); err != nil {
			return nil, err
		}
		seq++
		continued = segs[len(segs)-1] == 255
	}
	return buf.Bytes(), nil
}

// ogg builds the header pages of an Ogg Vorbis, Opus or FLAC stream:
// the comment header and the header packets after it, re-paged, and what
// an Ogg Skeleton stream says about them. It returns the edits and, when
// the number of header pages changes, how to renumber the stream's later
// pages.
func (w *writer) ogg() ([]edit, *oggRenum, error) {
	ol := w.lay.ogg
	if ol == nil || len(ol.packets) < 2 || len(ol.packets) < ol.need || ol.need < 2 ||
		len(ol.starts) < len(ol.packets) || len(ol.ends) < len(ol.packets) {
		return nil, nil, fmt.Errorf("%w: Ogg header packets missing", ErrFormat)
	}
	pk := ol.packets[:ol.need]
	switch ol.codec {
	case media.CodecOpus:
		if !bytes.HasPrefix(pk[1], []byte("OpusTags")) {
			return nil, nil, fmt.Errorf("%w: no OpusTags header", ErrFormat)
		}
	case media.CodecVorbis:
		if !bytes.HasPrefix(pk[1], []byte("\x03vorbis")) || !bytes.HasPrefix(pk[2], []byte("\x05vorbis")) {
			return nil, nil, fmt.Errorf("%w: Vorbis comment or setup header missing", ErrFormat)
		}
	case media.CodecFLAC:
		// Block type 127 is invalid; a first byte of 0xFF is an audio
		// frame taken for a block when the count is not given, and
		// the last block must say it is.
		for i, b := range pk[1:] {
			if len(b) < 4 || b[0]&0x7F == 127 || i == len(pk)-2 && b[0]&0x80 == 0 {
				return nil, nil, fmt.Errorf("%w: FLAC metadata block in Ogg", ErrFormat)
			}
		}
	}
	// The comment header starts a page and the last header packet
	// ends one, as the Vorbis, Opus and FLAC mappings require, so the
	// pages from the one to the other hold nothing else; with no other
	// stream's pages or stray bytes between them.
	first, last := ol.starts[1], ol.ends[len(pk)-1]
	if !first.edge || !last.edge || ol.starts[0].page != 0 || ol.ends[0].page != 0 || first.page != 1 {
		return nil, nil, fmt.Errorf("%w: Ogg header packets that share pages with other data", ErrWriteUnsupported)
	}
	region := ol.pages[first.page : last.page+1]
	for i := 1; i < len(region); i++ {
		if region[i-1].pos+region[i-1].n != region[i].pos || region[i].seq != region[i-1].seq+1 {
			return nil, nil, fmt.Errorf("%w: Ogg header pages interleaved with other data", ErrWriteUnsupported)
		}
	}
	start := region[0].pos
	end := region[len(region)-1].pos + region[len(region)-1].n
	lastFlags := region[len(region)-1].flags & ogg.FlagEOS
	old := end - start

	// build returns the new header packets after the identification
	// header with pad bytes of padding (-1: none).
	var build func(pad int64) [][]byte
	canPad := true
	switch ol.codec {
	case media.CodecOpus:
		vc, err := w.vorbisBlock(true, true, true)
		if err != nil {
			return nil, nil, err
		}
		// Binary data after the comments whose first byte has its low
		// bit set is to be kept (RFC 7845 section 5.2); then there is
		// no room for padding. Other data there is dropped.
		var trailer []byte
		if end := vorbisCommentsEnd(pk[1][8:]); end >= 0 && end < len(pk[1])-8 && pk[1][8+end]&1 != 0 {
			trailer, canPad = pk[1][8+end:], false
		}
		build = func(pad int64) [][]byte {
			b := append([]byte("OpusTags"), vc...)
			if trailer != nil {
				return [][]byte{append(b, trailer...)}
			}
			return [][]byte{append(b, make([]byte, max(pad, 0))...)}
		}
	case media.CodecVorbis:
		vc, err := w.vorbisBlock(true, true, false)
		if err != nil {
			return nil, nil, err
		}
		b := append([]byte("\x03vorbis"), vc...)
		out := [][]byte{append(b, 1), pk[2]} // framing bit
		build = func(int64) [][]byte { return out }
		canPad = false
	case media.CodecFLAC:
		var kept [][]byte
		for _, b := range pk[1:] {
			switch typ := b[0] & 0x7F; {
			case typ == 1 || typ == 4, typ == 6 && !w.keepPics:
				continue
			}
			kept = append(kept, b)
		}
		vc, err := w.vorbisBlock(true, false, false)
		if err != nil {
			return nil, nil, err
		}
		blocks := [][]byte{flacBlockBytes(4, vc)}
		blocks = append(blocks, kept...)
		for _, p := range w.pictures() {
			body, err := flacPictureBody(&p)
			if err != nil {
				return nil, nil, err
			}
			blocks = append(blocks, flacBlockBytes(6, body))
		}
		for _, b := range blocks {
			if len(b)-4 > maxFLACBlock {
				return nil, nil, fmt.Errorf("%w: FLAC metadata block over 16 MiB", ErrInvalid)
			}
		}
		build = func(pad int64) [][]byte {
			out := make([][]byte, len(blocks), len(blocks)+1)
			for i, b := range blocks {
				out[i] = append([]byte{b[0] & 0x7F}, b[1:]...)
			}
			if pad >= 0 {
				out = append(out, flacBlockBytes(1, make([]byte, pad)))
			}
			out[len(out)-1][0] |= 0x80
			return out
		}
	default:
		return nil, nil, ErrWriteUnsupported
	}
	lens := func(ps [][]byte) []int {
		out := make([]int, len(ps))
		for i, p := range ps {
			out[i] = len(p)
		}
		return out
	}

	// In place: the same bytes and page count, with the padding taking
	// up the difference. The padding is the last packet's tail (Opus)
	// or the last packet (a FLAC PADDING block), so pad bytes of it
	// add pad to the last length of build(0).
	pad := int64(-1)
	inPlace := false
	if size, pages := oggPaged(lens(build(-1))); size == old && pages == len(region) {
		inPlace = true
	} else if canPad {
		padLens := lens(build(0))
		var body, segs int64 // of the packets before the padded one
		for _, n := range padLens[:len(padLens)-1] {
			body += int64(n)
			segs += int64(n)/255 + 1
		}
		base := int64(padLens[len(padLens)-1])
		fit := func(p int64) bool {
			n := base + p
			size, pages := oggPagedSum(body+n, segs+n/255+1)
			return size == old && pages == len(region)
		}
		size0, _ := oggPaged(padLens)
		// Each byte of padding adds a byte; lacing values and page
		// headers add a little more, so search down from the estimate.
		lim := int64(min(max(maxSlack, w.padding()), maxPadding))
		for p := min(old-size0, lim); p >= 0 && p >= old-size0-old/128-64; p-- {
			if fit(p) {
				pad, inPlace = p, true
				break
			}
		}
	}
	if !inPlace {
		switch {
		case !canPad:
			pad = -1
		case w.padding() > 0:
			pad = w.padding()
		case ol.codec == media.CodecOpus:
			pad = 0
		}
	}
	packets := build(pad)
	pages, err := oggPaginate(packets, ol.serial, region[0].seq, lastFlags)
	if err != nil {
		return nil, nil, err
	}
	var edits []edit
	if ol.codec == media.CodecFLAC {
		e, err := w.oggFLACCount(ol, len(packets))
		if err != nil {
			return nil, nil, err
		}
		if e != nil {
			edits = append(edits, *e)
		}
	}
	edits = append(edits, edit{off: start, n: old, data: pages})
	skel, err := w.skeleton(skeletonChange{start: start, end: end, shift: int64(len(pages)) - old,
		serial: ol.serial, old: len(pk), count: len(packets)})
	if err != nil {
		return nil, nil, err
	}
	edits = append(edits, skel...)
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.off, b.off) })
	_, n := oggPaged(lens(packets))
	var renum *oggRenum
	if n != len(region) && lastFlags == 0 {
		renum = &oggRenum{from: end, serial: ol.serial, delta: uint32(n - len(region))}
	}
	return edits, renum, nil
}

// oggFLACCount returns an edit of the BOS page of an Ogg FLAC stream
// that sets the count of header packets to n, or nil when the count is
// already n or not given (0).
func (w *writer) oggFLACCount(ol *oggLayout, n int) (*edit, error) {
	if n > 0xFFFF {
		return nil, fmt.Errorf("%w: more than 65535 FLAC metadata blocks", ErrInvalid)
	}
	id := ol.packets[0]
	if len(id) < 9 {
		return nil, fmt.Errorf("%w: FLAC identification header", ErrFormat)
	}
	if c := binary.BigEndian.Uint16(id[7:]); c == 0 || int(c) == n {
		return nil, nil
	}
	bos := ol.pages[0]
	raw, err := w.load(bos.pos, bos.n)
	if err != nil {
		return nil, err
	}
	pg, err := ogg.NewPageReader(bytes.NewReader(raw)).ReadPage()
	if err != nil || int64(27+len(pg.Segments)+len(pg.Data)) != bos.n || len(pg.Data) < 9 {
		return nil, fmt.Errorf("%w: Ogg FLAC first page", ErrFormat)
	}
	binary.BigEndian.PutUint16(pg.Data[7:], uint16(n))
	var buf bytes.Buffer
	if err := ogg.NewPageWriter(&buf).WritePage(pg); err != nil {
		return nil, err
	}
	return &edit{off: bos.pos, n: bos.n, data: buf.Bytes()}, nil
}

// vorbisCommentsEnd is the length of the Vorbis comment block at the
// start of b (vendor string and comments, without a framing bit), or -1
// if it does not fit in b.
func vorbisCommentsEnd(b []byte) int {
	p := int64(0)
	next := func() int64 { // a length, or -1
		if int64(len(b))-p < 4 {
			return -1
		}
		n := int64(binary.LittleEndian.Uint32(b[p:]))
		p += 4
		return n
	}
	field := func() bool {
		n := next()
		if n < 0 || n > int64(len(b))-p {
			return false
		}
		p += n
		return true
	}
	if !field() {
		return -1
	}
	count := next()
	for ; count > 0; count-- {
		if !field() {
			return -1
		}
	}
	if count < 0 {
		return -1
	}
	return int(p)
}

// flacBlockBytes is a FLAC metadata block, header and body.
func flacBlockBytes(typ byte, body []byte) []byte {
	n := len(body)
	return append([]byte{typ, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
}

// pictureComment is a METADATA_BLOCK_PICTURE Vorbis comment.
func pictureComment(p *Picture) (string, error) {
	body, err := flacPictureBody(p)
	if err != nil {
		return "", err
	}
	return "METADATA_BLOCK_PICTURE=" + base64.StdEncoding.EncodeToString(body), nil
}
