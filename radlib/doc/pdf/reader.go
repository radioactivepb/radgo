package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"sync"
)

// Options configure Open and OpenFile. The zero value (or a nil
// *Options) opens unencrypted files and files whose user password is
// empty, with the default limits below.
type Options struct {
	// Password opens an encrypted file. Both the user and the owner
	// password work. The empty user password is always tried first, so a
	// file whose user password is empty opens whatever Password says
	// (check Reader.OwnerAuthenticated to learn whether Password was the
	// owner password). Passwords are UTF-8; for revisions before 5 a
	// password that fits Latin-1 is also tried in that encoding. It is
	// ignored for unencrypted files.
	Password string

	// MaxStreamSize bounds the decoded size of one stream, in bytes,
	// against decompression bombs. Zero means DefaultMaxStreamSize
	// (512 MiB). The same number bounds the total a page decodes: its
	// content streams together, and the forms and glyph procedures it
	// invokes, however often it invokes them. A negative value, or one
	// above math.MaxInt64/4 (above math.MaxInt on 32-bit), means no limit
	// (MaxDecodeTotal still applies), for trusted files only: a stream of
	// a few KiB can then decode to more bytes than memory holds, and a
	// page can invoke one form until the CPU has decoded gigabytes.
	// ImageOptions.MaxStreamSize sets another limit for one image, and
	// ReadOptions.MaxStreamSize for one ReadStreamInfo.
	MaxStreamSize int64

	// MaxDecodeTotal bounds the bytes one pass over the whole document
	// decodes, so a small file cannot keep the CPU busy by spreading a
	// bomb over many pages or streams. Each page is charged what one
	// read of it decodes (its content streams, forms, glyph procedures,
	// annotation appearances and the fonts it loads), and each stream
	// read outside a page (ReadStream, object and cross-reference
	// streams) what it decodes. Reading a page or stream again charges
	// only what it decodes beyond its earlier reads, so a viewer that
	// rereads pages, or calls Reader.Text twice, does not use the
	// budget up. Streams without an object number (inline images from
	// ParseContent) are charged on every ReadStream, and an object
	// stream decoded again after its data was dropped from memory is
	// charged again. Once it is spent, further decoding fails with
	// ErrDecodeBudget. Zero means DefaultMaxDecodeTotal (16 GiB); a negative
	// value means no limit.
	MaxDecodeTotal int64
}

// noLimitStream is MaxStreamSize for a negative option, or one above it:
// far above any real file, small enough that limit+1 and a page's running
// total plus the limit cannot overflow an int64, and no more than an int
// can count.
const noLimitStream = min(math.MaxInt64/4, math.MaxInt)

// ErrPassword is returned by Open when the file is encrypted and the
// password does not open it.
var ErrPassword = errors.New("pdf: wrong password")

type xrefEntry struct {
	kind uint8 // 0 free, 1 at offset, 2 in object stream
	gen  uint16
	off  int64  // kind 1: file offset; kind 2: object stream number
	idx  uint32 // kind 2: index in the object stream
}

type objStream struct {
	data   []byte // nil once evicted; decoded again for a member not yet parsed
	size   int64  // len(data) when decoded
	nums   []uint32
	offs   []int64 // of each object in data
	parsed map[int64]Object
	index  map[uint32]int
	spare  int64 // bytes parsed after MaxDecodeTotal was spent
	err    error
}

// Reader reads a PDF file. Its methods are safe for concurrent use, and so
// are those of the Pages it returns; decoding runs outside the Reader's
// lock, so pages and streams can be read in parallel. Objects it returns
// are shared (see the package doc's Ownership section): do not modify
// them. The zero Reader is not usable; get one from Open or OpenFile.
type Reader struct {
	r       io.ReaderAt
	size    int64
	opt     Options
	closer  io.Closer
	hdrOff  int64
	version string

	mu          sync.Mutex
	xref        map[uint32]xrefEntry
	trailer     Dict
	cache       map[uint32]Object
	objstms     map[uint32]*objStream
	resolving   map[uint32]bool
	scanned     map[uint32]int64 // offsets found by scanning the file
	didScan     bool
	objstmBytes int64           // decoded bytes held by objstms
	objstmHeld  []uint32        // streams holding data, oldest first
	objstmKeep  int64           // bound on objstmBytes; zero means maxObjStreamKeep
	endMarks    map[int64]int64 // block of the file: first end marker at or after its start

	repaired  bool
	crypt     *security
	encRef    Ref
	pages     []*Page
	pagesErr  error
	pagesDone bool
	refused   int     // objects refused by MaxDecodeTotal so far; guarded by mu
	sections  []int64 // offsets of the xref sections, newest first
	fonts     map[Ref]*font

	budgetMu sync.Mutex
	decoded  int64             // bytes charged to MaxDecodeTotal so far
	charged  map[passKey]int64 // the most one read of each page or stream decoded
}

// OpenFile opens the named file and calls Open on it. Close the Reader
// when done: it keeps the file open, since objects load lazily. Errors are
// those of os.Open (an *fs.PathError) and of Open.
func OpenFile(name string, opt *Options) (*Reader, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	r, err := Open(f, st.Size(), opt)
	if err != nil {
		f.Close()
		return nil, err
	}
	r.closer = f
	return r, nil
}

// Close closes the file opened by OpenFile and returns its error; calling
// it twice returns the file's "already closed" error. It does nothing
// and returns nil for a Reader made by Open, whose io.ReaderAt the caller
// closes. Do not use the Reader, or its Pages and Streams, after Close.
func (r *Reader) Close() error {
	if r.closer != nil {
		return r.closer.Close()
	}
	return nil
}

// Default limits, used when the Options field is zero (or the Options
// pointer is nil).
const (
	DefaultMaxStreamSize  int64 = 512 << 20 // Options.MaxStreamSize: 512 MiB
	DefaultMaxDecodeTotal int64 = 16 << 30  // Options.MaxDecodeTotal: 16 GiB
)

// applyDefaults copies opt into r.opt with the zero limits replaced.
func (r *Reader) applyDefaults(opt *Options) {
	if opt != nil {
		r.opt = *opt
	}
	switch {
	case r.opt.MaxStreamSize == 0:
		r.opt.MaxStreamSize = DefaultMaxStreamSize
	case r.opt.MaxStreamSize < 0, r.opt.MaxStreamSize > noLimitStream:
		// Above noLimitStream (math.MaxInt64, or past an int on 32-bit)
		// is no limit too: limit+1 and the int conversions would wrap.
		r.opt.MaxStreamSize = noLimitStream
	}
	if r.opt.MaxDecodeTotal == 0 {
		r.opt.MaxDecodeTotal = DefaultMaxDecodeTotal
	}
}

// Open reads the cross-reference data of a PDF of size bytes held in ra
// and authenticates the password of an encrypted file. Broken
// cross-reference tables are repaired by scanning the file for objects, as
// other readers do; Repaired reports when that happened. A nil opt means
// the zero Options.
//
// Objects and streams are read from ra later, on demand, so ra must stay
// readable and unchanged until the Reader is no longer used; ra.ReadAt is
// called from several goroutines when the Reader is used concurrently, as
// the io.ReaderAt contract allows. Open does not close ra.
//
// Errors: ErrPassword when the file is encrypted and neither the empty
// user password nor opt.Password opens it; an error wrapping
// ErrUnsupportedSecurity for a security handler or version it cannot
// decrypt; an error wrapping ErrMalformed when no usable cross-reference
// data, catalog or encryption dictionary can be found, even by repair.
func Open(ra io.ReaderAt, size int64, opt *Options) (*Reader, error) {
	r := &Reader{
		r:         ra,
		size:      size,
		xref:      map[uint32]xrefEntry{},
		cache:     map[uint32]Object{},
		objstms:   map[uint32]*objStream{},
		resolving: map[uint32]bool{},
	}
	r.applyDefaults(opt)
	head := make([]byte, min(size, 1024))
	n, _ := ra.ReadAt(head, 0)
	head = head[:n]
	i := bytes.Index(head, []byte("%PDF-"))
	if i < 0 {
		if !bytes.Contains(head, []byte("obj")) {
			return nil, fmt.Errorf("%w: no %%PDF header", ErrMalformed)
		}
		i = 0
	} else {
		r.hdrOff = int64(i)
		v := head[i+5:]
		j := 0
		for j < len(v) && j < 8 && (v[j] >= '0' && v[j] <= '9' || v[j] == '.') {
			j++
		}
		r.version = string(v[:j])
	}
	if err := r.loadXref(); err != nil || r.trailer["Root"] == nil {
		if err := r.repair(); err != nil {
			return nil, err
		}
	}
	if v, ok := r.resolve(r.trailer["Root"]).(Dict); ok {
		if n, ok := v["Version"].(Name); ok && string(n) > r.version {
			r.version = string(n)
		}
	} else if !r.repaired {
		if err := r.repair(); err != nil {
			return nil, err
		}
	}
	if err := r.initSecurity(); err != nil {
		return nil, err
	}
	return r, nil
}

// Version is the PDF version from the header, such as "1.7", or the
// catalog's /Version when that is newer. It is "" when the header is
// missing and the catalog names no version.
func (r *Reader) Version() string { return r.version }

// Trailer returns the trailer dictionary (for cross-reference streams, the
// stream's dictionary), merged across incremental updates: the newest
// value of each key wins. The Dict is the Reader's own: do not modify it.
func (r *Reader) Trailer() Dict { return r.trailer }

// Repaired reports whether the cross-reference data was broken and the
// object table was rebuilt by scanning the file.
func (r *Reader) Repaired() bool { return r.repaired }

// Encrypted reports whether the file is encrypted. Strings and streams
// returned by the Reader are already decrypted.
func (r *Reader) Encrypted() bool { return r.crypt != nil }

// Catalog returns the document catalog (/Root), resolved. It is nil only
// for a Reader whose catalog cannot be loaded, which Open normally
// rejects. The Dict is shared: do not modify it.
func (r *Reader) Catalog() Dict {
	d, _ := r.Resolve(r.trailer["Root"]).(Dict)
	return d
}

// Info returns the document information dictionary (/Info in the
// trailer), resolved, or nil when there is none. Its values may be
// indirect: pass them through Resolve and TextString. The Dict is shared:
// do not modify it.
func (r *Reader) Info() Dict {
	d, _ := r.Resolve(r.trailer["Info"]).(Dict)
	return d
}

// Updates returns the number of cross-reference sections read, which is
// the number of revisions: 1 for a file without incremental updates.
func (r *Reader) Updates() int { return max(1, len(r.sections)) }

// Objects returns the numbers of all objects in the cross-reference table
// that are in use, in increasing order. Some of them may fail to load
// (Object returns nil). The slice is newly allocated.
func (r *Reader) Objects() []uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []uint32
	for n, e := range r.xref {
		if e.kind != 0 && n != 0 {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (r *Reader) findStartxref() (int64, error) {
	for _, n := range []int64{1024, 16 << 10, 256 << 10} {
		n = min(n, r.size)
		tail := make([]byte, n)
		m, _ := r.r.ReadAt(tail, r.size-n)
		tail = tail[:m]
		i := bytes.LastIndex(tail, []byte("startxref"))
		if i < 0 {
			if n == r.size {
				break
			}
			continue
		}
		l := newMemLexer(tail[i+9:])
		t := l.token()
		if t.kind != tInt || t.i < 0 {
			return 0, fmt.Errorf("%w: bad startxref", ErrMalformed)
		}
		return t.i, nil
	}
	return 0, fmt.Errorf("%w: no startxref", ErrMalformed)
}

func (r *Reader) loadXref() error {
	off, err := r.findStartxref()
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	first := true
	for off >= 0 {
		if seen[off] || len(seen) > 4096 {
			break
		}
		seen[off] = true
		trailer, prev, err := r.loadSection(off)
		if err != nil && r.hdrOff > 0 {
			trailer, prev, err = r.loadSection(off + r.hdrOff)
		}
		if err != nil {
			if first {
				return err
			}
			break // a broken older section: keep what we have
		}
		r.sections = append(r.sections, off)
		if first {
			r.trailer = trailer
			first = false
		} else {
			for k, v := range trailer {
				if _, ok := r.trailer[k]; !ok && k != "Prev" && k != "XRefStm" {
					r.trailer[k] = v
				}
			}
		}
		off = prev
	}
	if r.trailer == nil {
		return fmt.Errorf("%w: no trailer", ErrMalformed)
	}
	return nil
}

// loadSection reads the cross-reference section at off, adding entries
// not already known, and returns its trailer and /Prev (-1 if none).
func (r *Reader) loadSection(off int64) (Dict, int64, error) {
	if off < 0 || off >= r.size {
		return nil, -1, fmt.Errorf("%w: xref offset %d out of range", ErrMalformed, off)
	}
	l := newFileLexer(r.r, r.size, off)
	t := l.token()
	var trailer Dict
	if t.kind == tKeyword && t.s == "xref" {
		var err error
		trailer, err = r.xrefTable(l)
		if err != nil {
			return nil, -1, err
		}
		if xs, ok := Int(trailer["XRefStm"]); ok {
			r.xrefStream(xs) // hybrid file; errors here are ignored
		}
	} else if t.kind == tKeyword && len(t.s) > 4 && t.s[:4] == "xref" {
		return nil, -1, fmt.Errorf("%w: bad xref keyword", ErrMalformed)
	} else {
		var err error
		trailer, err = r.xrefStream(off)
		if err != nil {
			return nil, -1, err
		}
	}
	prev := int64(-1)
	if p, ok := Int(trailer["Prev"]); ok {
		prev = p
	}
	return trailer, prev, nil
}

func (r *Reader) xrefTable(l *lexer) (Dict, error) {
	for {
		t := l.token()
		if t.kind == tKeyword && t.s == "trailer" {
			break
		}
		if t.kind != tInt {
			return nil, fmt.Errorf("%w: bad xref subsection", ErrMalformed)
		}
		c := l.token()
		if c.kind != tInt || c.i < 0 || t.i < 0 || c.i > 1<<24 {
			return nil, fmt.Errorf("%w: bad xref subsection", ErrMalformed)
		}
		start := t.i
		for k := int64(0); k < c.i; k++ {
			o, g, f := l.token(), l.token(), l.token()
			if o.kind != tInt || g.kind != tInt || f.kind != tKeyword || (f.s != "n" && f.s != "f") {
				return nil, fmt.Errorf("%w: bad xref entry", ErrMalformed)
			}
			// A common writer bug numbers the first subsection from 1
			// although it starts with object 0's free entry.
			if k == 0 && start == 1 && f.s == "f" && g.i == 65535 {
				start = 0
			}
			num := uint32(start + k)
			if _, ok := r.xref[num]; ok {
				continue
			}
			if f.s == "n" {
				if o.i == 0 && num != 0 {
					continue // "n" with offset 0 means missing
				}
				r.xref[num] = xrefEntry{kind: 1, off: o.i, gen: uint16(g.i)}
			} else {
				r.xref[num] = xrefEntry{kind: 0}
			}
		}
	}
	o, err := l.object(0)
	if err != nil {
		return nil, err
	}
	d, ok := o.(Dict)
	if !ok {
		return nil, fmt.Errorf("%w: trailer is not a dictionary", ErrMalformed)
	}
	return d, nil
}

func (r *Reader) xrefStream(off int64) (Dict, error) {
	obj, _, err := r.parseAt(off, 0, false)
	if err != nil {
		return nil, err
	}
	s, ok := obj.(*Stream)
	if !ok || s.Dict.Type() != "XRef" {
		return nil, fmt.Errorf("%w: no xref at %d", ErrMalformed, off)
	}
	data, err := r.decode(s, false)
	if err != nil {
		return nil, err
	}
	w, _ := s.Dict["W"].(Array)
	if len(w) < 3 {
		return nil, fmt.Errorf("%w: xref stream /W", ErrMalformed)
	}
	var ws [3]int
	rowLen := 0
	for i := range ws {
		v, _ := Int(w[i])
		if v < 0 || v > 8 {
			return nil, fmt.Errorf("%w: xref stream /W", ErrMalformed)
		}
		ws[i] = int(v)
		rowLen += int(v)
	}
	if rowLen == 0 {
		return nil, fmt.Errorf("%w: xref stream /W", ErrMalformed)
	}
	size, _ := Int(s.Dict["Size"])
	index, _ := s.Dict["Index"].(Array)
	if len(index) == 0 {
		index = Array{int64(0), size}
	}
	pos := 0
	field := func(n int, def int64) int64 {
		if n == 0 {
			return def
		}
		var v int64
		for i := 0; i < n; i++ {
			v = v<<8 | int64(data[pos+i])
		}
		pos += n
		return v
	}
	for i := 0; i+1 < len(index); i += 2 {
		start, _ := Int(index[i])
		count, _ := Int(index[i+1])
		if start < 0 || count < 0 {
			continue
		}
		for k := int64(0); k < count; k++ {
			if pos+rowLen > len(data) {
				return s.Dict, nil
			}
			typ := field(ws[0], 1)
			f2 := field(ws[1], 0)
			f3 := field(ws[2], 0)
			num := uint32(start + k)
			if _, ok := r.xref[num]; ok {
				continue
			}
			switch typ {
			case 0:
				r.xref[num] = xrefEntry{kind: 0}
			case 1:
				r.xref[num] = xrefEntry{kind: 1, off: f2, gen: uint16(f3)}
			case 2:
				r.xref[num] = xrefEntry{kind: 2, off: f2, idx: uint32(f3)}
			}
		}
	}
	return s.Dict, nil
}

// parseAt parses the indirect object at off. When want > 0 the object
// number must match; want 0 takes any header, so load never passes 0.
// decrypt applies string decryption.
func (r *Reader) parseAt(off int64, want uint32, decrypt bool) (Object, Ref, error) {
	if off < 0 || off >= r.size {
		return nil, Ref{}, fmt.Errorf("%w: object offset %d out of range", ErrMalformed, off)
	}
	l := newFileLexer(r.r, r.size, off)
	n, g, k := l.token(), l.token(), l.token()
	if n.kind != tInt || g.kind != tInt || k.kind != tKeyword || k.s != "obj" {
		return nil, Ref{}, fmt.Errorf("%w: no object at %d", ErrMalformed, off)
	}
	ref := Ref{Num: uint32(n.i), Gen: uint16(g.i)}
	if want > 0 && ref.Num != want {
		return nil, ref, fmt.Errorf("%w: object %d at %d is %d", ErrMalformed, want, off, ref.Num)
	}
	obj, err := l.object(0)
	if err != nil && obj == nil {
		return nil, ref, err
	}
	if kw, ok := obj.(keyword); ok {
		if kw == "endobj" {
			return nil, ref, nil
		}
		obj = nil
	}
	if decrypt && r.crypt != nil && ref != r.encRef {
		obj = r.crypt.decryptObject(obj, ref, 0)
	}
	d, ok := obj.(Dict)
	if !ok {
		return obj, ref, nil
	}
	t := l.token()
	if t.kind != tKeyword || t.s != "stream" {
		return obj, ref, nil
	}
	// Data starts after the EOL that follows "stream".
	start := l.offset()
	buf := make([]byte, 2)
	m, _ := r.r.ReadAt(buf, start)
	switch {
	case m >= 2 && buf[0] == '\r' && buf[1] == '\n':
		start += 2
	case m >= 1 && (buf[0] == '\n' || buf[0] == '\r'):
		start++
	}
	s := &Stream{Dict: d, Ref: ref, off: start, length: -1}
	length := int64(-1)
	switch lv := d["Length"].(type) {
	case int64:
		length = lv
	case float64:
		length = int64(lv)
	case Ref:
		if lv.Num != ref.Num {
			if v, ok := Int(r.resolve(lv)); ok {
				length = v
			}
		}
	}
	if length >= 0 && start+length <= r.size && r.endstreamAt(start+length) {
		s.length = length
	} else {
		s.length = r.findEndstream(start)
	}
	return s, ref, nil
}

// endstreamAt reports whether "endstream" follows off after whitespace.
func (r *Reader) endstreamAt(off int64) bool {
	buf := make([]byte, 32)
	n, _ := r.r.ReadAt(buf, off)
	buf = buf[:n]
	i := 0
	for i < len(buf) && isSpace(buf[i]) {
		i++
	}
	return bytes.HasPrefix(buf[i:], []byte("endstream")) || bytes.HasPrefix(buf[i:], []byte("endobj"))
}

// findEndstream searches for "endstream" from start and returns the data
// length, without the EOL before the keyword. The caller holds r.mu, or
// is Open.
func (r *Reader) findEndstream(start int64) int64 {
	at := r.endMarker(start)
	if at >= r.size {
		return r.size - start
	}
	end := at
	for end > start {
		var c [1]byte
		r.r.ReadAt(c[:], end-1)
		if c[0] != '\n' && c[0] != '\r' {
			break
		}
		end--
	}
	return end - start
}

// endBlock is the unit endMarker remembers its findings in.
const endBlock = 4096

// endMarker returns the offset of the first "endstream" or "endobj" at or
// after start, or the file size when there is none.
//
// For each block of the file it has read, it remembers the first marker
// at or after the block's start, so a search reads the rest of its own
// block and then only blocks no earlier search read. A file of many
// streams with wrong /Length values and few or no markers costs one pass
// over the file in whatever order its streams are resolved: remembering
// only the last search's range let reverse order read the file once per
// stream.
func (r *Reader) endMarker(start int64) int64 {
	if start >= r.size {
		return r.size
	}
	start = max(start, 0)
	if r.endMarks == nil {
		r.endMarks = map[int64]int64{}
	}
	buf := make([]byte, endBlock+16)
	b := start / endBlock
	if at := r.markIn(buf, start, (b+1)*endBlock); at >= 0 {
		return at
	}
	// The first marker at or after block b+1: the first block on that
	// is remembered or holds one gives it, and every block before that
	// one has the same answer.
	at, k := r.size, b+1
	for ; k*endBlock < r.size; k++ {
		if v, ok := r.endMarks[k]; ok {
			at = v
			break
		}
		if m := r.markIn(buf, k*endBlock, (k+1)*endBlock); m >= 0 {
			at = m
			r.endMarks[k] = m
			break
		}
	}
	for j := b + 1; j < k; j++ {
		r.endMarks[j] = at
	}
	return at
}

// markIn returns the offset of the first marker starting in [from, to),
// or -1, reading into buf, which holds a block and a marker.
func (r *Reader) markIn(buf []byte, from, to int64) int64 {
	to = min(to, r.size)
	if from >= to {
		return -1
	}
	n, _ := r.r.ReadAt(buf[:to-from+int64(len("endstream"))-1], from)
	b := buf[:n]
	i := bytes.Index(b, []byte("endstream"))
	if j := bytes.Index(b, []byte("endobj")); j >= 0 && (i < 0 || j < i) {
		i = j
	}
	if i < 0 || from+int64(i) >= to {
		return -1
	}
	return from + int64(i)
}

// Resolve follows indirect references until it reaches a direct object
// and returns it; an o that is not a Ref is returned as is. A missing,
// free or broken object, a reference cycle, or a chain longer than 32
// resolves to nil, as does an object that cannot be loaded because
// Options.MaxDecodeTotal is spent ([ErrDecodeBudget]); that nil is not
// cached, nor is anything loaded while another object it needed was
// refused. Use ResolveErr to tell the two apart. Only o itself is
// resolved: Arrays and Dicts may still hold Refs. The result is cached
// and shared: do not modify it.
func (r *Reader) Resolve(o Object) Object {
	if _, ok := o.(Ref); !ok {
		return o
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolve(o)
}

// ResolveErr is Resolve with an error. The error is nil unless the object
// could not be loaded for a reason other than the file's content; today
// that is only Options.MaxDecodeTotal being spent (an error wrapping
// [ErrDecodeBudget]). A missing or free object gives nil and no error.
func (r *Reader) ResolveErr(o Object) (Object, error) {
	if _, ok := o.(Ref); !ok {
		return o, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.refused
	o = r.resolve(o)
	return o, r.refusedSince(o, n)
}

// refusedSince returns the error for a nil result o when an object was
// refused by MaxDecodeTotal since the refusal count was n.
func (r *Reader) refusedSince(o Object, n int) error {
	if o == nil && r.refused != n {
		return fmt.Errorf("%w: object not loaded", ErrDecodeBudget)
	}
	return nil
}

func (r *Reader) resolve(o Object) Object {
	for i := 0; i < 32; i++ {
		ref, ok := o.(Ref)
		if !ok {
			return o
		}
		o = r.object(ref)
	}
	return nil
}

// Object returns the object with the given object number, or nil when it
// is missing, free or cannot be parsed, or when it cannot be loaded because
// Options.MaxDecodeTotal is spent ([ErrDecodeBudget]); that nil is not
// cached, nor is anything loaded while another object it needed was
// refused, so the object may load later; use ObjectErr to tell the two
// apart. The generation number in ref is ignored. Unlike Resolve, a
// stored object that is itself a Ref is returned without following it.
// The result is cached and shared: do not modify it.
func (r *Reader) Object(ref Ref) Object {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.object(ref)
}

// ObjectErr is Object with an error. The error is nil unless the object
// could not be loaded for a reason other than the file's content; today
// that is only Options.MaxDecodeTotal being spent (an error wrapping
// [ErrDecodeBudget]). A missing or free object gives nil and no error.
func (r *Reader) ObjectErr(ref Ref) (Object, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.refused
	o := r.object(ref)
	return o, r.refusedSince(o, n)
}

func (r *Reader) object(ref Ref) Object {
	if o, ok := r.cache[ref.Num]; ok {
		return o
	}
	if r.resolving[ref.Num] {
		return nil
	}
	r.resolving[ref.Num] = true
	defer delete(r.resolving, ref.Num)
	before := r.refused
	o, err := r.load(ref.Num)
	if errors.Is(err, ErrDecodeBudget) {
		r.refused++
		return nil // not cached: a refusal is not what the file holds
	}
	if err != nil {
		o = nil
	}
	if r.refused != before {
		// Another object was refused while this one loaded (an
		// indirect /Filter, or the object stream holding its object
		// stream), so the result may be shaped by the refusal rather
		// than the file, and it surfaced as some other error or none.
		// Not cached, so every later call meets the refusal again and
		// ObjectErr and ResolveErr keep reporting it (issue #88).
		return o
	}
	if len(r.cache) > 1<<20 {
		clear(r.cache)
	}
	r.cache[ref.Num] = o
	return o
}

func (r *Reader) load(num uint32) (Object, error) {
	if num == 0 {
		// Object 0 is the head of the free list, never an object, even
		// when the xref marks it in use. parseAt would take any header
		// at its offset, and the result would carry another object's Ref.
		return nil, nil
	}
	e, ok := r.xref[num]
	if !ok {
		if !r.repaired {
			if off, ok := r.scanFor(num); ok {
				o, _, err := r.parseAt(off, num, true)
				return o, err
			}
		}
		return nil, nil
	}
	switch e.kind {
	case 1:
		o, _, err := r.parseAt(e.off, num, true)
		if err != nil && r.hdrOff > 0 {
			o, _, err = r.parseAt(e.off+r.hdrOff, num, true)
		}
		if err != nil {
			if off, ok := r.scanFor(num); ok {
				o, _, err = r.parseAt(off, num, true)
			}
		}
		return o, err
	case 2:
		return r.fromObjStream(uint32(e.off), num, e.idx)
	}
	return nil, nil
}

func (r *Reader) fromObjStream(snum, num, idx uint32) (Object, error) {
	os, ok := r.objstms[snum]
	if !ok {
		before := r.refused
		os = r.loadObjStream(snum, nil)
		if r.refused == before {
			r.keepObjStream(snum, os)
		}
	}
	if os.err != nil {
		return nil, os.err
	}
	if idx < uint32(len(os.nums)) && os.nums[idx] == num {
		return r.objStreamObject(snum, os, int(idx))
	}
	if os.index == nil {
		// Built once: a scan per lookup would cost N lookups of N.
		os.index = make(map[uint32]int, len(os.nums))
		for i := len(os.nums) - 1; i >= 0; i-- {
			os.index[os.nums[i]] = i
		}
	}
	if i, ok := os.index[num]; ok {
		return r.objStreamObject(snum, os, i)
	}
	return nil, fmt.Errorf("%w: object %d not in object stream %d", ErrMalformed, num, snum)
}

// maxObjStreamKeep bounds the decoded object-stream data a Reader holds
// for parsing members on demand. Past it the oldest held stream drops its
// data, keeping its header, index and parsed members; it is decoded
// again, and charged to MaxDecodeTotal again, only when a member not yet
// parsed is asked for. Dropping every held stream at once, and charging a
// second decode nothing, let two large streams resolved alternately
// decode without bound.
const maxObjStreamKeep = 256 << 20

// keepObjStream adds a newly loaded object stream to r.objstms. One
// refused by MaxDecodeTotal is not kept: the refusal is not what the file
// holds. Callers also skip it when another object was refused while it
// loaded (issue #88).
func (r *Reader) keepObjStream(snum uint32, os *objStream) {
	if errors.Is(os.err, ErrDecodeBudget) {
		return
	}
	r.objstms[snum] = os
	r.holdObjStream(snum, os)
}

// holdObjStream records that os holds its decoded data, dropping the data
// of the oldest held streams until the total fits.
func (r *Reader) holdObjStream(snum uint32, os *objStream) {
	if len(os.data) == 0 {
		return
	}
	keep := r.objstmKeep
	if keep <= 0 {
		keep = maxObjStreamKeep
	}
	for len(r.objstmHeld) > 0 && r.objstmBytes+int64(len(os.data)) > keep {
		old := r.objstms[r.objstmHeld[0]]
		r.objstmHeld = r.objstmHeld[1:]
		if old != nil && old.data != nil {
			r.objstmBytes -= int64(len(old.data))
			old.data = nil
		}
	}
	r.objstmBytes += int64(len(os.data))
	r.objstmHeld = append(r.objstmHeld, snum)
}

// dropObjStreams forgets every object stream, after the cross-reference
// data or the decryption key changed.
func (r *Reader) dropObjStreams() {
	clear(r.objstms)
	r.objstmHeld = nil
	r.objstmBytes = 0
}

// reloadObjStream decodes the data of an evicted object stream again.
// The decode is charged in full on every reload.
func (r *Reader) reloadObjStream(snum uint32, os *objStream) error {
	again := r.loadObjStream(snum, &pass{every: true})
	if again.err != nil {
		return again.err
	}
	if int64(len(again.data)) != os.size {
		return fmt.Errorf("%w: object stream %d changed", ErrMalformed, snum)
	}
	os.data = again.data
	r.holdObjStream(snum, os)
	return nil
}

// objStreamObject parses object i of an object stream the first time it
// is asked for. Entries sharing an offset share the parsed object. Parsing
// all of a stream up front let a few kilobytes of header, N entries naming
// one large array, build N copies of it; the bytes parsed are also charged
// to Options.MaxDecodeTotal, since entries at different offsets can still
// each cover most of the stream.
//
// Once the total is spent, members of a stream whose data is held are
// still parsed, up to the stream's size in bytes: the decode they come
// from was paid for.
func (r *Reader) objStreamObject(snum uint32, os *objStream, i int) (Object, error) {
	off := os.offs[i]
	// off < 0 is a defensive guard: loadObjStream never stores one.
	if off < 0 || off > os.size {
		return nil, nil
	}
	if o, ok := os.parsed[off]; ok {
		return o, nil
	}
	spent := false
	if r.opt.MaxDecodeTotal >= 0 {
		r.budgetMu.Lock()
		spent = r.decoded >= r.opt.MaxDecodeTotal
		r.budgetMu.Unlock()
	}
	if os.data == nil && os.size > 0 {
		if spent {
			return nil, ErrDecodeBudget
		}
		if err := r.reloadObjStream(snum, os); err != nil {
			return nil, err
		}
	}
	if spent && os.spare >= os.size {
		return nil, ErrDecodeBudget
	}
	l := newMemLexer(os.data)
	l.seek(off)
	o, err := l.object(0)
	if err != nil {
		o = nil
	}
	if _, ok := o.(keyword); ok {
		o = nil
	}
	n := l.offset() - off
	if n < 0 {
		// Defensive guard, not reachable while off is in [0, size]: a
		// negative charge would refund MaxDecodeTotal.
		n = 0
	}
	if spent {
		os.spare += n
	} else if r.opt.MaxDecodeTotal >= 0 {
		// Charge up to the limit; the rest counts as parsed from the
		// paid-for data, as once the total is spent, so the total never
		// passes the limit.
		r.budgetMu.Lock()
		left := max(0, r.opt.MaxDecodeTotal-r.decoded)
		c := min(n, left)
		r.decoded += c
		r.budgetMu.Unlock()
		os.spare += n - c
	}
	if os.parsed == nil {
		os.parsed = map[int64]Object{}
	}
	os.parsed[off] = o
	return o, nil
}

// loadObjStream decodes object stream snum, charging the decode to ps
// (to the stream itself when nil), and reads its header.
func (r *Reader) loadObjStream(snum uint32, ps *pass) *objStream {
	s, ok := r.object(Ref{Num: snum}).(*Stream)
	if !ok {
		return &objStream{err: fmt.Errorf("%w: object stream %d missing", ErrMalformed, snum)}
	}
	p := r.plan(s)
	data, last, err := r.runPlan(&p, false, r.passFor(s, ps), nil)
	if err == nil && last != nil {
		err = ErrImageFilter
	}
	if err != nil {
		return &objStream{err: err}
	}
	n, _ := Int(s.Dict["N"])
	first, _ := Int(s.Dict["First"])
	if n < 0 || n > int64(len(data))/2+1 || first < 0 || first > int64(len(data)) {
		return &objStream{err: fmt.Errorf("%w: object stream %d header", ErrMalformed, snum)}
	}
	l := newMemLexer(data[:first])
	os := &objStream{data: data, size: int64(len(data))}
	for i := int64(0); i < n; i++ {
		a, b := l.token(), l.token()
		if a.kind != tInt || b.kind != tInt || a.i < 0 || b.i < 0 {
			break
		}
		// An entry past the data gets an offset objStreamObject answers
		// with null. Checked before adding: an offset near 2^63 wrapped
		// first+b.i negative, the lexer clamped the seek to 0, and the
		// charge n (about 2^63) overflowed the r.decoded total. This is
		// the check that
		// matters; the off and n guards in objStreamObject and the one in
		// spend are defensive.
		off := os.size + 1
		if b.i <= os.size-first {
			off = first + b.i
		}
		os.nums = append(os.nums, uint32(a.i))
		os.offs = append(os.offs, off)
	}
	return os
}
