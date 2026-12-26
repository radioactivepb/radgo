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
// would exceed Options.MaxStreamSize (or the MaxStreamSize of an
// ImageOptions or ReadOptions that sets one), when a page's content, forms and glyph procedures
// together would, and when a page passes one of the interpreter's own caps
// (see Page.Chars). ErrDecodeBudget wraps it.
var ErrTooLarge = errors.New("pdf: decoded stream too large")

// ErrDecodeBudget is returned for any stream once a pass over the
// document has decoded Options.MaxDecodeTotal bytes. It wraps
// ErrTooLarge.
var ErrDecodeBudget = fmt.Errorf("%w: document decode total exceeded", ErrTooLarge)

// ErrImageFilter is returned by ReadStream for streams whose last filter
// produces an encoded image (DCTDecode, JPXDecode, JBIG2Decode) rather
// than samples. Reader.DecodeImage decodes the DCTDecode and JBIG2Decode
// ones to pixels; Reader.RawStream returns the data as stored, for another
// image decoder.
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
		if n == "CCITTFaxDecode" {
			// ccittDecode needs an image's Height, which is no
			// parameter of the filter; d is a copy.
			delete(d, "Height")
			h := s.Dict["Height"]
			if h == nil && s.Ref.Num == 0 {
				h = s.Dict["H"]
			}
			if v, ok := Int(r.resolve(h)); ok && v > 0 {
				if d == nil {
					d = Dict{}
				}
				d["Height"] = v
			}
		}
		p.steps = append(p.steps, filterStep{n, d})
	}
	if p.decrypt && p.method == cryptNone {
		p.decrypt = false
	}
	return p
}

// rawData returns the stored data of p, decrypted, refusing more than max
// bytes of it.
func (r *Reader) rawData(p *streamPlan, max int64) ([]byte, error) {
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
	if n > max {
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
	return r.rawData(&p, r.opt.MaxStreamSize)
}

// ReadStream returns the stream data with every filter applied.
// ReadStreamInfo also says whether the data was cut short or damaged.
func (r *Reader) ReadStream(s *Stream) ([]byte, error) {
	return r.readStream(s, nil)
}

// StreamInfo says what one read of a stream did. Later versions may add
// fields.
type StreamInfo struct {
	// Stored is the length of the data as stored, after decryption: what
	// the first filter reads. It is 0 when the data could not be read or
	// was past the limit.
	Stored int64
	// Stages has an entry for each filter that was run, in the order of
	// the stream's Filter. A filter that failed is the last one. A Crypt
	// filter and a closing image filter are not run and have none; a
	// stream without filters has none either, and its data is as stored.
	Stages []FilterStage
}

// FilterStage is one filter's part of a read.
type FilterStage struct {
	// Filter is the filter's full name, also where the stream has the
	// abbreviation of an inline image.
	Filter Name
	// In is the length of what the filter read: for the first one, the
	// stored data after decryption.
	In int64
	// Out is the length of the filter's output, after its predictor. It
	// counts output that a failing filter threw away (rows of a fax, data
	// whose predictor was refused). For a filter stopped by a limit it is
	// one byte past that limit. A FlateDecode that finds nothing it can use
	// counts as 0.
	Out int64
	// Cut is set when the filter's data ends early: before the end mark
	// its format has or, for a fax, before its rows (fewer than Rows, or
	// than the image's Height where that is less or there is no Rows). The
	// output may lack the rest. FlateDecode data that lacks only its
	// checksum, or only its last, empty block after a flush, is not cut.
	Cut bool
	// Damaged is set when the filter's data holds something that is wrong,
	// or its parameters cannot be right, so that the output may hold a
	// wrong part or stop before the end. Not all damage can be told from
	// the data, and how much of it is found may change: Cut and Damaged
	// both false is no proof that the data is whole.
	Damaged bool
	// BadChecksum is set when FlateDecode data was decoded to its end but
	// does not match its checksum. Some bytes may be wrong; some writers
	// also get the checksum wrong. It is not set when there is none.
	BadChecksum bool
}

// ReadOptions configure Reader.ReadStreamInfo. A nil *ReadOptions means all
// defaults. Later versions may add fields.
type ReadOptions struct {
	// MaxStreamSize stands for Options.MaxStreamSize for this read: it
	// bounds the stored data and what each filter writes. Zero keeps the
	// reader's. A negative value means no limit, for trusted files only,
	// as in Options. Options.MaxDecodeTotal still applies.
	MaxStreamSize int64
}

// ReadStreamInfo is ReadStream, and also says what each filter read and
// wrote and whether its data was cut short or damaged. A nil opt means the
// defaults, with which the data and the error are those of ReadStream; the StreamInfo is filled when the read fails too,
// as far as the read got, and on every call. Cut or damaged data is often
// no error: what comes before the damage is returned, as viewers show it.
func (r *Reader) ReadStreamInfo(s *Stream, opt *ReadOptions) ([]byte, StreamInfo, error) {
	var info StreamInfo
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	ps := r.passFor(s, nil)
	if opt != nil {
		ps.stream = streamLimit(opt.MaxStreamSize)
	}
	data, last, err := r.runPlan(&p, true, ps, &info)
	if err == nil && last != nil {
		return nil, info, ErrImageFilter
	}
	return data, info, err
}

// readStream is ReadStream charging the decode to ps, or to the stream
// itself when ps is nil.
func (r *Reader) readStream(s *Stream, ps *pass) ([]byte, error) {
	r.mu.Lock()
	p := r.plan(s)
	r.mu.Unlock()
	data, last, err := r.runPlan(&p, true, r.passFor(s, ps), nil)
	if err == nil && last != nil {
		return nil, ErrImageFilter
	}
	return data, err
}

// decode is ReadStream for callers holding r.mu. With stopAtImage set, an
// image filter at the end of the chain is returned undecoded.
func (r *Reader) decode(s *Stream, stopAtImage bool) ([]byte, error) {
	p := r.plan(s)
	data, last, err := r.runPlan(&p, stopAtImage, r.passFor(s, nil), nil)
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
	return r.runPlan(&p, true, r.passFor(s, nil), nil)
}

// A pass is one read of a page, or of a stream outside a page, charged to
// Options.MaxDecodeTotal. Each key is charged the most one read of it
// decoded, so reading a page again costs the budget nothing unless it
// decodes more than before.
type pass struct {
	key   passKey
	used  int64
	every bool // charged on every read: no object number to know a reread by
	// stream stands for Options.MaxStreamSize in this read when not zero
	// (ImageOptions.MaxStreamSize, ReadOptions.MaxStreamSize).
	stream int64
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

// streamLimit returns pass.stream for the MaxStreamSize of one read's
// options: zero stays zero, the reader's.
func streamLimit(max int64) int64 {
	if max < 0 || max > noLimitStream {
		return noLimitStream
	}
	return max
}

// maxStream returns the most one stream of ps may decode to.
func (r *Reader) maxStream(ps *pass) int64 {
	if ps.stream != 0 {
		return ps.stream
	}
	return r.opt.MaxStreamSize
}

// budget returns the most one decode step of ps may produce:
// maxStream, or less once little of MaxDecodeTotal is left. ok is
// false when the total is spent.
func (r *Reader) budget(ps *pass) (limit int64, ok bool) {
	left := r.budgetLeft(ps)
	if left <= 0 {
		return 0, false
	}
	return min(r.maxStream(ps), left), true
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

// runPlan decodes p, charging ps. With info not nil it records each
// filter's part there.
func (r *Reader) runPlan(p *streamPlan, stopAtImage bool, ps *pass, info *StreamInfo) ([]byte, *filterStep, error) {
	if _, ok := r.budget(ps); !ok {
		return nil, nil, ErrDecodeBudget
	}
	data, err := r.rawData(p, r.maxStream(ps))
	if err != nil {
		return nil, nil, err
	}
	r.spend(ps, int64(len(data)))
	if info != nil {
		info.Stored = int64(len(data))
	}
	for i, st := range p.steps {
		if isImageFilter(st.name) {
			if i == len(p.steps)-1 {
				return data, &p.steps[i], nil
			}
			if info != nil {
				info.Stages = append(info.Stages, FilterStage{Filter: st.name, In: int64(len(data))})
			}
			return nil, nil, &UnsupportedFilterError{st.name}
		}
		limit, ok := r.budget(ps)
		if !ok {
			return nil, nil, ErrDecodeBudget
		}
		var stage *FilterStage
		if info != nil {
			info.Stages = append(info.Stages, FilterStage{Filter: st.name, In: int64(len(data))})
			stage = &info.Stages[len(info.Stages)-1]
		}
		data, err = applyFilter(st.name, st.parms, data, limit, stage)
		n := int64(len(data)) // on error, what was decoded before it
		if errors.Is(err, ErrTooLarge) {
			n = limit + 1 // that much was decoded to find out
		}
		r.spend(ps, n)
		if stage != nil {
			stage.Out = n
			switch {
			case !errors.Is(err, ErrMalformed):
			case errors.Is(err, io.ErrUnexpectedEOF):
				stage.Cut = true
			default:
				stage.Damaged = true
			}
		}
		if err != nil {
			if errors.Is(err, ErrTooLarge) && limit < r.maxStream(ps) {
				err = ErrDecodeBudget
			}
			return nil, nil, err
		}
	}
	return data, nil, nil
}

// limitedReadAll reads src, keeping the output read before an error: PDF
// files often hold truncated or slightly corrupt compressed data that
// other readers show anyway. cut is that error when output was kept.
func limitedReadAll(src io.Reader, max int64) (out []byte, cut, err error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(src, max+1))
	if n > max {
		return nil, nil, ErrTooLarge
	}
	if err != nil && buf.Len() == 0 {
		return nil, nil, err
	}
	return buf.Bytes(), err, nil
}

// syncFlush ends data whose writer flushed it and never closed it.
var syncFlush = []byte{0, 0, 0xff, 0xff}

// wholeDeflate reports whether a DEFLATE stream that the reader found cut
// short holds all its data: only the checksum after it is missing, or only
// the last, empty block, after a flush.
func wholeDeflate(data []byte, max int64) bool {
	readers := []io.Reader{bytes.NewReader(data)}
	if bytes.HasSuffix(bytes.TrimRight(data, "\r\n"), syncFlush) {
		readers = []io.Reader{bytes.NewReader(bytes.TrimRight(data, "\r\n")),
			bytes.NewReader([]byte{1, 0, 0, 0xff, 0xff})}
	}
	_, err := io.Copy(io.Discard, io.LimitReader(flate.NewReader(io.MultiReader(readers...)), max+1))
	return err == nil
}

// noteCut records in stage, if there is one, what cut says about the
// DEFLATE data deflate.
func noteCut(stage *FilterStage, cut error, deflate []byte, max int64) {
	switch {
	case stage == nil || cut == nil:
	case errors.Is(cut, zlib.ErrChecksum):
		stage.BadChecksum = true
	case errors.Is(cut, io.ErrUnexpectedEOF):
		stage.Cut = !wholeDeflate(deflate, max)
	default:
		stage.Damaged = true
	}
}

func intParm(d Dict, k Name, def int) int {
	if v, ok := Int(d[k]); ok && v >= -1<<30 && v <= 1<<30 {
		return int(v)
	}
	return def
}

// flaws are the faults that a filter passes over (FilterStage.Cut and
// Damaged).
type flaws uint8

const (
	flawCut flaws = 1 << iota
	flawDamaged
)

// applyFilter decodes data with one filter, producing at most max bytes.
// When the filter fails after decoding, the decoded bytes may come back
// with the error so the caller can charge them; they are not output. With
// stage not nil, faults that the filter passed over are noted there.
func applyFilter(name Name, parms Dict, data []byte, max int64, stage *FilterStage) ([]byte, error) {
	var out []byte
	var err error
	var found flaws
	switch name {
	case "FlateDecode":
		out, err = inflateStage(data, max, stage)
	case "LZWDecode":
		out, found, err = lzwDecode(data, intParm(parms, "EarlyChange", 1) != 0, max)
	case "ASCIIHexDecode":
		out, found = asciiHexDecode(data)
	case "ASCII85Decode":
		out, found, err = ascii85Decode(data, max)
	case "RunLengthDecode":
		out, found, err = runLengthDecode(data, max)
	case "CCITTFaxDecode":
		return ccittDecode(data, parms, max, stage)
	default:
		return nil, &UnsupportedFilterError{name}
	}
	if stage != nil {
		stage.Cut = stage.Cut || found&flawCut != 0
		stage.Damaged = stage.Damaged || found&flawDamaged != 0
	}
	if err != nil {
		return nil, err
	}
	if name == "FlateDecode" || name == "LZWDecode" {
		p, err := predict(out, parms, max)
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
	return inflateStage(data, max, nil)
}

func inflateStage(data []byte, max int64, stage *FilterStage) ([]byte, error) {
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
		var cut error
		if out, cut, err = limitedReadAll(zr, max); err == nil || err == ErrTooLarge {
			noteCut(stage, cut, data[min(2, len(data)):], max)
			return out, err
		}
	}
	// No zlib header, or a broken one: try raw DEFLATE, after skipping a
	// two-byte header when one seems present.
	for _, skip := range []int{0, 2} {
		if skip > len(data) {
			break
		}
		out, cut, rawErr := limitedReadAll(flate.NewReader(bytes.NewReader(data[skip:])), max)
		if rawErr == ErrTooLarge {
			return nil, rawErr
		}
		if rawErr == nil && len(out) > 0 {
			noteCut(stage, cut, data[skip:], max)
			return out, nil
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	// err is from the zlib stream, the form the file should have.
	return nil, fmt.Errorf("%w: flate: %w", ErrMalformed, err)
}

// lzwDecode finds the data cut when it ends without its end code, and
// damaged when it has a code that cannot be.
func lzwDecode(data []byte, early bool, max int64) (out []byte, found flaws, err error) {
	type entry struct {
		prefix int32
		c      byte
		n      int32
	}
	table := make([]entry, 4096)
	for i := 0; i < 256; i++ {
		table[i] = entry{-1, byte(i), 1}
	}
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
			return out, 0, nil
		case prev < 0:
			if code > 255 {
				return out, flawDamaged, nil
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
			return out, flawDamaged, nil // corrupt: keep what we have
		}
		prev = code
		if int64(len(out)) > max {
			return nil, 0, ErrTooLarge
		}
		if next+e >= 1<<width && width < 12 {
			width++
		}
	}
	return out, flawCut, nil
}

// asciiHexDecode finds the data cut when it lacks its '>', and damaged when
// it has bytes that are neither digits nor space; those are skipped.
func asciiHexDecode(data []byte) (out []byte, found flaws) {
	out = make([]byte, 0, len(data)/2)
	hi := -1
	ended := false
	for _, c := range data {
		if c == '>' {
			ended = true
			break
		}
		v := unhex(c)
		if v < 0 {
			if !isSpace(c) {
				found |= flawDamaged
			}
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
	if !ended {
		found |= flawCut
	}
	return out, found
}

// ascii85Decode finds the data cut when it lacks its '~', and damaged when it
// has bytes that cannot be there (they are skipped), a group above 32 bits
// or, before the '~', a last group of one character.
//
// Four bytes for a 'z' can pass max; every other group shrinks.
func ascii85Decode(data []byte, max int64) (out []byte, found flaws, err error) {
	if i := bytes.Index(data, []byte("<~")); i >= 0 && bytes.TrimSpace(data[:i]) == nil {
		data = data[i+2:]
	}
	out = make([]byte, 0, min(int64(len(data))/5*4+4, max))
	var v uint32
	n := 0
	ended := false
	for _, c := range data {
		switch {
		case c == '~':
			ended = true
			goto end
		case isSpace(c):
			continue
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
			if int64(len(out)) > max {
				return nil, 0, ErrTooLarge
			}
			continue
		case c < '!' || c > 'u':
			found |= flawDamaged
			continue
		}
		if n == 4 && v > (math.MaxUint32-uint32(c-'!'))/85 {
			found |= flawDamaged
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
			if ended && i == 4 && v > (math.MaxUint32-84)/85 {
				found |= flawDamaged
			}
			v = v*85 + 84
		}
		b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, b[:n-1]...)
	}
	switch {
	case !ended:
		found |= flawCut
	case n == 1:
		found |= flawDamaged
	}
	if int64(len(out)) > max {
		return nil, 0, ErrTooLarge
	}
	return out, found, nil
}

// runLengthDecode finds the data cut when it ends without its end mark.
func runLengthDecode(data []byte, max int64) (out []byte, found flaws, err error) {
	for i := 0; i < len(data); {
		n := int(data[i])
		i++
		switch {
		case n == 128:
			return out, 0, nil
		case n < 128:
			end := min(i+n+1, len(data))
			out = append(out, data[i:end]...)
			i = end
		default:
			if i >= len(data) {
				return out, flawCut, nil
			}
			for k := 0; k < 257-n; k++ {
				out = append(out, data[i])
			}
			i++
		}
		if int64(len(out)) > max {
			return nil, 0, ErrTooLarge
		}
	}
	return out, flawCut, nil
}

// predict undoes a PNG or TIFF predictor. A PNG row that the data cuts short
// is filled with zeros, which can pass max; nothing else grows.
func predict(data []byte, d Dict, max int64) ([]byte, error) {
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
	if rows := (int64(len(data)) + rowLen64) / (rowLen64 + 1); rows*rowLen64 > max {
		return nil, ErrTooLarge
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
