// Package matroska reads and writes Matroska (.mkv, .mka) and WebM files.
//
// Reader implements media.Demuxer and media.Seeker: it parses the track
// list and segment info, then returns the frames of SimpleBlocks and
// BlockGroups (with Xiph, EBML and fixed-size lacing and DiscardPadding)
// in file order. Seeking uses the Cues when the file has them and scans
// cluster headers otherwise. Live streams with unknown-size segments and
// clusters are supported.
//
// ContentEncodings: header stripping and zlib compression are undone,
// for frames and for CodecPrivate. bzlib and lzo1x compression and
// encryption (ContentEncryption, including WebM encryption) are not
// supported: NewReader still succeeds and lists the track, so the other
// tracks stay readable, but ReadPacket returns a *TrackError wrapping
// media.ErrUnsupported in place of each of the track's blocks, and
// Reader.TrackErr reports it up front. Encoded bytes are never returned
// as frames.
//
// The limits below are the defaults; NewReaderOptions changes them
// (ReaderOptions), and every limit error matches media.ErrTooLarge as
// well as ErrTooLarge.
//
// NewReader accepts at most DefaultMaxTracks (1024) TrackEntry elements,
// counted across all Tracks elements; more fails NewReader with
// ErrTooLarge. The reader keeps at most DefaultMaxCues (2,097,152) cue
// entries, counted across all Cues elements: more fails NewReader with
// ErrTooLarge when the Cues come before the first Cluster; Cues met
// later (by ReadPacket or Seek) are dropped instead, and Seek scans the
// clusters. CodecPrivate, decoded or as stored, is limited to 64 MiB
// across all tracks (see below).
//
// Limits on ContentEncodings, so that a small file cannot take much
// memory or time:
//   - at most 8 ContentEncoding elements per track (more is ErrFormat);
//   - at most one zlib compression per scope, and no header stripping
//     undone before it (either is media.ErrUnsupported: a prefix that
//     feeds zlib would be inflated again for every frame);
//   - a header-stripping prefix, consecutive ones merged, of at most 256
//     bytes, and at most 64 MiB of CodecPrivate across all tracks,
//     counted decoded, or as stored for tracks without encodings (over
//     either, the track fails with a *TrackError wrapping ErrTooLarge
//     and a nil CodecPrivate);
//   - at most 64 MiB of decoded frames per block (over it, that block is
//     replaced by a *TrackError wrapping ErrTooLarge).
//
// Writer implements media.Muxer. It writes a WebM file when every track
// uses a WebM codec (VP8, VP9, AV1, Opus, Vorbis, WebVTT) and a Matroska
// file otherwise. Given an io.WriteSeeker it writes a seekable file
// with Cues, a SeekHead and the duration; given a plain io.Writer it
// writes a live stream (unknown segment size, no Cues) that can be
// played while it is written.
//
// The EBML layer (ElementReader, ElementWriter) is exported for other
// EBML-based formats.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package matroska

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

// Element IDs used by this package (RFC 9559).
const (
	idEBML               = 0x1A45DFA3
	idEBMLVersion        = 0x4286
	idEBMLReadVersion    = 0x42F7
	idEBMLMaxIDLength    = 0x42F2
	idEBMLMaxSizeLength  = 0x42F3
	idDocType            = 0x4282
	idDocTypeVersion     = 0x4287
	idDocTypeReadVersion = 0x4285
	idVoid               = 0xEC
	idCRC32              = 0xBF

	idSegment      = 0x18538067
	idSeekHead     = 0x114D9B74
	idSeek         = 0x4DBB
	idSeekID       = 0x53AB
	idSeekPosition = 0x53AC

	idInfo           = 0x1549A966
	idTimestampScale = 0x2AD7B1
	idDuration       = 0x4489
	idDateUTC        = 0x4461
	idTitle          = 0x7BA9
	idMuxingApp      = 0x4D80
	idWritingApp     = 0x5741

	idCluster         = 0x1F43B675
	idTimestamp       = 0xE7
	idSimpleBlock     = 0xA3
	idBlockGroup      = 0xA0
	idBlock           = 0xA1
	idBlockDuration   = 0x9B
	idReferenceBlock  = 0xFB
	idDiscardPadding  = 0x75A2
	idBlockAdditions  = 0x75A1
	idBlockMore       = 0xA6
	idBlockAddID      = 0xEE
	idBlockAdditional = 0xA5
	idMaxBlockAddID   = 0x55EE

	idTracks          = 0x1654AE6B
	idTrackEntry      = 0xAE
	idTrackNumber     = 0xD7
	idTrackUID        = 0x73C5
	idTrackType       = 0x83
	idFlagEnabled     = 0xB9
	idFlagDefault     = 0x88
	idFlagForced      = 0x55AA
	idFlagLacing      = 0x9C
	idDefaultDuration = 0x23E383
	idName            = 0x536E
	idLanguage        = 0x22B59C
	idLanguageBCP47   = 0x22B59D
	idCodecID         = 0x86
	idCodecPrivate    = 0x63A2
	idCodecDelay      = 0x56AA
	idSeekPreRoll     = 0x56BB

	idVideo             = 0xE0
	idPixelWidth        = 0xB0
	idFlagInterlaced    = 0x9A
	idFieldOrder        = 0x9D
	idPixelHeight       = 0xBA
	idDisplayWidth      = 0x54B0
	idDisplayHeight     = 0x54BA
	idDisplayUnit       = 0x54B2
	idColour            = 0x55B0
	idMatrixCoeffs      = 0x55B1
	idBitsPerChannel    = 0x55B2
	idRange             = 0x55B9
	idTransferChar      = 0x55BA
	idPrimaries         = 0x55BB
	idAudio             = 0xE1
	idSamplingFrequency = 0xB5
	idOutputSamplingFrq = 0x78B5
	idChannels          = 0x9F
	idBitDepth          = 0x6264

	idContentEncodings     = 0x6D80
	idContentEncoding      = 0x6240
	idContentEncodingOrder = 0x5031
	idContentEncodingScope = 0x5032
	idContentEncodingType  = 0x5033
	idContentCompression   = 0x5034
	idContentCompAlgo      = 0x4254
	idContentCompSettings  = 0x4255
	idContentEncryption    = 0x5035

	idCues                = 0x1C53BB6B
	idCuePoint            = 0xBB
	idCueTime             = 0xB3
	idCueTrackPositions   = 0xB7
	idCueTrack            = 0xF7
	idCueClusterPosition  = 0xF1
	idCueRelativePosition = 0xF0

	idTags        = 0x1254C367
	idChapters    = 0x1043A770
	idAttachments = 0x1941A469
)

// UnknownSize is the size of an element whose length was not known when
// it was written (live streams).
const UnknownSize = -1

// Errors the reader returns (possibly wrapped): ErrFormat for malformed
// data, ErrTooLarge (which matches media.ErrTooLarge) for anything over
// one of the reader's limits, by default (see ReaderOptions) for
// example an element over its size limit (4 KiB for the EBML header,
// 64 MiB for an Info, Tracks, SeekHead or Cues element, 256 MiB for a
// SimpleBlock or BlockGroup), more than DefaultMaxTracks tracks or
// DefaultMaxCues cues, a header-stripping prefix over 256 bytes, decoded
// frames over 64 MiB per block or CodecPrivate over 64 MiB in total (the
// message ends in "element too large"). Both can also arrive inside a
// *TrackError, for one block or for every block of a track that failed
// when its header was parsed.
var (
	ErrFormat   = errors.New("matroska: malformed file")
	ErrTooLarge = errs.Kind("matroska: element too large", media.ErrTooLarge)
)

// Element is the header of one EBML element.
type Element struct {
	ID     uint32
	Size   int64 // payload size, or UnknownSize
	Offset int64 // offset of the element's first header byte
	Data   int64 // offset of the payload
}

// End returns the offset just past the element, or -1 for unknown size.
func (e Element) End() int64 {
	if e.Size < 0 {
		return -1
	}
	return e.Data + e.Size
}

// ElementReader reads EBML elements from a stream, tracking the offset.
type ElementReader struct {
	src io.Reader
	rs  io.ReadSeeker // nil if not seekable
	br  *bufio.Reader
	pos int64

	// The bytes just before pos that br still holds unread, at most
	// keepBack and none for a stream, so that SeekTo can step back
	// without seeking: br is kept bytes behind pos.
	kept int
	// watch is what br reads from when the source is seekable.
	watch errWatch
}

// keepBack bounds ElementReader.kept. Seek steps back over an element
// header and a Timestamp at most.
const keepBack = 64

// errWatch notes a read error of the source, after which SeekTo does not
// trust the buffer for going back.
type errWatch struct {
	r      io.Reader
	failed bool
}

func (w *errWatch) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil && err != io.EOF {
		w.failed = true
	}
	return n, err
}

// NewElementReader returns a reader for r. If r is an io.ReadSeeker,
// Seek and long skips use it.
func NewElementReader(r io.Reader) *ElementReader {
	er := &ElementReader{src: r, br: bufio.NewReaderSize(r, 64<<10)}
	if rs, ok := r.(io.ReadSeeker); ok {
		if p, err := rs.Seek(0, io.SeekCurrent); err == nil {
			er.rs = rs
			er.pos = p
			er.watch.r = rs
			er.br.Reset(&er.watch)
		}
	}
	return er
}

// Pos returns the offset of the next byte.
func (er *ElementReader) Pos() int64 { return er.pos }

// Seekable reports whether the underlying reader can seek.
func (er *ElementReader) Seekable() bool { return er.rs != nil }

// SeekTo moves to an absolute offset.
func (er *ElementReader) SeekTo(off int64) error {
	if off == er.pos {
		return nil
	}
	// Short backward moves stay within the buffer too, so that stepping
	// back does not read it again. A stream cannot go back all the same.
	if d := er.pos - off; d > 0 && d <= int64(er.kept) && !er.watch.failed {
		er.kept -= int(d)
		er.pos = off
		return nil
	}
	er.drop()
	// Short forward moves stay within the buffer.
	if d := off - er.pos; d > 0 && d <= int64(er.br.Buffered()) {
		er.br.Discard(int(d))
		er.pos = off
		return nil
	}
	if er.rs == nil {
		if off < er.pos {
			return errors.New("matroska: cannot seek backwards in a stream")
		}
		return er.Skip(off - er.pos)
	}
	if _, err := er.rs.Seek(off, io.SeekStart); err != nil {
		return err
	}
	er.watch.failed = false
	er.br.Reset(&er.watch)
	er.pos = off
	return nil
}

// Skip discards n bytes.
func (er *ElementReader) Skip(n int64) error {
	er.drop()
	if n <= int64(er.br.Buffered()) || er.rs == nil {
		m, err := er.br.Discard(int(min(n, math.MaxInt32)))
		er.pos += int64(m)
		if err == nil && int64(m) < n {
			return er.Skip(n - int64(m))
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return er.SeekTo(er.pos + n)
}

func (er *ElementReader) byte() (byte, error) {
	p, err := er.br.Peek(er.kept + 1)
	if len(p) <= er.kept {
		return 0, err
	}
	b := p[er.kept]
	er.keep(1)
	return b, nil
}

// keep moves past n bytes that br holds, keeping them for SeekTo.
func (er *ElementReader) keep(n int) {
	er.pos += int64(n)
	er.kept += n
	back := keepBack
	if er.rs == nil {
		// br can be the caller's own bufio.Reader: take all that is read.
		back = 0
	}
	if over := er.kept - back; over > 0 {
		er.br.Discard(over) // buffered, so it cannot fail
		er.kept = back
	}
}

// drop discards the bytes kept, leaving br at pos.
func (er *ElementReader) drop() {
	er.br.Discard(er.kept) // buffered, so it cannot fail
	er.kept = 0
}

// ReadFull reads exactly len(p) bytes.
func (er *ElementReader) ReadFull(p []byte) error {
	// A short read, as of a Timestamp, is kept for SeekTo.
	if len(p) <= keepBack {
		q, err := er.br.Peek(er.kept + len(p))
		n := copy(p, q[min(er.kept, len(q)):])
		er.keep(n)
		if err == io.EOF && n > 0 {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	er.drop()
	n, err := io.ReadFull(er.br, p)
	er.pos += int64(n)
	return err
}

// Next reads the next element header.
func (er *ElementReader) Next() (Element, error) {
	e := Element{Offset: er.pos}
	b, err := er.byte()
	if err != nil {
		return e, err
	}
	l := lenOf(b)
	if l > 4 {
		return e, ErrFormat
	}
	id := uint32(b)
	for i := 1; i < l; i++ {
		c, err := er.byte()
		if err != nil {
			return e, unexpected(err)
		}
		id = id<<8 | uint32(c)
	}
	e.ID = id
	b, err = er.byte()
	if err != nil {
		return e, unexpected(err)
	}
	l = lenOf(b)
	if l > 8 {
		return e, ErrFormat
	}
	v := uint64(b) & (0xff >> l)
	allOnes := v == 0xff>>l
	for i := 1; i < l; i++ {
		c, err := er.byte()
		if err != nil {
			return e, unexpected(err)
		}
		v = v<<8 | uint64(c)
		allOnes = allOnes && c == 0xff
	}
	if allOnes {
		e.Size = UnknownSize
	} else if v > math.MaxInt64/2 {
		return e, ErrTooLarge
	} else {
		e.Size = int64(v)
	}
	e.Data = er.pos
	return e, nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// lenOf returns the length of a variable-size integer from its first
// byte (9 when the byte is zero, which is invalid).
func lenOf(b byte) int {
	for i := 1; i <= 8; i++ {
		if b&(0x80>>(i-1)) != 0 {
			return i
		}
	}
	return 9
}

// Payload reads an element's payload, refusing sizes above limit.
func (er *ElementReader) Payload(e Element, limit int64) ([]byte, error) {
	if e.Size < 0 || e.Size > limit {
		return nil, ErrTooLarge
	}
	// Grow the buffer as data arrives so a bogus size in a short file
	// cannot force a large allocation.
	const chunk = 1 << 20
	p := make([]byte, 0, min(e.Size, chunk))
	for int64(len(p)) < e.Size {
		n := int(min(e.Size-int64(len(p)), chunk))
		p = append(p, make([]byte, n)...)
		if err := er.ReadFull(p[len(p)-n:]); err != nil {
			return nil, unexpected(err)
		}
	}
	return p, nil
}

func readUint(p []byte) uint64 {
	var v uint64
	for _, b := range p {
		v = v<<8 | uint64(b)
	}
	return v
}

// rescale returns v*num/den, rounded to the nearest integer and at most
// math.MaxInt64. None may be negative, and den not 0.
func rescale(v, num, den int64) int64 {
	hi, lo := bits.Mul64(uint64(v), uint64(num))
	lo, carry := bits.Add64(lo, uint64(den)/2, 0)
	hi += carry
	if hi >= uint64(den) {
		return math.MaxInt64
	}
	q, _ := bits.Div64(hi, lo, uint64(den))
	return int64(min(q, math.MaxInt64))
}

func readInt(p []byte) int64 {
	if len(p) == 0 {
		return 0
	}
	v := int64(int8(p[0]))
	for _, b := range p[1:] {
		v = v<<8 | int64(b)
	}
	return v
}

func readFloat(p []byte) float64 {
	switch len(p) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(p)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(p))
	}
	return 0
}

// children iterates over the child elements inside a payload buffer.
func children(p []byte, fn func(id uint32, data []byte) error) error {
	for len(p) > 0 {
		l := lenOf(p[0])
		if l > 4 || l > len(p) {
			return ErrFormat
		}
		id := uint32(0)
		for i := 0; i < l; i++ {
			id = id<<8 | uint32(p[i])
		}
		p = p[l:]
		if len(p) == 0 {
			return ErrFormat
		}
		size, n, ok := vint(p)
		if !ok {
			return ErrFormat
		}
		p = p[n:]
		if size < 0 || size > int64(len(p)) {
			// Unknown or overlong size inside a master read in full: the
			// child extends to the end of its parent.
			size = int64(len(p))
		}
		if err := fn(id, p[:size]); err != nil {
			return err
		}
		p = p[size:]
	}
	return nil
}

// vint decodes a size vint at the start of p, returning -1 for the
// reserved all-ones value.
func vint(p []byte) (v int64, n int, ok bool) {
	if len(p) == 0 {
		return 0, 0, false
	}
	l := lenOf(p[0])
	if l > 8 || l > len(p) {
		return 0, 0, false
	}
	u := uint64(p[0]) & (0xff >> l)
	all := u == 0xff>>l
	for i := 1; i < l; i++ {
		u = u<<8 | uint64(p[i])
		all = all && p[i] == 0xff
	}
	if all {
		return -1, l, true
	}
	if u > math.MaxInt64/2 {
		return 0, 0, false
	}
	return int64(u), l, true
}

// svint decodes a signed vint (EBML lacing deltas).
func svint(p []byte) (int64, int, bool) {
	l := lenOf(p[0])
	if l > 8 || l > len(p) {
		return 0, 0, false
	}
	u := uint64(p[0]) & (0xff >> l)
	for i := 1; i < l; i++ {
		u = u<<8 | uint64(p[i])
	}
	bias := int64(1)<<(7*l-1) - 1
	return int64(u) - bias, l, true
}

// ElementWriter builds EBML elements in memory.
type ElementWriter struct {
	Buf []byte
}

// ID appends an element ID.
func appendID(b []byte, id uint32) []byte {
	switch {
	case id >= 1<<24:
		return append(b, byte(id>>24), byte(id>>16), byte(id>>8), byte(id))
	case id >= 1<<16:
		return append(b, byte(id>>16), byte(id>>8), byte(id))
	case id >= 1<<8:
		return append(b, byte(id>>8), byte(id))
	}
	return append(b, byte(id))
}

// appendSize appends a size vint in the shortest form (or n bytes when
// n > 0).
func appendSize(b []byte, v int64, n int) []byte {
	if v < 0 {
		return append(b, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	}
	if n == 0 {
		n = 1
		for n < 8 && uint64(v) >= 1<<(7*n)-1 {
			n++
		}
	}
	u := uint64(v) | 1<<(7*n)
	for i := n - 1; i >= 0; i-- {
		b = append(b, byte(u>>(8*i)))
	}
	return b
}

// Master appends a master element with the given children.
func (w *ElementWriter) Master(id uint32, body func(w *ElementWriter)) {
	var c ElementWriter
	body(&c)
	w.Bytes(id, c.Buf)
}

// Bytes appends a binary element.
func (w *ElementWriter) Bytes(id uint32, p []byte) {
	w.Buf = appendID(w.Buf, id)
	w.Buf = appendSize(w.Buf, int64(len(p)), 0)
	w.Buf = append(w.Buf, p...)
}

// String appends a string element.
func (w *ElementWriter) String(id uint32, s string) { w.Bytes(id, []byte(s)) }

// Uint appends an unsigned integer element in the fewest bytes.
func (w *ElementWriter) Uint(id uint32, v uint64) {
	n := 1
	for n < 8 && v >= 1<<(8*n) {
		n++
	}
	w.Buf = appendID(w.Buf, id)
	w.Buf = appendSize(w.Buf, int64(n), 0)
	for i := n - 1; i >= 0; i-- {
		w.Buf = append(w.Buf, byte(v>>(8*i)))
	}
}

// Int appends a signed integer element.
func (w *ElementWriter) Int(id uint32, v int64) {
	n := 1
	for n < 8 && (v < -(1<<(8*n-1)) || v >= 1<<(8*n-1)) {
		n++
	}
	w.Buf = appendID(w.Buf, id)
	w.Buf = appendSize(w.Buf, int64(n), 0)
	for i := n - 1; i >= 0; i-- {
		w.Buf = append(w.Buf, byte(v>>(8*i)))
	}
}

// Float appends an 8-byte float element.
func (w *ElementWriter) Float(id uint32, v float64) {
	w.Buf = appendID(w.Buf, id)
	w.Buf = appendSize(w.Buf, 8, 0)
	w.Buf = binary.BigEndian.AppendUint64(w.Buf, math.Float64bits(v))
}

// Void appends a Void element occupying exactly n bytes (n >= 2).
func (w *ElementWriter) Void(n int) {
	w.Buf = appendVoid(w.Buf, n)
}

func appendVoid(b []byte, n int) []byte {
	if n < 2 {
		return b
	}
	b = append(b, idVoid)
	if n-2 < 127 {
		b = appendSize(b, int64(n-2), 1)
		return append(b, make([]byte, n-2)...)
	}
	b = appendSize(b, int64(n-9), 8)
	return append(b, make([]byte, n-9)...)
}
