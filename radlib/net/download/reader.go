package download

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// Defaults and limits for ReaderOptions.
const (
	// DefaultBlockSize is the size of one Range request and cache block.
	DefaultBlockSize = 256 << 10
	// DefaultCacheBlocks is the number of blocks a Reader keeps.
	DefaultCacheBlocks = 16
	// MaxBlockSize is the largest BlockSize accepted.
	MaxBlockSize = 64 << 20
	// MaxCacheBytes is the largest BlockSize times CacheBlocks accepted.
	MaxCacheBytes = 1 << 30
	// DefaultIdleTimeout is how long a Reader's request waits for the
	// server's next byte unless ReaderOptions.IdleTimeout says otherwise.
	//
	// Experimental: new in 1.3.
	DefaultIdleTimeout = time.Minute
)

// Errors returned by NewReader and a Reader's methods.
var (
	// ErrNoRange is returned when the server does not answer Range
	// requests with the part asked for: it sends the whole of a file
	// larger than one block, or no file size.
	ErrNoRange = errors.New("download: server does not support range requests")
	// ErrChanged is returned when the remote file changed since NewReader
	// looked at it: its validator or size differs, so its bytes can no
	// longer be read together with the ones read before.
	ErrChanged = errors.New("download: remote file changed")
)

// ReaderOptions configure NewReader. A nil *ReaderOptions means all
// defaults.
type ReaderOptions struct {
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client

	// Header holds extra request header fields, such as Authorization
	// or User-Agent, sent with every request. Range, If-Range and
	// Accept-Encoding are set by the package and override these. On a
	// redirect to a host that is neither the first one nor a subdomain
	// of it, net/http drops Authorization and Cookie but not other
	// fields: for a token in a field of its own, set
	// Client.CheckRedirect.
	Header http.Header

	// Retry is the retry policy for network errors and transient
	// statuses of each request; nil means net/retry's defaults.
	// MaxAttempts 1 turns retrying off.
	Retry *retry.Options

	// Limiter caps the bandwidth, one token per byte; nil means no
	// limit. It may be shared with downloads.
	Limiter *retry.Limiter

	// BlockSize is the number of bytes asked for in one Range request
	// and kept as one cache block. Zero means DefaultBlockSize; it must
	// not be over MaxBlockSize.
	BlockSize int

	// CacheBlocks is the number of blocks kept, least recently used
	// dropped first. Zero means DefaultCacheBlocks. BlockSize times
	// CacheBlocks must not be over MaxCacheBytes.
	CacheBlocks int

	// ReadAhead is how many blocks past the one being read are fetched in
	// the background while reads go forward, so that what reads on, such
	// as a media player, does not wait for a round trip at every block.
	// Zero means none. It is held below CacheBlocks; a file that is read
	// at two places in turn, as picture and sound can be, needs
	// CacheBlocks of at least twice ReadAhead plus two.
	//
	// Experimental: new in 1.3.
	ReadAhead int

	// IdleTimeout is how long a request may wait for the server's answer
	// or its next bytes before it is given up and tried again by Retry.
	// Zero means DefaultIdleTimeout, negative no limit.
	//
	// Experimental: new in 1.3.
	IdleTimeout time.Duration
}

// Reader reads a remote file at any offset with HTTP Range requests
// (RFC 9110, section 14), one block at a time, and keeps the blocks it
// read in a small cache. It implements io.ReaderAt, io.ReadSeeker and
// io.Closer, so it can back archive/zip, io.SectionReader or a media
// demuxer without downloading the whole file.
//
// Every request after the first carries the file's validator (a strong
// ETag, else Last-Modified) as If-Range, and every answer is checked
// against the size and validator the first one gave: a file that
// changed on the server fails with ErrChanged instead of mixing old and
// new bytes. A server that sends neither validator is checked by size
// only.
//
// ReadAt and ReadAtContext are safe for concurrent use; a block that
// several calls need at once is fetched once. Read and Seek share one
// offset and, as with os.File, must not be called concurrently with
// each other.
type Reader struct {
	url  string
	opt  ReaderOptions
	size int64
	val  validator
	hdr  http.Header

	// life ends when Close is called. It is the Reader's own lifetime,
	// not a caller's context: requests run under the caller's context
	// and are also stopped by Close.
	life   context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	blocks map[int64]*readerBlock
	lru    list.List // of *readerBlock, most recent first
	closed bool
	ahead  int // blocks being fetched ahead
	// held stops reading ahead after it failed, until a block that was
	// asked for arrives, so that a server that refuses is not asked again
	// with every read.
	held bool

	posMu sync.Mutex
	pos   int64
}

// readerBlock is one cached block, or one being fetched.
type readerBlock struct {
	idx  int64
	done chan struct{} // closed when data or err is set
	data []byte
	err  error
	elem *list.Element
}

// NewReader opens rawURL for reading with Range requests. It asks for
// the first block at once, which tells the file's size and validator;
// ctx bounds that request only. It fails with ErrNoRange when the
// server answers without a byte range and a file size, with a
// *StatusError for a status that is not worth retrying, with an error
// wrapping retry.ErrExhausted when the retries ran out, and with an
// error wrapping ctx.Err() when ctx ended.
func NewReader(ctx context.Context, rawURL string, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	if o.BlockSize == 0 {
		o.BlockSize = DefaultBlockSize
	}
	if o.CacheBlocks == 0 {
		o.CacheBlocks = DefaultCacheBlocks
	}
	if o.BlockSize < 0 || o.BlockSize > MaxBlockSize {
		return nil, fmt.Errorf("download: BlockSize %d out of range (1 to %d)", o.BlockSize, MaxBlockSize)
	}
	if o.CacheBlocks < 0 || int64(o.BlockSize)*int64(o.CacheBlocks) > MaxCacheBytes {
		return nil, fmt.Errorf("download: CacheBlocks %d out of range (cache over %d bytes)", o.CacheBlocks, MaxCacheBytes)
	}
	o.ReadAhead = max(min(o.ReadAhead, o.CacheBlocks-1), 0)
	if o.IdleTimeout == 0 {
		o.IdleTimeout = DefaultIdleTimeout
	}
	if _, err := redact.Parse(rawURL); err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if _, err := http.NewRequest(http.MethodGet, rawURL, nil); err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	r := &Reader{url: rawURL, opt: o, size: -1, blocks: make(map[int64]*readerBlock)}
	var first []byte
	err := r.retry(ctx, func(ctx context.Context) error {
		var err error
		first, err = r.open(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	r.life, r.cancel = context.WithCancel(context.Background())
	if len(first) > 0 {
		b := &readerBlock{idx: 0, done: make(chan struct{}), data: first}
		close(b.done)
		b.elem = r.lru.PushFront(b)
		r.blocks[0] = b
	}
	return r, nil
}

// Size returns the size of the remote file in bytes.
func (r *Reader) Size() int64 { return r.size }

// Header returns the header of the first response, for fields such as
// Content-Type or Last-Modified. It must not be modified.
func (r *Reader) Header() http.Header { return r.hdr }

// ReadAt reads len(p) bytes at offset off, as io.ReaderAt says: it
// returns fewer only with an error, io.EOF at the end of the file. The
// requests it makes are stopped by Close; use ReadAtContext to bound
// them with a context as well.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	return r.ReadAtContext(context.Background(), p, off)
}

// ReadAtContext is ReadAt with a context for the requests it makes. It
// returns an error wrapping ctx.Err() when ctx ends first.
func (r *Reader) ReadAtContext(ctx context.Context, p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("download: negative offset")
	}
	if r.isClosed() {
		return 0, fmt.Errorf("download: %w", fs.ErrClosed)
	}
	n := 0
	for n < len(p) {
		at := off + int64(n)
		if at >= r.size {
			return n, io.EOF
		}
		bs := int64(r.opt.BlockSize)
		if r.opt.ReadAhead > 0 {
			r.readAhead(at / bs)
		}
		data, err := r.block(ctx, at/bs)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], data[at%bs:])
	}
	return n, nil
}

// Read reads from the current offset and moves it on.
func (r *Reader) Read(p []byte) (int, error) {
	r.posMu.Lock()
	defer r.posMu.Unlock()
	if r.isClosed() {
		return 0, fmt.Errorf("download: %w", fs.ErrClosed)
	}
	if r.pos >= r.size {
		return 0, io.EOF
	}
	// One block at most: Read may return less than len(p).
	bs := int64(r.opt.BlockSize)
	if end := (r.pos/bs + 1) * bs; int64(len(p)) > end-r.pos {
		p = p[:end-r.pos]
	}
	n, err := r.ReadAt(p, r.pos)
	r.pos += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// Seek sets the offset for the next Read, as io.Seeker says. An offset
// past the end is allowed; Read there returns io.EOF.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	r.posMu.Lock()
	defer r.posMu.Unlock()
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = r.pos
	case io.SeekEnd:
		base = r.size
	default:
		return 0, errors.New("download: invalid whence")
	}
	if offset > math.MaxInt64-base { // base >= 0
		return 0, errors.New("download: offset overflows int64")
	}
	offset += base
	if offset < 0 {
		return 0, errors.New("download: negative offset")
	}
	r.pos = offset
	return offset, nil
}

// Close stops the requests in progress, drops the cache and makes
// later reads fail with fs.ErrClosed. It returns nil.
func (r *Reader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		r.cancel()
		r.blocks = nil
		r.lru.Init()
	}
	return nil
}

// isClosed reports whether Close was called.
func (r *Reader) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// testHookBlockWait, when set by a test, is called when a caller starts
// waiting for a block another caller fetches.
var testHookBlockWait func()

// block returns the data of block idx, from the cache or the server.
func (r *Reader) block(ctx context.Context, idx int64) ([]byte, error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, fmt.Errorf("download: %w", fs.ErrClosed)
		}
		b := r.blocks[idx]
		if b == nil {
			b = &readerBlock{idx: idx, done: make(chan struct{})}
			b.elem = r.lru.PushFront(b)
			r.blocks[idx] = b
			r.evict()
			r.mu.Unlock()
			data, err := r.fetch(ctx, idx)
			r.mu.Lock()
			r.held = r.held && err != nil
			r.fetched(b, data, err)
			r.mu.Unlock()
			return data, err
		}
		r.lru.MoveToFront(b.elem)
		r.mu.Unlock()
		if testHookBlockWait != nil {
			testHookBlockWait()
		}
		select {
		case <-b.done:
		case <-ctx.Done():
			return nil, fmt.Errorf("download: %w", ctx.Err())
		}
		if b.err == nil {
			return b.data, nil
		}
		if ctx.Err() == nil && (errors.Is(b.err, context.Canceled) || errors.Is(b.err, context.DeadlineExceeded)) {
			continue // another caller's context ended; fetch it ourselves
		}
		return nil, b.err
	}
}

// fetched gives a block what was fetched for it. r.mu is held.
func (r *Reader) fetched(b *readerBlock, data []byte, err error) {
	b.data, b.err = data, err
	if err != nil && !r.closed && r.blocks[b.idx] == b {
		// Not cached: the next call tries again.
		delete(r.blocks, b.idx)
		r.lru.Remove(b.elem)
	}
	close(b.done)
}

// readAhead starts fetching the blocks after idx, which is about to be
// read, if reads are going forward: from the start of the file, or from a
// block that is here.
func (r *Reader) readAhead(idx int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.held || idx > 0 && r.blocks[idx-1] == nil {
		return
	}
	// What is being read must not be what makes room.
	if b := r.blocks[idx]; b != nil {
		r.lru.MoveToFront(b.elem)
	}
	last := (r.size - 1) / int64(r.opt.BlockSize)
	for next := idx + 1; next <= min(idx+int64(r.opt.ReadAhead), last) && r.ahead < r.opt.ReadAhead; next++ {
		if r.blocks[next] != nil {
			continue
		}
		b := &readerBlock{idx: next, done: make(chan struct{})}
		b.elem = r.lru.PushFront(b)
		r.blocks[next] = b
		r.ahead++
		r.evict()
		go func() {
			data, err := r.fetch(context.Background(), b.idx)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.ahead--
			r.held = r.held || err != nil
			r.fetched(b, data, err)
		}()
	}
}

// evict drops the least recently used finished blocks over the cache
// size. Blocks being fetched stay until they are done. r.mu is held.
func (r *Reader) evict() {
	over := r.lru.Len() - r.opt.CacheBlocks
	for e := r.lru.Back(); e != nil && over > 0; {
		prev := e.Prev()
		b := e.Value.(*readerBlock)
		select {
		case <-b.done:
			r.lru.Remove(e)
			delete(r.blocks, b.idx)
			over--
		default:
		}
		e = prev
	}
}

// retry calls fn with net/retry's backoff, giving errors the package's
// prefix.
func (r *Reader) retry(ctx context.Context, fn func(context.Context) error) error {
	b := retry.NewBackoff(r.opt.Retry)
	for {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		if werr := b.Wait(ctx, err); werr != nil {
			return prefix(werr)
		}
	}
}

// fetch gets block idx from the server, under ctx and the Reader's
// lifetime.
func (r *Reader) fetch(ctx context.Context, idx int64) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()
	first := idx * int64(r.opt.BlockSize)
	last := min(first+int64(r.opt.BlockSize), r.size) - 1
	var data []byte
	err := r.retry(ctx, func(ctx context.Context) error {
		var err error
		data, err = r.fetchOnce(ctx, first, last)
		return err
	})
	if err != nil && r.life.Err() != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("download: %w", fs.ErrClosed)
	}
	return data, err
}

func (r *Reader) request(ctx context.Context, first, last int64, ifRange bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("download: %w", err))
	}
	for k, v := range r.opt.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", first, last))
	req.Header.Del("If-Range")
	if ifRange && r.val.ok() {
		req.Header.Set("If-Range", r.val.ifRange())
	}
	client := r.opt.Client
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

// idle gives up a request that the server leaves waiting.
type idle struct {
	d      time.Duration
	timer  *time.Timer // nil: no limit
	cancel context.CancelFunc
	fired  atomic.Bool
}

// watch returns a context for one request that ends when the server is
// silent for too long. The clock runs until answered is called, and then
// while the answer's body is being read.
func (r *Reader) watch(ctx context.Context) (context.Context, *idle) {
	ctx, cancel := context.WithCancel(ctx)
	w := &idle{d: r.opt.IdleTimeout, cancel: cancel}
	if w.d > 0 {
		w.timer = time.AfterFunc(w.d, func() {
			w.fired.Store(true)
			cancel()
		})
	}
	return ctx, w
}

// answered stops the clock and makes resp's body start it for every read.
func (w *idle) answered(resp *http.Response) {
	if w.timer != nil {
		w.timer.Stop()
		resp.Body = &watchedBody{resp.Body, w}
	}
}

// err returns err, or what says that the request was given up, which is
// worth another try.
func (w *idle) err(err error) error {
	if err != nil && w.fired.Load() {
		return fmt.Errorf("download: nothing from the server for %v: %w", w.d, os.ErrDeadlineExceeded)
	}
	return err
}

func (w *idle) stop() {
	if w.timer != nil {
		w.timer.Stop()
	}
	w.cancel()
}

type watchedBody struct {
	io.ReadCloser
	w *idle
}

func (b *watchedBody) Read(p []byte) (int, error) {
	b.w.timer.Reset(b.w.d)
	defer b.w.timer.Stop()
	return b.ReadCloser.Read(p)
}

// open makes the first request: it learns the size and validator and
// returns the first block.
func (r *Reader) open(ctx context.Context) (data []byte, err error) {
	ctx, w := r.watch(ctx)
	defer w.stop()
	defer func() { err = w.err(err) }()
	resp, err := r.request(ctx, 0, int64(r.opt.BlockSize)-1, false)
	if err != nil {
		return nil, err
	}
	w.answered(resp)
	defer resp.Body.Close()
	if err := retry.ResponseError(resp); err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		first, last, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || size < 0 || first != 0 || last != min(int64(r.opt.BlockSize), size)-1 {
			return nil, retry.Permanent(ErrNoRange)
		}
		r.size = size
	case http.StatusRequestedRangeNotSatisfiable:
		// Nothing at offset 0: an empty file.
		if _, _, size, ok := parseContentRange(resp.Header.Get("Content-Range")); !ok || size != 0 {
			return nil, retry.Permanent(ErrNoRange)
		}
		r.size = 0
	case http.StatusOK:
		// The whole file. That will do when it fits in the first block
		// (net/http answers so for an empty file), which then is never
		// asked for again.
		if resp.ContentLength < 0 || resp.ContentLength > int64(r.opt.BlockSize) {
			return nil, retry.Permanent(ErrNoRange)
		}
		r.size = resp.ContentLength
	default:
		return nil, retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
	}
	r.val = validatorOf(resp)
	r.val.length = r.size
	r.hdr = resp.Header
	if r.size == 0 {
		return nil, nil
	}
	return r.readBody(ctx, resp.Body, min(int64(r.opt.BlockSize), r.size))
}

// fetchOnce makes one request for bytes first to last.
func (r *Reader) fetchOnce(ctx context.Context, first, last int64) (data []byte, err error) {
	ctx, w := r.watch(ctx)
	defer w.stop()
	defer func() { err = w.err(err) }()
	resp, err := r.request(ctx, first, last, true)
	if err != nil {
		return nil, err
	}
	w.answered(resp)
	defer resp.Body.Close()
	if err := retry.ResponseError(resp); err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		if r.val.ok() {
			return nil, retry.Permanent(ErrChanged) // If-Range did not match
		}
		return nil, retry.Permanent(ErrNoRange)
	case http.StatusRequestedRangeNotSatisfiable:
		return nil, retry.Permanent(ErrChanged) // the file got shorter
	default:
		return nil, retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
	}
	f, l, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
	if ok && size >= 0 && size != r.size {
		return nil, retry.Permanent(ErrChanged)
	}
	if !ok || f != first || l != last {
		return nil, retry.Permanent(fmt.Errorf("%w: got %q for bytes %d-%d", ErrNoRange, resp.Header.Get("Content-Range"), first, last))
	}
	if r.val.conflicts(resp) {
		return nil, retry.Permanent(ErrChanged)
	}
	return r.readBody(ctx, resp.Body, last-first+1)
}

// readBody reads exactly n bytes of body. A short body is an error worth
// retrying.
func (r *Reader) readBody(ctx context.Context, body io.Reader, n int64) ([]byte, error) {
	if r.opt.Limiter != nil {
		body = retry.NewReader(ctx, body, r.opt.Limiter)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(body, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf, nil
}
