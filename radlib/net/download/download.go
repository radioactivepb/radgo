package download

import (
	"context"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/internal/sharedir"
	"git.radon.win/radon/radgo/radlib/net/retry"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/flock"
	"git.radon.win/radon/radgo/radlib/web/sri"
)

// Defaults for Options.
const (
	// DefaultMaxSize is the largest file a download accepts, in bytes.
	DefaultMaxSize int64 = 64 << 30
	// DefaultProgressInterval is the shortest time between two calls of
	// Options.OnProgress.
	DefaultProgressInterval = 250 * time.Millisecond
)

// Suffixes of the files kept next to the target while it downloads.
const (
	// PartSuffix is added to the target's name for the file that receives
	// the data until it is complete.
	PartSuffix = ".part"
	// MetaSuffix is added to the target's name for the file that keeps the
	// validator (ETag or Last-Modified) the ".part" file was fetched with,
	// and a hash of the URL it came from.
	MetaSuffix = ".part.meta"
)

// Errors returned by File and ToDir.
var (
	// ErrTooLarge is returned when the file is larger than Options.MaxSize.
	ErrTooLarge = errors.New("download: file too large")
	// ErrMismatch is returned when the file does not match
	// Options.Integrity or Options.Sum. For Integrity the error also matches
	// sri.ErrMismatch.
	ErrMismatch = errors.New("download: checksum mismatch")
	// ErrBusy is returned when another download, in this process or
	// another, is writing the same ".part" file.
	ErrBusy = errors.New("download: target is being downloaded by another download")
)

// StatusError is a response status that is neither a success nor worth
// retrying, such as 404 Not Found or 403 Forbidden.
type StatusError struct {
	// StatusCode is the response's status code, such as 404.
	StatusCode int
	// Status is the response's status line text, such as "404 Not Found".
	// Its words are the server's own, so Error leaves it out.
	Status string
}

// Error returns "download: unexpected status ", the status code and
// Go's text for it.
func (e *StatusError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("download: unexpected status %d %s", e.StatusCode, http.StatusText(e.StatusCode)))
}

// Options configure File and ToDir. A nil *Options means all defaults.
type Options struct {
	// Client makes the requests; nil means http.DefaultClient. Redirects
	// are followed as the client's CheckRedirect allows.
	Client *http.Client

	// Header holds extra request header fields, such as Authorization or
	// User-Agent, sent with every request. Range, If-Range and
	// Accept-Encoding are set by the package and override these. On a
	// redirect to a host that is neither the first one nor a subdomain of
	// it, net/http drops Authorization and Cookie but not other fields: for
	// a token in a field of its own, set Client.CheckRedirect.
	Header http.Header

	// Retry is the retry policy for network errors and transient
	// statuses; nil means net/retry's defaults (10 attempts). The attempt
	// count and elapsed time start over whenever an attempt got further
	// than any before it.
	// MaxAttempts 1 turns retrying off.
	Retry *retry.Options

	// Limiter caps the bandwidth: the data is read no faster than it
	// allows, one token per byte. It may be shared by several downloads to
	// cap them together. Nil means no limit.
	Limiter *retry.Limiter

	// Integrity is Subresource Integrity metadata (web/sri) that the file
	// must match, such as "sha256-<base64>". Empty means no check.
	// Metadata with no known algorithm is an error, where a web page's
	// would accept any file.
	Integrity string

	// Hash and Sum check the file with any hash: Hash makes a new hash
	// (such as sha256.New) and Sum is the digest the file must have. Both
	// nil means no check; one without the other is an error.
	Hash func() hash.Hash
	Sum  []byte

	// MaxSize is the largest file accepted, in bytes. Zero means
	// DefaultMaxSize; a negative value means no limit.
	MaxSize int64

	// OnProgress, when not nil, is called on the downloading goroutine as
	// data arrives, at most once per ProgressInterval, and once more when
	// the file is complete (with Done equal to Total). It must not block
	// for long: the download waits for it.
	OnProgress func(Progress)

	// ProgressInterval is the shortest time between two OnProgress calls.
	// Zero or negative means DefaultProgressInterval.
	ProgressInterval time.Duration

	// now replaces time.Now in tests.
	now func() time.Time
}

// Progress is a report of how far a download got.
type Progress struct {
	// Done is the number of bytes in the file so far, resumed bytes
	// included.
	Done int64
	// Total is the size of the file in bytes, or -1 while it is unknown
	// (no Content-Length).
	Total int64
	// Resumed is the number of bytes that were taken from an existing
	// ".part" file instead of being downloaded.
	Resumed int64
	// Rate is the recent download speed in bytes per second, smoothed;
	// zero until it is known.
	Rate float64
	// ETA is the estimated time until the download completes, or -1 when
	// it is unknown (no Total, or no Rate yet).
	ETA time.Duration
}

// Result describes a completed download.
type Result struct {
	// Name is the path of the finished file.
	Name string
	// Size is its size in bytes.
	Size int64
	// Resumed is the number of bytes taken from an existing ".part" file.
	Resumed int64
	// Header is the header of the last response.
	Header http.Header
}

// File downloads rawURL to the file name, replacing it if it exists. The
// data goes to name+PartSuffix first, which a later call for the same URL
// resumes if this one fails or is cancelled; see the package
// documentation. A ".part" file that is a symbolic link or not a regular
// file is refused with atomicfile.ErrNotRegular, one that is a hard link
// is replaced by a new file, and a symbolic link at the ".part.meta" name
// is removed. In a shared folder a file or link of another user at any of
// these names is refused; see "Shared folders" in the package
// documentation.
//
// File returns a *StatusError for a status that is not worth retrying,
// an error wrapping ErrTooLarge, ErrMismatch or ErrBusy, an error
// wrapping retry.ErrExhausted and the last failure when the retries ran
// out, or one wrapping ctx.Err() when ctx ended. On error the target is
// unchanged. A ".part" file is kept for the next call to resume when it
// holds data and the server gave a validator to resume it with, and
// removed otherwise, also after ErrTooLarge and ErrMismatch.
func File(ctx context.Context, rawURL, name string, opt *Options) (*Result, error) {
	if err := checkTarget(name); err != nil {
		return nil, prefix(err)
	}
	if fi, err := os.Stat(name); err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("download: %s: %w", name, atomicfile.ErrNotRegular)
	}
	j, err := newJob(rawURL, opt)
	if err != nil {
		return nil, err
	}
	j.name = name
	return j.run(ctx)
}

// ToDir downloads rawURL into the folder dir, naming the file from the
// response: the Content-Disposition filename (ParseDisposition), else the
// last segment of the final URL's path, else "download", made safe with
// SafeName. When dir already has a file of that name, " (1)", " (2)" and
// so on are added before the extension, also when the name is taken only
// while the download runs: ToDir never replaces a file or follows a link.
// A ".part" file left by an earlier call for the same name, URL and remote
// file is resumed, and a name whose ".part" file belongs to another
// download (one running now, or one holding data of another file or with
// no validator) or another user is skipped like a taken name. A name from
// the server that ends in PartSuffix or MetaSuffix gets "_" for the last
// dot, so that it is not taken for one of the package's own files.
// Result.Name is the path chosen. Errors are those of File.
func ToDir(ctx context.Context, rawURL, dir string, opt *Options) (*Result, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("download: %s: not a folder", dir)
	}
	j, err := newJob(rawURL, opt)
	if err != nil {
		return nil, err
	}
	j.dir = dir
	return j.run(ctx)
}

// job is one download.
type job struct {
	opt    Options
	url    string
	dir    string // ToDir's folder; "" for File
	base   string // ToDir's name before numbering
	num    int    // the number in name, see toDirName
	name   string // the target, "" until ToDir chose it
	part   *os.File
	val    validator // of the bytes in part
	off    int64     // bytes in part
	from   int64     // the first byte the last request asked for
	best   int64     // the most bytes part has held
	total  int64     // -1 when unknown
	header http.Header

	resumed  int64
	hash     hash.Hash
	verifier *sri.Verifier

	lastTick time.Time
	lastOff  int64
	rate     float64
}

func newJob(rawURL string, o *Options) (*job, error) {
	j := &job{url: rawURL, total: -1}
	if o != nil {
		j.opt = *o
	}
	if (j.opt.Hash == nil) != (j.opt.Sum == nil) {
		return nil, errors.New("download: Options.Hash and Options.Sum must be set together")
	}
	if j.opt.Integrity != "" && len(sri.Parse(j.opt.Integrity)) == 0 {
		return nil, errors.New("download: Options.Integrity has no known algorithm")
	}
	if j.opt.now == nil {
		j.opt.now = time.Now
	}
	if j.opt.ProgressInterval <= 0 {
		j.opt.ProgressInterval = DefaultProgressInterval
	}
	if _, err := redact.Parse(rawURL); err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if _, err := http.NewRequest(http.MethodGet, rawURL, nil); err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	j.resetChecks()
	return j, nil
}

func (j *job) maxSize() int64 {
	switch {
	case j.opt.MaxSize == 0:
		return DefaultMaxSize
	case j.opt.MaxSize < 0:
		return 1<<63 - 1
	}
	return j.opt.MaxSize
}

// errAgain asks run for another attempt at once, without counting a
// failure: ToDir found a ".part" file to resume after its first request,
// or a ".part" file was emptied because it cannot be resumed.
var errAgain = errors.New("download: resume")

func (j *job) run(ctx context.Context) (*Result, error) {
	defer j.closePart()
	if j.name != "" {
		if err := j.openPart(); err != nil {
			return nil, err
		}
	}
	b := retry.NewBackoff(j.opt.Retry)
	j.best = j.off
	for {
		err := j.attempt(ctx)
		if err == nil {
			break
		}
		if errors.Is(err, errAgain) {
			continue
		}
		if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		// Progress is getting further than before: a server that starts
		// over each time does not keep the retries going.
		if j.off > j.best {
			j.best = j.off
			b.Reset()
		}
		if werr := b.Wait(ctx, err); werr != nil {
			if j.part != nil && (j.off == 0 || !j.val.ok()) {
				j.discard() // nothing worth resuming
			}
			return nil, prefix(werr)
		}
	}
	if err := j.finish(); err != nil {
		return nil, prefix(err)
	}
	return &Result{Name: j.name, Size: j.off, Resumed: j.resumed, Header: j.header}, nil
}

// prefix gives an error from outside the package the package's prefix.
func prefix(err error) error {
	if strings.HasPrefix(err.Error(), "download: ") {
		return err
	}
	return fmt.Errorf("download: %w", err)
}

// resetChecks starts the verification hashes over.
func (j *job) resetChecks() {
	if j.opt.Hash != nil {
		j.hash = j.opt.Hash()
	}
	if j.opt.Integrity != "" {
		j.verifier = sri.NewVerifier(j.opt.Integrity)
	}
}

// feed adds data written to the file to the verification hashes.
func (j *job) feed(p []byte) {
	if j.hash != nil {
		j.hash.Write(p)
	}
	if j.verifier != nil {
		j.verifier.Write(p)
	}
}

// openPart opens and locks the ".part" file of j.name and takes over the
// bytes in it when the stored validator allows a resume.
func (j *job) openPart() error {
	if err := checkTarget(j.name + MetaSuffix); err != nil {
		return err
	}
	f, err := lockPart(j.name + PartSuffix)
	if errors.Is(err, errLinked) {
		// Drop this name of the file and leave the others alone.
		if err := os.Remove(j.name + PartSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return retry.Permanent(fmt.Errorf("download: %w", err))
		}
		f, err = lockPart(j.name + PartSuffix)
	}
	if err != nil {
		return err
	}
	j.part = f
	return j.takeOver()
}

// lockPart opens name, creating it if needed, and locks it. It refuses
// anything but a regular file, so that a symbolic link planted at name
// cannot make a later truncate or write reach another file, and checks
// after locking that name is still the file locked: another download
// may have renamed it into place in between. A file that was there before
// is refused with errForeign if it is another user's in a shared folder,
// and with errLinked if it is a hard link.
func lockPart(name string) (*os.File, error) {
	if fi, err := os.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		return nil, retry.Permanent(fmt.Errorf("download: %s: %w", name, atomicfile.ErrNotRegular))
	}
	if err := checkTarget(name); err != nil {
		return nil, err
	}
	// A file that this call makes needs no check of its owner, which a
	// network file system may map to another user.
	created := true
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, fs.ErrExist) {
		created = false
		f, err = os.OpenFile(name, os.O_RDWR|os.O_CREATE|oNoFollow, 0o666)
	}
	if err != nil {
		if fi, lerr := os.Lstat(name); lerr == nil && !fi.Mode().IsRegular() {
			return nil, retry.Permanent(fmt.Errorf("download: %s: %w", name, atomicfile.ErrNotRegular))
		}
		return nil, retry.Permanent(fmt.Errorf("download: %w", err))
	}
	if err := flock.TryLock(f, flock.Exclusive); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		f.Close()
		if errors.Is(err, flock.ErrLocked) {
			return nil, retry.Permanent(fmt.Errorf("%w: %s", ErrBusy, name))
		}
		return nil, retry.Permanent(fmt.Errorf("download: %w", err))
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, retry.Permanent(fmt.Errorf("download: %w", err))
	}
	lfi, err := os.Lstat(name)
	if err != nil || !lfi.Mode().IsRegular() || !os.SameFile(fi, lfi) {
		f.Close()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, retry.Permanent(fmt.Errorf("download: %w", err))
		}
		if err == nil && !lfi.Mode().IsRegular() {
			return nil, retry.Permanent(fmt.Errorf("download: %s: %w", name, atomicfile.ErrNotRegular))
		}
		return nil, retry.Permanent(fmt.Errorf("%w: %s", ErrBusy, name))
	}
	if !created {
		if sharedir.Foreign(filepath.Dir(name), fi) {
			f.Close()
			return nil, retry.Permanent(fmt.Errorf("download: %s: %w", name, errForeign))
		}
		if _, links, ok := sharedir.OwnerAndLinks(fi); ok && links > 1 {
			f.Close()
			return nil, retry.Permanent(fmt.Errorf("download: %s: %w", name, errLinked))
		}
	}
	return f, nil
}

// takeOver takes over the bytes in the open ".part" file when the stored
// validator allows a resume, and empties it otherwise.
func (j *job) takeOver() error {
	fi, err := j.part.Stat()
	if err != nil {
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	v, ok := readMeta(j.name+MetaSuffix, j.url)
	if fi.Size() == 0 || !ok || (v.length >= 0 && fi.Size() > v.length) {
		return j.truncate()
	}
	// Feed the hashes from what is already there.
	if j.hash != nil || j.verifier != nil {
		sr := io.NewSectionReader(j.part, 0, fi.Size())
		if _, err := io.Copy(writerFunc(func(p []byte) (int, error) { j.feed(p); return len(p), nil }), sr); err != nil {
			return retry.Permanent(fmt.Errorf("download: %w", err))
		}
	}
	j.val, j.off, j.resumed, j.lastOff = v, fi.Size(), fi.Size(), fi.Size()
	j.total = v.length
	return nil
}

type writerFunc func(p []byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

// truncate drops the bytes in the ".part" file and its validator.
func (j *job) truncate() error {
	j.off, j.resumed, j.lastOff, j.total = 0, 0, 0, -1
	j.val = validator{}
	j.resetChecks()
	if err := os.Remove(j.name + MetaSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	if err := j.part.Truncate(0); err != nil {
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	return nil
}

func (j *job) closePart() {
	if j.part != nil {
		j.part.Close()
		j.part = nil
	}
}

func (j *job) client() *http.Client {
	if j.opt.Client != nil {
		return j.opt.Client
	}
	return http.DefaultClient
}

func (j *job) request(ctx context.Context) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("download: %w", err))
	}
	for k, v := range j.opt.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	// Byte offsets must mean the same in every response, and the
	// transport's transparent gzip would change them.
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Del("Range")
	req.Header.Del("If-Range")
	j.from = j.off
	if j.off > 0 {
		// With every byte there, ask for the last one again: the answer
		// shows that the file is unchanged, where not every server says
		// its size in a 416.
		if j.off == j.total {
			j.from--
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", j.from))
		req.Header.Set("If-Range", j.val.ifRange())
	}
	return j.client().Do(req)
}

// attempt makes one request and writes what it gets.
func (j *job) attempt(ctx context.Context) error {
	if j.part != nil && j.off > 0 && !j.val.ok() {
		if err := j.truncate(); err != nil {
			return err
		}
	}
	resp, err := j.request(ctx)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := retry.ResponseError(resp); err != nil {
		return err
	}
	j.header = resp.Header
	if j.part == nil {
		if resp.StatusCode != http.StatusOK {
			return retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
		}
		if j.name == "" {
			if err := j.pickName(resp); err != nil {
				return err
			}
		} else if err := j.openPart(); err != nil {
			return err
		}
		if j.off > 0 {
			if j.val.matches(resp) {
				return errAgain // ask for the rest only
			}
			if err := j.truncate(); err != nil {
				return err
			}
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
		// A first response, or the file changed (If-Range failed), or
		// the server ignores Range: start from the beginning.
		if j.off > 0 {
			if err := j.truncate(); err != nil {
				return err
			}
		}
		j.total = resp.ContentLength
		if err := j.saveValidator(resp); err != nil {
			return err
		}
	case http.StatusPartialContent:
		if j.off == 0 {
			return errors.New("download: server sent a range that was not asked for")
		}
		start, end, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if ok && size < 0 {
			size = j.val.length // "/*": as the file was when we began it
		}
		// Without a size, the end of the file cannot be told from a part.
		if !ok || size < 0 || start != j.from || end != size-1 ||
			(j.val.length >= 0 && size != j.val.length) || j.val.conflicts(resp) {
			return j.startOver() // not the rest of the file we have part of
		}
		if j.from < j.off { // asked only whether the file is unchanged
			if size != j.off {
				return j.startOver()
			}
			return nil
		}
		j.total = size
	case http.StatusRequestedRangeNotSatisfiable:
		// If-Range matched, so the file is unchanged, but it holds no
		// bytes past ours: the ".part" file is complete if its size is
		// the file's.
		if j.off == 0 {
			return errors.New("download: server refused the range")
		}
		_, _, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if ok && size == j.off {
			j.total = size
			return nil
		}
		return j.startOver()
	default:
		return retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
	}
	max := j.maxSize()
	if j.total > max {
		return j.tooLarge()
	}
	return j.copy(ctx, resp.Body, max)
}

// startOver empties the ".part" file and asks for the whole file at once.
func (j *job) startOver() error {
	if err := j.truncate(); err != nil {
		return err
	}
	return errAgain
}

func (j *job) tooLarge() error {
	j.discard()
	return retry.Permanent(fmt.Errorf("%w: more than %d bytes", ErrTooLarge, j.maxSize()))
}

// discard removes the ".part" file and its validator.
func (j *job) discard() {
	j.closePart()
	os.Remove(j.name + PartSuffix)
	os.Remove(j.name + MetaSuffix)
}

func (j *job) saveValidator(resp *http.Response) error {
	j.val = validatorOf(resp)
	if !strongDate(resp.Header) {
		j.val.lastModified = ""
	}
	j.val.source = sourceOf(j.url)
	if j.val.etag == "" {
		j.val.query = queryOf(j.url)
	}
	if !j.val.ok() {
		err := os.Remove(j.name + MetaSuffix)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return retry.Permanent(fmt.Errorf("download: %w", err))
		}
		return nil
	}
	return writeMeta(j.name+MetaSuffix, j.val.marshal())
}

// writeMeta puts data in the validator file name atomically. The data is
// written to a temporary file with a short name, so that a target name
// near the file system's limit still works, and renamed over name. The
// validator file is the package's own: a symbolic link or anything else
// that is not a regular file at name is removed first, so nothing is
// written through it.
func writeMeta(name string, data []byte) error {
	if fi, err := os.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		if err := os.Remove(name); err != nil {
			return retry.Permanent(fmt.Errorf("download: %w", err))
		}
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".download-*.tmp")
	if err != nil {
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = atomicfile.Rename(f.Name(), name, nil)
	}
	if err != nil {
		os.Remove(f.Name())
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	return nil
}

// copy writes the body to the ".part" file from j.off on.
func (j *job) copy(ctx context.Context, body io.Reader, max int64) error {
	if _, err := j.part.Seek(j.off, io.SeekStart); err != nil {
		return retry.Permanent(fmt.Errorf("download: %w", err))
	}
	if j.opt.Limiter != nil {
		body = retry.NewReader(ctx, body, j.opt.Limiter)
	}
	if j.lastTick.IsZero() {
		j.lastTick = j.opt.now()
		j.lastOff = j.off
	}
	buf := make([]byte, 32<<10)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if int64(n) > max-j.off {
				return j.tooLarge()
			}
			w, werr := j.part.Write(buf[:n])
			j.feed(buf[:w])
			j.off += int64(w)
			if werr != nil {
				// A full disk or a failing drive: retrying will not help.
				return retry.Permanent(fmt.Errorf("download: %w", werr))
			}
			j.progress(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if j.total >= 0 && j.off != j.total {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// finish verifies the ".part" file and puts it in place.
func (j *job) finish() error {
	if j.total < 0 {
		j.total = j.off
	}
	var err error
	if j.verifier != nil {
		if verr := j.verifier.Verify(); verr != nil {
			err = fmt.Errorf("%w: %w", ErrMismatch, verr)
		}
	}
	if err == nil && j.hash != nil {
		if got := j.hash.Sum(nil); string(got) != string(j.opt.Sum) {
			err = fmt.Errorf("%w: got %x, want %x", ErrMismatch, got, j.opt.Sum)
		}
	}
	if err != nil {
		j.discard()
		return err
	}
	// On disk before publish claims the name, so that the claim's empty
	// file is there for an instant only.
	if err := j.part.Sync(); err != nil {
		return err
	}
	// Rename while still holding the lock, so that no other download can
	// take the ".part" file in between; Windows cannot rename an open
	// file, and its lock is released by closing.
	if runtime.GOOS == "windows" {
		j.closePart()
	}
	name, err := j.publish()
	j.closePart()
	if err != nil {
		return err
	}
	os.Remove(j.name + MetaSuffix)
	j.name = name
	j.progress(true)
	return nil
}

// publish renames the ".part" file to the target and returns its path,
// which for ToDir has another number than j.name if that was taken since.
//
// atomicfile.Rename follows a link at the target, unless another user of a
// shared folder put it there, and replaces a file. File does not want
// another user's file either, and ToDir's target must be new. So the name
// is claimed first where that matters: once it holds a file of this user,
// nobody else can change what is there.
func (j *job) publish() (string, error) {
	part := j.name + PartSuffix
	if j.dir == "" {
		if err := checkTarget(j.name); err != nil {
			return "", err
		}
		if !sharedir.Is(filepath.Dir(j.name)) {
			return j.name, atomicfile.Rename(part, j.name, nil)
		}
		c, err := claim(j.name)
		if errors.Is(err, fs.ErrExist) {
			// The user's own, or it came after the first check.
			if err := checkTarget(j.name); err != nil {
				return "", err
			}
			return j.name, atomicfile.Rename(part, j.name, nil)
		}
		if err != nil {
			return "", err
		}
		return j.name, renameClaimed(part, j.name, c)
	}
	for i := j.num; i < maxNumbered; i++ {
		p := j.toDirName(i)
		if i != j.num {
			if _, err := os.Lstat(p + PartSuffix); err == nil {
				continue // another download's
			}
		}
		c, err := claim(p)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return p, renameClaimed(part, p, c)
	}
	return "", j.noFreeName()
}

// renameClaimed renames part over the file that claim made at name.
func renameClaimed(part, name string, c fs.FileInfo) error {
	err := atomicfile.Rename(part, name, nil)
	if err != nil {
		unclaim(name, c)
	}
	return err
}

// progress calls OnProgress when the interval has passed, or always when
// final.
func (j *job) progress(final bool) {
	if j.opt.OnProgress == nil {
		return
	}
	now := j.opt.now()
	dt := now.Sub(j.lastTick)
	if !final && dt < j.opt.ProgressInterval {
		return
	}
	if dt > 0 && !j.lastTick.IsZero() {
		r := float64(j.off-j.lastOff) / dt.Seconds()
		if r < 0 {
			r = 0
		}
		if j.rate == 0 {
			j.rate = r
		} else {
			j.rate = 0.3*r + 0.7*j.rate
		}
	}
	j.lastTick, j.lastOff = now, j.off
	p := Progress{Done: j.off, Total: j.total, Resumed: j.resumed, Rate: j.rate, ETA: -1}
	if final {
		p.Total, p.ETA = j.off, 0
	} else if j.total >= 0 && j.rate > 0 {
		p.ETA = time.Duration(float64(j.total-j.off) / j.rate * float64(time.Second))
	}
	j.opt.OnProgress(p)
}

// pickName chooses ToDir's target from the response.
func (j *job) pickName(resp *http.Response) error {
	_, fn := ParseDisposition(resp.Header.Get("Content-Disposition"))
	base := SafeName(fn)
	if base == "" && resp.Request != nil && resp.Request.URL != nil {
		p := resp.Request.URL.Path
		if i := strings.LastIndexByte(p, '/'); i >= 0 {
			p = p[i+1:]
		}
		base = SafeName(p)
	}
	if base == "" {
		base = "download"
	}
	j.base = base
	for i := range maxNumbered {
		p := j.toDirName(i)
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) || checkTarget(p+MetaSuffix) != nil {
			continue
		}
		// Skip a name whose ".part" file belongs to another download: one
		// running now (locked), one that is not a regular file or not
		// only ours, or one holding data that is not this file's, which
		// that download may still resume.
		f, err := lockPart(p + PartSuffix)
		if err != nil {
			if errors.Is(err, ErrBusy) || errors.Is(err, atomicfile.ErrNotRegular) ||
				errors.Is(err, errForeign) || errors.Is(err, errLinked) {
				continue
			}
			return err
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return retry.Permanent(fmt.Errorf("download: %w", err))
		}
		if fi.Size() > 0 {
			if v, ok := readMeta(p+MetaSuffix, j.url); !ok || !v.matches(resp) {
				f.Close()
				continue
			}
		}
		j.name, j.num, j.part = p, i, f
		return j.takeOver()
	}
	return j.noFreeName()
}

func (j *job) noFreeName() error {
	return retry.Permanent(fmt.Errorf("download: no free name for %q in %s", j.base, j.dir))
}

// toDirName returns the path of ToDir's i'th choice of a name.
func (j *job) toDirName(i int) string {
	return filepath.Join(j.dir, notOwnName(numberedMax(j.base, i, maxToDirBytes)))
}

// notOwnName returns name with "_" for the last dot if it ends like the
// files the package keeps next to a target, so that a server cannot name
// its file as the ".part" or ".part.meta" file of another download.
func notOwnName(name string) string {
	for _, suffix := range []string{PartSuffix, MetaSuffix} {
		if i := len(name) - len(suffix); i >= 0 && strings.EqualFold(name[i:], suffix) {
			dot := strings.LastIndexByte(name, '.')
			return name[:dot] + "_" + name[dot+1:]
		}
	}
	return name
}

// maxNumbered bounds the " (n)" names ToDir tries.
const maxNumbered = 1000
