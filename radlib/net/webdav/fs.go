package webdav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// FS is a read-only fs.FS view of a collection, for code that takes an
// fs.FS (fs.WalkDir, template.ParseFS, archive/zip through Open's
// io.ReaderAt). Create it with Client.FS. It is safe for concurrent use.
//
// fs.FS calls take no context, so each call waits at most
// Options.FSTimeout for response headers; reading a file's body is not
// timed. Close cancels every request in flight, and calls after it fail
// with fs.ErrClosed.
//
// Files have mode 0444 and directories fs.ModeDir|0555. Directory
// entries are sorted by name; members whose name holds "/" or NUL, or is
// "." or "..", and members that are not direct children, are skipped.
// Files opened with Open also implement io.Seeker and io.ReaderAt using
// Range requests. A file that changes while it is read fails with
// ErrPreconditionFailed instead of mixing two versions, as far as the
// server's ETags tell: the one seen at Open, or else the first answer's
// (nginx lists none), is sent as If-Match and compared with each answer's.
// Servers without Range support still work: the data before the offset is
// read and dropped.
type FS struct {
	c      *Client
	root   string // reference ending in "/", or "" for the endpoint
	ctx    context.Context
	cancel context.CancelFunc
}

// FS returns a read-only fs.FS rooted at collection root (a reference,
// as for List). An empty root is the endpoint itself. It does no I/O.
func (c *Client) FS(root string) *FS {
	if root != "" && !strings.HasSuffix(root, "/") {
		root += "/"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &FS{c: c, root: root, ctx: ctx, cancel: cancel}
}

// Close cancels every request in flight. Later calls, and reads of files
// already open, fail with fs.ErrClosed. Close always returns nil.
func (f *FS) Close() error {
	f.cancel()
	return nil
}

func (f *FS) ref(op, name string) (string, error) {
	// A backslash is refused too: servers on Windows may read it as "/",
	// and "..\\x" would then leave the root.
	if !fs.ValidPath(name) || strings.ContainsRune(name, '\\') {
		return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if f.ctx.Err() != nil {
		return "", &fs.PathError{Op: op, Path: name, Err: fs.ErrClosed}
	}
	if name == "." {
		return f.root, nil
	}
	return f.root + name, nil
}

// call returns a context for one call and a stop function that ends its
// header timeout.
func (f *FS) call() (context.Context, context.CancelFunc, func()) {
	ctx, cancel := context.WithCancel(f.ctx)
	if f.c.fsTimeout < 0 {
		return ctx, cancel, func() {}
	}
	t := time.AfterFunc(f.c.fsTimeout, cancel)
	return ctx, cancel, func() { t.Stop() }
}

func (f *FS) pathErr(op, name string, err error) error {
	if f.ctx.Err() != nil {
		err = fs.ErrClosed
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

func baseName(name string) string {
	if name == "." {
		return "."
	}
	return path.Base(name)
}

// named is a FileInfo whose Name is the name the caller used.
type named struct {
	fs.FileInfo
	name string
}

func (n named) Name() string { return n.name }

func (f *FS) stat(op, name string) (*Resource, error) {
	ref, err := f.ref(op, name)
	if err != nil {
		return nil, err
	}
	ctx, cancel, stop := f.call()
	defer cancel()
	r, err := f.c.Stat(ctx, ref)
	stop()
	if err != nil {
		return nil, f.pathErr(op, name, err)
	}
	return r, nil
}

// Stat returns the FileInfo for name.
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	r, err := f.stat("stat", name)
	if err != nil {
		return nil, err
	}
	return named{r.Info(), baseName(name)}, nil
}

// ReadDir lists directory name, sorted by name.
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	ref, err := f.ref("readdir", name)
	if err != nil {
		return nil, err
	}
	if ref != "" && !strings.HasSuffix(ref, "/") {
		ref += "/"
	}
	ctx, cancel, stop := f.call()
	defer cancel()
	rs, err := f.c.List(ctx, ref)
	stop()
	if err != nil {
		return nil, f.pathErr("readdir", name, err)
	}
	// List cannot tell a file from a directory with no members; a file
	// answers Depth 1 with itself only, which List drops.
	if len(rs) == 0 {
		r, err := f.stat("readdir", name)
		if err != nil {
			return nil, err
		}
		if !r.Collection {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
		}
	}
	dir := ""
	if u, err := f.c.url(ref); err == nil {
		dir = trimSlash(f.c.refOf(u))
	}
	if len(rs) > 0 && !hasParent(rs, dir) {
		dir = parentRef(rs[0].Path) // the server redirected the listing
	}
	out := make([]fs.DirEntry, 0, len(rs))
	for _, r := range rs {
		p := trimSlash(r.Path)
		i := strings.LastIndexByte(p, '/')
		n := p[i+1:]
		// Names an FS cannot open again, or with controls or bidi
		// overrides, which would reach a terminal through error messages
		// or show reordered, are left out.
		if n == "" || n == "." || n == ".." || strings.IndexFunc(n, isUnsafe) >= 0 || strings.ContainsRune(n, '\\') || p[:i] != dir {
			continue
		}
		out = append(out, fs.FileInfoToDirEntry(named{r.Info(), n}))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	// Drop duplicate names (the same member under two hrefs).
	k := 0
	for i, e := range out {
		if i > 0 && e.Name() == out[k-1].Name() {
			continue
		}
		out[k] = e
		k++
	}
	return out[:k], nil
}

// parentRef returns the parent of a member's Path, without a final "/".
func parentRef(p string) string {
	p = trimSlash(p)
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

func hasParent(rs []*Resource, dir string) bool {
	for _, r := range rs {
		if parentRef(r.Path) == dir {
			return true
		}
	}
	return false
}

// ReadFile reads the whole file name.
func (f *FS) ReadFile(name string) ([]byte, error) {
	fl, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer fl.Close()
	if _, ok := fl.(*dir); ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	return io.ReadAll(fl)
}

// Sub returns the FS rooted at dir. It shares f's Close.
func (f *FS) Sub(dir string) (fs.FS, error) {
	if !fs.ValidPath(dir) || strings.ContainsRune(dir, '\\') {
		return nil, &fs.PathError{Op: "sub", Path: dir, Err: fs.ErrInvalid}
	}
	if dir == "." {
		return f, nil
	}
	return &FS{c: f.c, root: f.root + dir + "/", ctx: f.ctx, cancel: f.cancel}, nil
}

// Open opens name. Directories are fs.ReadDirFile; files also implement
// io.Seeker and io.ReaderAt.
func (f *FS) Open(name string) (fs.File, error) {
	r, err := f.stat("open", name)
	if err != nil {
		return nil, err
	}
	info := named{r.Info(), baseName(name)}
	if r.Collection {
		return &dir{fs: f, name: name, info: info}, nil
	}
	// Read from the reference for name, not from the href the server
	// answered with, so a file is always read from under the root.
	ref, err := f.ref("open", name)
	if err != nil {
		return nil, err
	}
	return &file{fs: f, name: name, ref: ref, etag: r.ETag, size: r.Size, info: info}, nil
}

type dir struct {
	fs      *FS
	name    string
	info    fs.FileInfo
	entries []fs.DirEntry
	loaded  bool
	closed  bool
}

func (d *dir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.name, Err: errors.New("is a directory")}
}
func (d *dir) Close() error {
	if d.closed {
		return &fs.PathError{Op: "close", Path: d.name, Err: fs.ErrClosed}
	}
	d.closed = true
	return nil
}

// ReadDir follows fs.ReadDirFile: n > 0 returns at most n entries and
// io.EOF at the end; n <= 0 returns all that are left.
func (d *dir) ReadDir(n int) ([]fs.DirEntry, error) {
	if d.closed {
		return nil, &fs.PathError{Op: "readdir", Path: d.name, Err: fs.ErrClosed}
	}
	if !d.loaded {
		es, err := d.fs.ReadDir(d.name)
		if err != nil {
			return nil, err
		}
		d.entries, d.loaded = es, true
	}
	if n <= 0 {
		es := d.entries
		d.entries = nil
		return es, nil
	}
	if len(d.entries) == 0 {
		return nil, io.EOF
	}
	if n > len(d.entries) {
		n = len(d.entries)
	}
	es := d.entries[:n:n]
	d.entries = d.entries[n:]
	return es, nil
}

type file struct {
	fs   *FS
	name string
	ref  string
	size int64 // -1 unknown
	info fs.FileInfo

	etagMu sync.Mutex // ReadAt calls overlap
	etag   string     // the version being read, "" while unknown

	mu      sync.Mutex
	off     int64
	body    io.ReadCloser
	bodyOff int64
	cancel  context.CancelFunc
	closed  bool
}

func (fl *file) Stat() (fs.FileInfo, error) { return fl.info, nil }

// open starts a GET at off, waiting at most FSTimeout for headers. When
// the server ignores Range, the bytes before off are read and dropped.
func (fl *file) open(off, n int64) (io.ReadCloser, context.CancelFunc, error) {
	ctx, cancel, stop := fl.fs.call()
	var rc io.ReadCloser
	var err error
	if off > 0 || n > 0 {
		var got string
		rc, got, err = fl.fs.c.getRange(ctx, fl.ref, off, n, fl.version(), false)
		if err == nil {
			if err = fl.saw(got); err != nil {
				rc.Close()
			}
		}
		if errors.Is(err, ErrNoRange) {
			rc, err = fl.getWhole(ctx)
			stop() // headers are in; dropping the prefix is body time
			if err == nil {
				if _, err = io.CopyN(io.Discard, rc, off); err != nil {
					rc.Close()
					if err == io.EOF {
						err = nil
						rc = io.NopCloser(strings.NewReader(""))
					}
				}
				if err == nil && n > 0 {
					rc = readCloser{io.LimitReader(rc, n), rc}
				}
			}
		}
	} else {
		rc, err = fl.getWhole(ctx)
	}
	stop()
	if err != nil {
		cancel()
		var se *StatusError
		if errors.As(err, &se) && se.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			return io.NopCloser(strings.NewReader("")), func() {}, nil
		}
		return nil, nil, err
	}
	return rc, cancel, nil
}

func (fl *file) version() string {
	fl.etagMu.Lock()
	defer fl.etagMu.Unlock()
	return fl.etag
}

// saw takes the first answer's ETag when the listing had none. Another
// answer may have set one since the request for this one went out without
// If-Match, so a different ETag is ErrPreconditionFailed.
func (fl *file) saw(etag string) error {
	fl.etagMu.Lock()
	defer fl.etagMu.Unlock()
	switch {
	case fl.etag == "":
		fl.etag = etag
	case etag != "" && opaqueETag(etag) != opaqueETag(fl.etag):
		return fmt.Errorf("webdav: GET %s: %w: ETag %s, not %s", fl.ref, ErrPreconditionFailed, printable(etag), printable(fl.etag))
	}
	return nil
}

func (fl *file) getWhole(ctx context.Context) (io.ReadCloser, error) {
	req, err := fl.fs.c.request(ctx, http.MethodGet, fl.ref, nil)
	if err != nil {
		return nil, err
	}
	etag := fl.version()
	ifMatch(req.Header, etag)
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := fl.fs.c.send(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp, http.MethodGet, fl.ref)
	}
	if err := changed(resp, fl.ref, etag, false); err != nil {
		return nil, err
	}
	if err := fl.saw(resp.Header.Get("ETag")); err != nil {
		drain(resp)
		return nil, err
	}
	return resp.Body, nil
}

func (fl *file) closeBody() {
	if fl.body != nil {
		fl.body.Close()
		fl.cancel()
		fl.body = nil
	}
}

func (fl *file) Read(p []byte) (int, error) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if fl.closed {
		return 0, &fs.PathError{Op: "read", Path: fl.name, Err: fs.ErrClosed}
	}
	if len(p) == 0 {
		return 0, nil
	}
	if fl.size >= 0 && fl.off >= fl.size {
		return 0, io.EOF
	}
	if fl.body == nil || fl.bodyOff != fl.off {
		fl.closeBody()
		rc, cancel, err := fl.open(fl.off, 0)
		if err != nil {
			return 0, fl.fs.pathErr("read", fl.name, err)
		}
		fl.body, fl.cancel, fl.bodyOff = rc, cancel, fl.off
	}
	n, err := fl.body.Read(p)
	fl.off += int64(n)
	fl.bodyOff += int64(n)
	if err == io.EOF && fl.size >= 0 && fl.off < fl.size {
		err = io.ErrUnexpectedEOF // cut off before the size seen at Open
	}
	if err != nil && err != io.EOF {
		return n, fl.fs.pathErr("read", fl.name, err)
	}
	return n, err
}

func (fl *file) Seek(offset int64, whence int) (int64, error) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if fl.closed {
		return 0, &fs.PathError{Op: "seek", Path: fl.name, Err: fs.ErrClosed}
	}
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = fl.off + offset
	case io.SeekEnd:
		if fl.size < 0 {
			return 0, &fs.PathError{Op: "seek", Path: fl.name, Err: errors.New("size unknown")}
		}
		abs = fl.size + offset
	default:
		return 0, &fs.PathError{Op: "seek", Path: fl.name, Err: fs.ErrInvalid}
	}
	if abs < 0 {
		return 0, &fs.PathError{Op: "seek", Path: fl.name, Err: fs.ErrInvalid}
	}
	fl.off = abs
	return abs, nil
}

// ReadAt reads len(p) bytes at off with one Range request. It may be
// called from several goroutines at once.
func (fl *file) ReadAt(p []byte, off int64) (int, error) {
	fl.mu.Lock()
	closed := fl.closed
	fl.mu.Unlock()
	if closed {
		return 0, &fs.PathError{Op: "read", Path: fl.name, Err: fs.ErrClosed}
	}
	if off < 0 {
		return 0, &fs.PathError{Op: "read", Path: fl.name, Err: fs.ErrInvalid}
	}
	if len(p) == 0 {
		return 0, nil
	}
	if fl.size >= 0 && off >= fl.size {
		return 0, io.EOF
	}
	rc, cancel, err := fl.open(off, int64(len(p)))
	if err != nil {
		return 0, fl.fs.pathErr("read", fl.name, err)
	}
	defer cancel()
	defer rc.Close()
	n, err := io.ReadFull(rc, p)
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		if fl.size >= 0 && off+int64(n) < fl.size {
			// The body ended before the size seen at Open: a cut-off
			// transfer, not the end of the file.
			return n, fl.fs.pathErr("read", fl.name, io.ErrUnexpectedEOF)
		}
		return n, io.EOF
	}
	if err != nil {
		return n, fl.fs.pathErr("read", fl.name, err)
	}
	return n, nil
}

func (fl *file) Close() error {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if fl.closed {
		return &fs.PathError{Op: "close", Path: fl.name, Err: fs.ErrClosed}
	}
	fl.closed = true
	fl.closeBody()
	return nil
}

// isUnsafe reports a control character (C0, C1, DEL), a line or
// paragraph separator, a bidi control such as U+202E that reorders text
// on screen, or an invalid UTF-8 byte
// (which ranging over a string gives as U+FFFD).
func isUnsafe(r rune) bool {
	switch {
	case unicode.IsControl(r), r == utf8.RuneError:
		return true
	case r == 0x2028, r == 0x2029: // line and paragraph separators
		return true
	case r == 0x061C, r == 0x200E, r == 0x200F,
		r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
