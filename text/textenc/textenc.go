// Package textenc implements the WHATWG Encoding Standard: every encoding
// a web browser supports, looked up by label, with streaming decoders and
// encoders that behave exactly as the standard specifies (including its
// error handling and index data).
//
//	enc := textenc.Lookup("shift_jis") // nil for an unknown label
//	s, err := enc.DecodeFatal(b)        // or enc.DecodeString(b), which never fails
//
//	d := enc.NewDecoder() // streaming
//	d.Fatal = true
//	out = d.Decode(out, chunk, false)
//	if err := d.Err(); err != nil { ... }
//
//	r := enc.NewReader(body) // an io.Reader of UTF-8
//	xmlDec.CharsetReader = textenc.CharsetReader
//
// For text of unknown origin, such as a file opened in an editor, Detect
// guesses the encoding (byte order mark, UTF-8, UTF-16, or a legacy
// encoding by statistics), tells binary data from text and counts the
// line endings, so the file can be saved back the way it came:
//
//	d := textenc.Detect(data, nil)
//	if d.Binary { ... }
//	text := d.Encoding.DecodeString(data[d.BOM:])
//	newline := d.LineEndings.Most() // LF, CRLF or CR
//
// Encoding values are immutable and safe for concurrent use; a Decoder
// is for one goroutine at a time.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
//
// The exception is detection, new in 2.1 (Detect, DetectOptions,
// Detection, DefaultMaxDetectBytes, LineEnding and its constants,
// LineEndingCounts, CountLineEndings; radlib #481), which is
// experimental and outside the promise until it has had a review and a
// wider comparison: its guesses, confidence values and API may change in
// any 2.x release. Its legacy-encoding models are hand-written, and were
// checked only against the Vim tutors and Vim message catalogs (1,603
// samples of 59 bytes to 3.3 KB in 29 languages, re-encoded into 17
// legacy encodings; the tutors were also used to tune the weights),
// where 11 samples, all under 400 bytes, decoded wrongly
// (charset_normalizer 3.5.1 got 423 wrong on the same files), and
// against the hand-written samples in its tests, the only check for
// Hebrew, Arabic and Thai.
package textenc

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Encoding is one encoding of the Encoding Standard.
type Encoding struct {
	name   string
	newDec func() decodeHandler
	newEnc func() encodeHandler // nil for "replacement"
}

// Name returns the encoding's canonical name, such as "UTF-8" or
// "windows-1252".
func (e *Encoding) Name() string { return e.name }

// String returns the Encoding as readable text.
func (e *Encoding) String() string { return e.name }

var byName = map[string]*Encoding{}

// The encodings most code refers to directly.
var (
	UTF8        *Encoding
	UTF16LE     *Encoding
	UTF16BE     *Encoding
	Windows1252 *Encoding
	Replacement *Encoding
)

func init() {
	for _, n := range names {
		e := &Encoding{name: n}
		switch n {
		case "UTF-8":
			e.newDec = func() decodeHandler { return &utf8Decoder{lower: 0x80, upper: 0xBF} }
			e.newEnc = func() encodeHandler { return utf8Encoder{} }
		case "GBK", "gb18030":
			gbk := n == "GBK"
			e.newDec = func() decodeHandler { return &gb18030Decoder{} }
			e.newEnc = func() encodeHandler { return gb18030Encoder{gbk: gbk} }
		case "Big5":
			e.newDec = func() decodeHandler { return &big5Decoder{} }
			e.newEnc = func() encodeHandler { return big5Encoder{} }
		case "EUC-JP":
			e.newDec = func() decodeHandler { return &eucJPDecoder{} }
			e.newEnc = func() encodeHandler { return eucJPEncoder{} }
		case "ISO-2022-JP":
			e.newDec = func() decodeHandler { return &iso2022JPDecoder{} }
			e.newEnc = func() encodeHandler { return &iso2022JPEncoder{} }
		case "Shift_JIS":
			e.newDec = func() decodeHandler { return &shiftJISDecoder{} }
			e.newEnc = func() encodeHandler { return shiftJISEncoder{} }
		case "EUC-KR":
			e.newDec = func() decodeHandler { return &eucKRDecoder{} }
			e.newEnc = func() encodeHandler { return eucKREncoder{} }
		case "replacement":
			e.newDec = func() decodeHandler { return &replacementDecoder{} }
		case "UTF-16BE", "UTF-16LE":
			be := n == "UTF-16BE"
			e.newDec = func() decodeHandler { return &utf16Decoder{be: be} }
			e.newEnc = func() encodeHandler { return utf16Encoder{be: be} }
		case "x-user-defined":
			e.newDec = func() decodeHandler { return xUserDefinedDecoder{} }
			e.newEnc = func() encodeHandler { return xUserDefinedEncoder{} }
		default:
			idx := strings.ToLower(n)
			if idx == "iso-8859-8-i" {
				idx = "iso-8859-8"
			}
			e.newDec = func() decodeHandler { return singleByteDecoder{getIndex(idx)} }
			e.newEnc = func() encodeHandler { return singleByteEncoder{getIndex(idx)} }
		}
		byName[n] = e
	}
	UTF8, UTF16LE, UTF16BE = byName["UTF-8"], byName["UTF-16LE"], byName["UTF-16BE"]
	Windows1252, Replacement = byName["windows-1252"], byName["replacement"]
}

// Lookup implements "get an encoding": it returns the encoding for label
// (ASCII case-insensitive, surrounding whitespace ignored), or nil.
func Lookup(label string) *Encoding {
	label = strings.Trim(label, "\t\n\f\r ")
	// ASCII lowercase only: strings.ToLower would also fold U+212A (Kelvin
	// sign) to "k" and U+0130 to "i", so "\u212Aoi8-r" would find KOI8-R.
	var lower []byte
	for i := 0; i < len(label); i++ {
		if c := label[i]; c >= 'A' && c <= 'Z' {
			if lower == nil {
				lower = []byte(label)
			}
			lower[i] = c + 'a' - 'A'
		}
	}
	if lower != nil {
		label = string(lower)
	}
	if n, ok := labels[label]; ok {
		return byName[n]
	}
	return nil
}

// All returns every encoding, in the order of the standard.
func All() []*Encoding {
	out := make([]*Encoding, len(names))
	for i, n := range names {
		out[i] = byName[n]
	}
	return out
}

// OutputEncoding implements "get an output encoding": replacement,
// UTF-16BE and UTF-16LE give UTF-8.
func (e *Encoding) OutputEncoding() *Encoding {
	switch e.name {
	case "replacement", "UTF-16BE", "UTF-16LE":
		return UTF8
	}
	return e
}

// BOMSniff returns the encoding indicated by a byte order mark at the
// start of b and the BOM's length, or nil, 0.
func BOMSniff(b []byte) (*Encoding, int) {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return UTF8, 3
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return UTF16BE, 2
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return UTF16LE, 2
	}
	return nil, 0
}

// Decode implements the standard's "decode": a byte order mark overrides
// fallback. It returns the text as UTF-8 and the encoding used.
func Decode(b []byte, fallback *Encoding) (string, *Encoding) {
	e := fallback
	if bom, n := BOMSniff(b); bom != nil {
		e, b = bom, b[n:]
	}
	return string(e.NewDecoder().Decode(nil, b, true)), e
}

// DecodeString decodes all of b with e, without BOM sniffing.
func (e *Encoding) DecodeString(b []byte) string {
	return string(e.NewDecoder().Decode(nil, b, true))
}

// UTF8DecodeWithoutBOM implements "UTF-8 decode without BOM".
func UTF8DecodeWithoutBOM(b []byte) string { return UTF8.DecodeString(b) }

// UTF8Decode implements "UTF-8 decode": a leading UTF-8 BOM is removed.
func UTF8Decode(b []byte) string {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	return UTF8.DecodeString(b)
}

// ErrDecode is returned by a fatal decoder on malformed input.
var ErrDecode = errors.New("textenc: malformed input")

// decodeHandler processes one byte (or eof, -1) for a Decoder.
type decodeHandler interface {
	// step returns true when it has finished at end of input.
	step(d *Decoder, b int) (finished bool)
}

const eof = -1

// Decoder is a streaming decoder. Create one with Encoding.NewDecoder;
// the zero Decoder is not usable (Decode panics). A Decoder is for one
// goroutine at a time.
type Decoder struct {
	h     decodeHandler
	queue []int // bytes prepended to the input by the handler
	out   []byte
	// Fatal stops decoding at the first malformed sequence instead of
	// emitting U+FFFD; Err then reports ErrDecode.
	Fatal  bool
	failed bool
}

// Err returns ErrDecode once a Decoder with Fatal set has met malformed
// input, and nil otherwise. Check it after each Decode call: the call
// that meets the error appends the text decoded before it, and every
// later call returns dst unchanged.
func (d *Decoder) Err() error {
	if d.failed {
		return ErrDecode
	}
	return nil
}

// NewDecoder returns a decoder in replacement error mode.
func (e *Encoding) NewDecoder() *Decoder { return &Decoder{h: e.newDec()} }

func (d *Decoder) emit(r rune) { d.out = utf8.AppendRune(d.out, r) }

func (d *Decoder) fail() {
	if d.Fatal {
		d.failed = true
		return
	}
	d.out = append(d.out, "�"...)
}

// prepend pushes bytes back onto the front of the input.
func (d *Decoder) prepend(bs ...int) { d.queue = append(append([]int(nil), bs...), d.queue...) }

// Decode decodes src, appending UTF-8 to dst. Set final on the last call
// so that incomplete sequences at the end are reported. With Fatal set,
// decoding stops at the first malformed sequence: see Err.
func (d *Decoder) Decode(dst, src []byte, final bool) []byte {
	d.out = dst
	i := 0
	for !d.failed {
		var b int
		switch {
		case len(d.queue) > 0:
			b = d.queue[0]
			d.queue = d.queue[1:]
		case i < len(src):
			b = int(src[i])
			i++
		case final:
			b = eof
		default:
			return d.out
		}
		if d.h.step(d, b) && b == eof {
			break
		}
	}
	return d.out
}

// DecodeFatal decodes src in fatal error mode, returning ErrDecode at the
// first malformed sequence.
func (e *Encoding) DecodeFatal(src []byte) (string, error) {
	d := e.NewDecoder()
	d.Fatal = true
	out := d.Decode(nil, src, true)
	if err := d.Err(); err != nil {
		return "", err
	}
	return string(out), nil
}

// ErrorMode selects how an encoder handles unencodable code points.
type ErrorMode int

const (
	// Fatal stops encoding and returns an *UnencodableError.
	Fatal ErrorMode = iota
	// HTML writes the code point as a decimal character reference "&#N;",
	// as the standard does for HTML form submission. It is meant for
	// HTML (or XML) output only: anywhere else the reference is literal
	// text, so code that writes other files (see [Encoding.EncodeFile])
	// should use Fatal and handle the error.
	HTML
)

// UnencodableError reports a code point the encoding cannot represent.
type UnencodableError struct{ Rune rune }

// Error returns the error message.
func (e *UnencodableError) Error() string {
	return "textenc: cannot encode U+" + strings.ToUpper(strconv.FormatInt(int64(e.Rune), 16))
}

// encodeHandler encodes one code point (or eof). It returns the output,
// whether cp must be processed again (the standard's "prepend"), and the
// code point to report as an error (-1 for none).
type encodeHandler interface {
	encode(dst []byte, cp rune) (out []byte, again bool, errCP rune)
}

// Encode encodes s (UTF-8; invalid bytes are treated as U+FFFD) with the
// encoding's output encoding, appending to dst.
func (e *Encoding) Encode(dst []byte, s string, mode ErrorMode) ([]byte, error) {
	return encodeWith(e.OutputEncoding().newEnc(), dst, s, mode)
}

// ErrNoEncoder is returned by EncodeFile for the replacement encoding,
// which has no encoder.
var ErrNoEncoder = errors.New("textenc: encoding has no encoder")

// EncodeFile is Encode with e itself rather than its output encoding,
// for writing files rather than web content: UTF-16LE and UTF-16BE
// produce UTF-16 (without a byte order mark; prepend one if wanted)
// where Encode, following the standard, produces UTF-8. The replacement
// encoding returns ErrNoEncoder.
//
// Use the Fatal mode and handle the *UnencodableError, for example by
// choosing another encoding or telling the user which character does
// not fit: the HTML mode writes "&#N;" references into the file, which
// only HTML and XML read as characters, so use it only when the file is
// HTML or XML. On an error the returned slice holds dst followed by the
// output up to the code point that failed; do not write it as the file.
func (e *Encoding) EncodeFile(dst []byte, s string, mode ErrorMode) ([]byte, error) {
	if e.newEnc == nil {
		return dst, ErrNoEncoder
	}
	return encodeWith(e.newEnc(), dst, s, mode)
}

func encodeWith(h encodeHandler, dst []byte, s string, mode ErrorMode) ([]byte, error) {
	var pending []rune
	process := func(cp rune) error {
		for {
			var again bool
			var bad rune
			dst, again, bad = h.encode(dst, cp)
			if bad >= 0 {
				if mode == Fatal {
					return &UnencodableError{bad}
				}
				pending = append(pending, []rune("&#"+strconv.Itoa(int(bad))+";")...)
			}
			if !again {
				return nil
			}
		}
	}
	run := func(cp rune) error {
		if err := process(cp); err != nil {
			return err
		}
		for len(pending) > 0 {
			c := pending[0]
			pending = pending[1:]
			if err := process(c); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range s {
		if err := run(r); err != nil {
			return dst, err
		}
	}
	if err := run(eof); err != nil {
		return dst, err
	}
	return dst, nil
}

// EncodeString is Encode with a fresh buffer.
func (e *Encoding) EncodeString(s string, mode ErrorMode) ([]byte, error) {
	return e.Encode(nil, s, mode)
}
