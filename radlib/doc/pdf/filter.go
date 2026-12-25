package pdf

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
)

// ErrTooLarge is wrapped by the error returned when a decoded stream
// would exceed Options.MaxStreamSize, when a page's content, forms and
// glyph procedures together would, and when a page passes one of the
// interpreter's own caps (see Page.Chars). ErrDecodeBudget wraps it.
var ErrTooLarge = errors.New("pdf: decoded stream too large")

// ErrDecodeBudget is returned for any stream once a pass over the
// document has decoded Options.MaxDecodeTotal bytes. It wraps
// ErrTooLarge.
var ErrDecodeBudget = fmt.Errorf("%w: document decode total exceeded", ErrTooLarge)

// ErrImageFilter is returned by ReadStream for streams whose last filter
// produces an encoded image (DCTDecode, JPXDecode, JBIG2Decode) rather
// than samples. Reader.DecodeImage decodes the DCTDecode ones to pixels;
// Reader.RawStream returns the data as stored, for another image decoder.
var ErrImageFilter = errors.New("pdf: stream holds an encoded image")

// UnsupportedFilterError is returned, as a *UnsupportedFilterError, for
// a filter this package cannot decode. Match it with errors.As and a
// *UnsupportedFilterError target.
type UnsupportedFilterError struct{ Filter Name }

// Error returns the error message.
func (e *UnsupportedFilterError) Error() string { return "pdf: unsupported filter " + string(e.Filter) }

var filterAbbrev = map[Name]Name{
	"AHx": "ASCIIHexDecode", "A85": "ASCII85Decode", "LZW": "LZWDecode",
	"Fl": "FlateDecode", "RL": "RunLengthDecode", "CCF": "CCITTFaxDecode",
	"DCT": "DCTDecode",
}

func isImageFilter(f Name) bool {
	return f == "DCTDecode" || f == "JPXDecode" || f == "JBIG2Decode"
}

type filterStep struct {
	name  Name
	parms Dict
}

type streamPlan struct {
	raw     []byte
	off     int64
	length  int64
	ref     Ref
	method  cryptMethod
	decrypt bool
	steps   []filterStep
}

// plan resolves everything decoding needs; the caller holds r.mu.
func (r *Reader) plan(s *Stream) streamPlan {
	p := streamPlan{raw: s.data, off: s.off, length: s.length, ref: s.Ref}
	var filters Array
	switch f := r.resolve(s.Dict["Filter"]).(type) {
	case Name:
		filters = Array{f}
	case Array:
		filters = f
	}
	if filters == nil {
		if f, ok := r.resolve(s.Dict["F"]).(Name); ok && s.Ref.Num == 0 {
			filters = Array{f} // inline image abbreviation
		}
	}
	var parms Array
	pv := s.Dict["DecodeParms"]
	if pv == nil && s.Ref.Num == 0 {
		pv = s.Dict["DP"]
	}
	switch v := r.resolve(pv).(type) {
	case Dict:
		parms = Array{v}
	case Array:
		parms = v
	}
	if r.crypt != nil && s.Ref.Num != 0 && s.data == nil && s.Dict.Type() != "XRef" {
		p.decrypt = true
		p.method = r.crypt.stm
		if s.Dict.Type() == "EmbeddedFile" {
			p.method = r.crypt.eff
		}
		if s.Dict.Type() == "Metadata" && !r.crypt.encMeta {
			p.decrypt = false
		}
	}
	for i, f := range filters {
		n, _ := r.resolve(f).(Name)
		if a, ok := filterAbbrev[n]; ok {
			n = a
		}
		var d Dict
		if i < len(parms) {
			d, _ = r.resolve(parms[i]).(Dict)
		}
		if n == "Crypt" {
			if p.decrypt {
				cn, _ := d["Name"].(Name)
				if cn == "" {
					cn = "Identity"
				}
				p.method = r.crypt.cf[cn]
			}
			continue
		}
		// Resolve indirect parameters now, so decoding needs no lock.
		if d != nil {
			rd := Dict{}
			for k, v := range d {
				rd[k] = r.resolve(v)
			}
			d = rd
		}
		if n == "CCITTFaxDecode" && d["Rows"] == nil {
			// An image's Height is its row count: decoding stops there,
			// so bytes after the last row (the separator before an
			// inline image's EI, padding) are not read as rows.
			h := s.Dict["Height"]
			if h == nil && s.Ref.Num == 0 {
				h = s.Dict["H"]
			}
			if v, ok := Int(r.resolve(h)); ok && v > 0 {
				if d == nil {
					d = Dict{}
				}
				d["Rows"] = v
			}
		}
		p.steps = append(p.steps, filterStep{n, d})
	}
	if p.decrypt && p.method == cryptNone {
		p.decrypt = false
	}
	return p
}

func (r *Reader) rawData(p *streamPlan) ([]byte, error) {
	if p.raw != nil {
		return p.raw, nil
	}
	n := p.length
	if n < 0 || p.off+n > r.size {
		n = r.size - p.off
	}
	if n < 0 {
		return nil, fmt.Errorf("%w: stream out of range", ErrMalformed)
	}
	if n > r.opt.MaxStreamSize {
		return nil, ErrTooLarge
	}
	buf := make([]byte, n)
	m, err := r.r.ReadAt(buf, p.off)
	if m < int(n) && err != nil && err != io.EOF {
		return nil, err
	}
	buf = buf[:m]
	if p.decrypt {
		buf = r.crypt.decrypt(buf, p.ref, p.method)
	}
	return buf, nil
}

// RawStream returns the stream data as stored in the file: decrypted, but
// with no filter applied.
func (r *Reader) RawStream(s *Stream) ([]byte, error) {
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	return r.rawData(&p)
}

// ReadStream returns the stream data with every filter applied.
func (r *Reader) ReadStream(s *Stream) ([]byte, error) {
	return r.readStream(s, nil)
}

// readStream is ReadStream charging the decode to ps, or to the stream
// itself when ps is nil.
func (r *Reader) readStream(s *Stream, ps *pass) ([]byte, error) {
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	data, last, err := r.runPlan(&p, true, r.passFor(s, ps))
	if err == nil && last != nil {
		return nil, ErrImageFilter
	}
	return data, err
}

// decode is ReadStream for callers holding r.mu. With stopAtImage set, an
// image filter at the end of the chain is returned undecoded.
func (r *Reader) decode(s *Stream, stopAtImage bool) ([]byte, error) {
	p := r.plan(s)
	data, last, err := r.runPlan(&p, stopAtImage, r.passFor(s, nil))
	if err == nil && last != nil && !stopAtImage {
		return nil, ErrImageFilter
	}
	return data, err
}

// decodeImage returns data with all but a trailing image filter applied,
// and that filter (nil if none).
func (r *Reader) decodeImage(s *Stream) ([]byte, *filterStep, error) {
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	return r.runPlan(&p, true, r.passFor(s, nil))
}

// A pass is one read of a page, or of a stream outside a page, charged to
// Options.MaxDecodeTotal. Each key is charged the most one read of it
// decoded, so reading a page again costs the budget nothing unless it
// decodes more than before.
type pass struct {
	key   passKey
	used  int64
	every bool // charged on every read: no object number to know a reread by
}

type passKey struct {
	page int // page index, or -1 for a stream
	ref  Ref
}

// pagePass starts a read of page p.
func (r *Reader) pagePass(p *Page) *pass {
	return &pass{key: passKey{page: p.Index, ref: p.Ref}}
}

// passFor returns ps, or a pass for reading s by itself. A stream without
// an object number (an inline image from ParseContent, a stream built in
// memory) cannot be told apart from the next one, so it is charged
// everything it decodes on every read: a content stream holding many
// small compressed inline images must not decode without bound.
func (r *Reader) passFor(s *Stream, ps *pass) *pass {
	if ps != nil {
		return ps
	}
	if s.Ref == (Ref{}) {
		return &pass{every: true}
	}
	return &pass{key: passKey{page: -1, ref: s.Ref}}
}

// budget returns the most one decode step of ps may produce:
// MaxStreamSize, or less once little of MaxDecodeTotal is left. ok is
// false when the total is spent.
func (r *Reader) budget(ps *pass) (limit int64, ok bool) {
	left := r.budgetLeft(ps)
	if left <= 0 {
		return 0, false
	}
	return min(r.opt.MaxStreamSize, left), true
}

// budgetLeft returns how many bytes of MaxDecodeTotal are left for ps.
func (r *Reader) budgetLeft(ps *pass) int64 {
	if r.opt.MaxDecodeTotal < 0 {
		return math.MaxInt64
	}
	r.budgetMu.Lock()
	defer r.budgetMu.Unlock()
	left := r.opt.MaxDecodeTotal - r.decoded
	if !ps.every {
		left += r.charged[ps.key] - ps.used
	}
	return left
}

// spend charges n decoded bytes to ps.
func (r *Reader) spend(ps *pass, n int64) {
	if n < 0 {
		// Defensive guard, not reachable today: callers pass a byte
		// count, or limit+1 only after more than limit bytes were
		// decoded. The total only grows; a negative charge would
		// refund it.
		n = 0
	}
	ps.used += n
	if r.opt.MaxDecodeTotal < 0 {
		return
	}
	r.budgetMu.Lock()
	if ps.every {
		r.decoded += n
	} else if prev := r.charged[ps.key]; ps.used > prev {
		if r.charged == nil {
			r.charged = map[passKey]int64{}
		}
		r.decoded += ps.used - prev
		r.charged[ps.key] = ps.used
	}
	r.budgetMu.Unlock()
}

func (r *Reader) runPlan(p *streamPlan, stopAtImage bool, ps *pass) ([]byte, *filterStep, error) {
	if _, ok := r.budget(ps); !ok {
		return nil, nil, ErrDecodeBudget
	}
	data, err := r.rawData(p)
	if err != nil {
		return nil, nil, err
	}
	r.spend(ps, int64(len(data)))
	for i, st := range p.steps {
		if isImageFilter(st.name) {
			if i == len(p.steps)-1 {
				return data, &p.steps[i], nil
			}
			return nil, nil, &UnsupportedFilterError{st.name}
		}
		limit, ok := r.budget(ps)
		if !ok {
			return nil, nil, ErrDecodeBudget
		}
		data, err = applyFilter(st.name, st.parms, data, limit)
		n := int64(len(data)) // on error, what was decoded before it
		if errors.Is(err, ErrTooLarge) {
			n = limit + 1 // that much was decoded to find out
		}
		r.spend(ps, n)
		if err != nil {
			if errors.Is(err, ErrTooLarge) && limit < r.opt.MaxStreamSize {
				err = ErrDecodeBudget
			}
			return nil, nil, err
		}
	}
	return data, nil, nil
}

// limitedReadAll reads src, keeping the output read before an error: PDF
// files often hold truncated or slightly corrupt compressed data that
// other readers show anyway.
func limitedReadAll(src io.Reader, max int64) ([]byte, error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(src, max+1))
	if n > max {
		return nil, ErrTooLarge
	}
	if err != nil && buf.Len() == 0 {
		return nil, err
	}
	return buf.Bytes(), nil
}

func intParm(d Dict, k Name, def int) int {
	if v, ok := Int(d[k]); ok && v >= -1<<30 && v <= 1<<30 {
		return int(v)
	}
	return def
}

// applyFilter decodes data with one filter, producing at most max bytes.
// When the filter fails after decoding, the decoded bytes may come back
// with the error so the caller can charge them; they are not output.
func applyFilter(name Name, parms Dict, data []byte, max int64) ([]byte, error) {
	var out []byte
	var err error
	switch name {
	case "FlateDecode":
		out, err = inflate(data, max)
	case "LZWDecode":
		out, err = lzwDecode(data, intParm(parms, "EarlyChange", 1) != 0, max)
	case "ASCIIHexDecode":
		out = asciiHexDecode(data)
	case "ASCII85Decode":
		out = ascii85Decode(data)
	case "RunLengthDecode":
		out, err = runLengthDecode(data, max)
	case "CCITTFaxDecode":
		return ccittDecode(data, parms, max)
	default:
		return nil, &UnsupportedFilterError{name}
	}
	if err != nil {
		return nil, err
	}
	if name == "FlateDecode" || name == "LZWDecode" {
		p, err := predict(out, parms)
		if err != nil {
			// Return what was decoded with the error, so runPlan charges
			// it to MaxDecodeTotal; the data is not used.
			return out, err
		}
		return p, nil
	}
	return out, nil
}

// zlibReaders holds used zlib readers. A new one costs some 40 KB, and a
// page with text drawn as shapes inflates one small stream for every glyph.
var zlibReaders sync.Pool

func inflate(data []byte, max int64) ([]byte, error) {
	src := bytes.NewReader(data)
	zr, ok := zlibReaders.Get().(io.ReadCloser)
	var err error
	if ok {
		err = zr.(zlib.Resetter).Reset(src, nil)
	} else {
		zr, err = zlib.NewReader(src)
	}
	if zr != nil {
		defer zlibReaders.Put(zr)
	}
	if err == nil {
		var out []byte
		if out, err = limitedReadAll(zr, max); err == nil || err == ErrTooLarge {
			return out, err
		}
	}
	// No zlib header, or a broken one: try raw DEFLATE, after skipping a
	// two-byte header when one seems present.
	for _, skip := range []int{0, 2} {
		if skip > len(data) {
			break
		}
		out, rawErr := limitedReadAll(flate.NewReader(bytes.NewReader(data[skip:])), max)
		if rawErr == ErrTooLarge {
			return nil, rawErr
		}
		if rawErr == nil && len(out) > 0 {
			return out, nil
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	// err is from the zlib stream, the form the file should have.
	return nil, fmt.Errorf("%w: flate: %w", ErrMalformed, err)
}

func lzwDecode(data []byte, early bool, max int64) ([]byte, error) {
	type entry struct {
		prefix int32
		c      byte
		n      int32
	}
	table := make([]entry, 4096)
	for i := 0; i < 256; i++ {
		table[i] = entry{-1, byte(i), 1}
	}
	var out []byte
	next := 258
	width := 9
	prev := -1
	var bits uint32
	nbits := 0
	pos := 0
	e := 0
	if early {
		e = 1
	}
	emit := func(code int) byte {
		n := int(table[code].n)
		start := len(out)
		for i := 0; i < n; i++ {
			out = append(out, 0)
		}
		c := code
		for i := n - 1; i >= 0; i-- {
			out[start+i] = table[c].c
			c = int(table[c].prefix)
			if c < 0 {
				break
			}
		}
		return out[start]
	}
	for {
		for nbits < width && pos < len(data) {
			bits = bits<<8 | uint32(data[pos])
			pos++
			nbits += 8
		}
		if nbits < width {
			break
		}
		code := int(bits>>(nbits-width)) & (1<<width - 1)
		nbits -= width
		switch {
		case code == 256:
			next, width, prev = 258, 9, -1
			continue
		case code == 257:
			return out, nil
		case prev < 0:
			if code > 255 {
				return out, nil
			}
			emit(code)
		case code < next:
			first := emit(code)
			if next < 4096 {
				table[next] = entry{int32(prev), first, table[prev].n + 1}
				next++
			}
		case code == next:
			first := emit(prev)
			out = append(out, first)
			if next < 4096 {
				table[next] = entry{int32(prev), first, table[prev].n + 1}
				next++
			}
		default:
			return out, nil // corrupt: keep what we have
		}
		prev = code
		if int64(len(out)) > max {
			return nil, ErrTooLarge
		}
		if next+e >= 1<<width && width < 12 {
			width++
		}
	}
	return out, nil
}

func asciiHexDecode(data []byte) []byte {
	out := make([]byte, 0, len(data)/2)
	hi := -1
	for _, c := range data {
		if c == '>' {
			break
		}
		v := unhex(c)
		if v < 0 {
			continue
		}
		if hi < 0 {
			hi = v
		} else {
			out = append(out, byte(hi<<4|v))
			hi = -1
		}
	}
	if hi >= 0 {
		out = append(out, byte(hi<<4))
	}
	return out
}

func ascii85Decode(data []byte) []byte {
	if i := bytes.Index(data, []byte("<~")); i >= 0 && bytes.TrimSpace(data[:i]) == nil {
		data = data[i+2:]
	}
	out := make([]byte, 0, len(data)*4/5)
	var v uint32
	n := 0
	for _, c := range data {
		switch {
		case c == '~':
			goto end
		case isSpace(c):
			continue
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
			continue
		case c < '!' || c > 'u':
			continue
		}
		v = v*85 + uint32(c-'!')
		n++
		if n == 5 {
			out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			v, n = 0, 0
		}
	}
end:
	if n > 1 {
		for i := n; i < 5; i++ {
			v = v*85 + 84
		}
		b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, b[:n-1]...)
	}
	return out
}

func runLengthDecode(data []byte, max int64) ([]byte, error) {
	var out []byte
	for i := 0; i < len(data); {
		n := int(data[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			end := min(i+n+1, len(data))
			out = append(out, data[i:end]...)
			i = end
		default:
			if i >= len(data) {
				return out, nil
			}
			for k := 0; k < 257-n; k++ {
				out = append(out, data[i])
			}
			i++
		}
		if int64(len(out)) > max {
			return nil, ErrTooLarge
		}
	}
	return out, nil
}

// predict undoes a PNG or TIFF predictor.
func predict(data []byte, d Dict) ([]byte, error) {
	pred := intParm(d, "Predictor", 1)
	if pred <= 1 {
		return data, nil
	}
	colors := intParm(d, "Colors", 1)
	bpc := intParm(d, "BitsPerComponent", 8)
	cols := intParm(d, "Columns", 1)
	if colors < 1 || colors > 32 || cols < 1 || cols > 1<<24 {
		return nil, fmt.Errorf("%w: bad predictor parameters", ErrMalformed)
	}
	switch bpc {
	case 1, 2, 4, 8, 16:
	default:
		return nil, fmt.Errorf("%w: bad predictor BitsPerComponent %d", ErrMalformed, bpc)
	}
	bpp := (colors*bpc + 7) / 8 // of the pixel to the left, rounded up as in PNG
	// The row length is computed in 64 bits (colors*bpc*cols reaches 2^33,
	// which wraps on 32-bit targets) and cut to the data: a row longer
	// than all the data it has to decode is never complete, and the
	// buffers below must not be sized by a file's claim.
	rowLen64 := (int64(colors)*int64(bpc)*int64(cols) + 7) / 8
	if rowLen64 > int64(len(data)) {
		if pred == 2 {
			return data, nil
		}
		rowLen64 = int64(len(data))
	}
	rowLen := int(rowLen64)
	if pred == 2 {
		out := append([]byte(nil), data...)
		for row := 0; row+rowLen <= len(out); row += rowLen {
			tiffRow(out[row:row+rowLen], colors, bpc, cols)
		}
		return out, nil
	}
	if pred < 10 {
		return data, nil
	}
	if rowLen == 0 {
		return nil, nil
	}
	out := make([]byte, 0, len(data)/(rowLen+1)*rowLen)
	prior := make([]byte, rowLen)
	cur := make([]byte, rowLen)
	for pos := 0; pos < len(data); pos += rowLen + 1 {
		f := data[pos]
		n := copy(cur, data[pos+1:min(pos+1+rowLen, len(data))])
		clear(cur[n:])
		switch f {
		case 0:
		case 1:
			for i := bpp; i < rowLen; i++ {
				cur[i] += cur[i-bpp]
			}
		case 2:
			for i := range cur {
				cur[i] += prior[i]
			}
		case 3:
			for i := range cur {
				var left byte
				if i >= bpp {
					left = cur[i-bpp]
				}
				cur[i] += byte((int(left) + int(prior[i])) / 2)
			}
		case 4:
			for i := range cur {
				var a, c byte
				if i >= bpp {
					a, c = cur[i-bpp], prior[i-bpp]
				}
				cur[i] += paeth(a, prior[i], c)
			}
		}
		out = append(out, cur...)
		prior, cur = cur, prior
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func tiffRow(row []byte, colors, bpc, cols int) {
	switch bpc {
	case 8:
		for i := colors; i < len(row); i++ {
			row[i] += row[i-colors]
		}
	case 16:
		for i := colors * 2; i+1 < len(row); i += 2 {
			v := uint16(row[i])<<8 | uint16(row[i+1])
			p := uint16(row[i-colors*2])<<8 | uint16(row[i-colors*2+1])
			v += p
			row[i], row[i+1] = byte(v>>8), byte(v)
		}
	default:
		mask := 1<<bpc - 1
		get := func(i int) int {
			bit := i * bpc
			return int(row[bit/8]>>(8-bpc-bit%8)) & mask
		}
		set := func(i, v int) {
			bit := i * bpc
			sh := 8 - bpc - bit%8
			row[bit/8] = row[bit/8]&^byte(mask<<sh) | byte((v&mask)<<sh)
		}
		for i := colors; i < cols*colors; i++ {
			set(i, get(i)+get(i-colors))
		}
	}
}
