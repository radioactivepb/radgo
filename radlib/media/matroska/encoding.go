package matroska

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/v2/media"
)

// TrackError is returned by Reader.ReadPacket in place of the frames of
// one block of a track that cannot be decoded, and by Reader.TrackErr.
// Err wraps media.ErrUnsupported when the track uses a ContentEncoding
// this package does not implement (bzlib or lzo1x compression,
// encryption, an encoding of another encoding, more than one zlib
// compression for frames or for CodecPrivate, header stripping undone
// before zlib), ErrFormat when the encodings or the encoded data are
// malformed, and ErrTooLarge when a block's frames inflate past 64 MiB,
// the CodecPrivate of all tracks (decoded, or as stored when not
// encoded) would pass 64 MiB, or a header-stripping prefix is longer
// than 256 bytes. errors.Is sees through a *TrackError to Err.
//
// A TrackError does not end the stream: the block is dropped, and the
// next ReadPacket continues with the next block, so callers that only
// need other tracks can skip errors whose Track they do not use.
type TrackError struct {
	Track int // Track.ID of the affected track
	Err   error
}

// Error returns the message of the wrapped error with the track ID added,
// prefixed "matroska: track N: ".
func (e *TrackError) Error() string {
	return fmt.Sprintf("matroska: track %d: %s", e.Track, strings.TrimPrefix(e.Err.Error(), pkgPrefix))
}

const pkgPrefix = "matroska: "

// wrapError adds context to an error without repeating the package
// prefix mid-string: "more than 1024 tracks: element too large".
type wrapError struct {
	msg string
	err error
}

func (e *wrapError) Error() string {
	return e.msg + ": " + strings.TrimPrefix(e.err.Error(), pkgPrefix)
}

func (e *wrapError) Unwrap() error { return e.err }

// wrapf wraps err with a message; errors.Is(result, err) holds.
func wrapf(err error, format string, args ...any) error {
	return &wrapError{msg: fmt.Sprintf(format, args...), err: err}
}

// pkgError gives err the package prefix if it lacks one, for errors
// returned from exported functions.
func pkgError(err error) error {
	if err == nil || strings.HasPrefix(err.Error(), pkgPrefix) {
		return err
	}
	return fmt.Errorf("%s%w", pkgPrefix, err)
}

// privateTooLarge is the error for a track whose CodecPrivate would
// take all tracks' CodecPrivate past the limit.
func (rd *Reader) privateTooLarge() error {
	return wrapf(ErrTooLarge, "all tracks together over %d bytes", rd.maxPrivate)
}

// Unwrap returns e.Err.
func (e *TrackError) Unwrap() error { return e.Err }

// Content encoding scopes (ContentEncodingScope bits).
const (
	scopeFrame   = 1 // the contents of every frame
	scopePrivate = 2 // the track's CodecPrivate
	scopeNext    = 4 // the next ContentEncoding's own data (not supported)
)

// contentEncoding is one ContentEncoding of a TrackEntry.
type contentEncoding struct {
	order     uint64
	scope     uint64
	typ       uint64 // 0 compression, 1 encryption
	algo      uint64 // ContentCompAlgo: 0 zlib, 1 bzlib, 2 lzo1x, 3 header stripping
	settings  []byte // ContentCompSettings
	encrypted bool   // a ContentEncryption element is present
}

// unsupported returns why the encoding cannot be undone, or nil.
func (c *contentEncoding) unsupported() error {
	if c.scope == 0 || c.scope&^(scopeFrame|scopePrivate|scopeNext) != 0 {
		return wrapf(ErrFormat, "ContentEncodingScope %d", c.scope)
	}
	if c.scope&scopeNext != 0 {
		return fmt.Errorf("ContentEncodingScope 4 (encoding of the next encoding): %w", media.ErrUnsupported)
	}
	if c.typ == 1 || c.encrypted {
		return fmt.Errorf("encrypted track: %w", media.ErrUnsupported)
	}
	if c.typ != 0 {
		return fmt.Errorf("ContentEncodingType %d: %w", c.typ, media.ErrUnsupported)
	}
	switch c.algo {
	case 0, 3:
		return nil
	case 1:
		return fmt.Errorf("bzlib compression: %w", media.ErrUnsupported)
	case 2:
		return fmt.Errorf("lzo1x compression: %w", media.ErrUnsupported)
	}
	return fmt.Errorf("ContentCompAlgo %d: %w", c.algo, media.ErrUnsupported)
}

// maxContentEncodings is the most ContentEncoding elements a track may
// have; a track with more is reported as ErrFormat. Real files use one
// or two.
const maxContentEncodings = 8

// maxStripPrefix is the longest header-stripping prefix (ContentCompAlgo
// 3, consecutive ones merged) a track may use for frames or for
// CodecPrivate; longer is ErrTooLarge. Muxers strip a few bytes of
// sync or start code.
const maxStripPrefix = 256

// decodeStep is one step of undoing a track's encodings for one scope:
// prepend prefix (header stripping, consecutive ones merged) or inflate.
type decodeStep struct {
	prefix []byte
	zlib   bool
}

// trackEncodings is a track's ContentEncodings, compiled once at parse
// time into the steps for frames and for CodecPrivate.
type trackEncodings struct {
	frame, private []decodeStep
}

// parseEncodings reads a ContentEncodings element. It returns the steps
// that undo the encodings, highest ContentEncodingOrder first as RFC 9559
// §5.1.4.1.31.2 requires, and the first reason the track's encodings
// cannot be undone, or nil. When the error is non-nil the steps are
// empty. Per scope there are at most maxContentEncodings steps, at most
// one zlib step and no header-stripping prefix before it (in decoding
// order), and each prefix is at most maxStripPrefix bytes, so the work
// per frame is bounded however many encodings the file lists.
func parseEncodings(d []byte) (trackEncodings, error) {
	var encs []contentEncoding
	err := children(d, func(id uint32, d []byte) error {
		if id != idContentEncoding {
			return nil
		}
		if len(encs) == maxContentEncodings {
			return wrapf(ErrFormat, "more than %d ContentEncoding elements", maxContentEncodings)
		}
		c := contentEncoding{scope: scopeFrame}
		err := children(d, func(id uint32, d []byte) error {
			switch id {
			case idContentEncodingOrder:
				c.order = readUint(d)
			case idContentEncodingScope:
				c.scope = readUint(d)
			case idContentEncodingType:
				c.typ = readUint(d)
			case idContentCompression:
				// Without ContentCompAlgo the default, 0 (zlib), applies;
				// so does it when ContentCompression itself is absent.
				return children(d, func(id uint32, d []byte) error {
					switch id {
					case idContentCompAlgo:
						c.algo = readUint(d)
					case idContentCompSettings:
						c.settings = append([]byte(nil), d...)
					}
					return nil
				})
			case idContentEncryption:
				c.encrypted = true
			}
			return nil
		})
		if err != nil {
			return err
		}
		encs = append(encs, c)
		return nil
	})
	if err != nil {
		return trackEncodings{}, wrapf(err, "ContentEncodings")
	}
	sort.SliceStable(encs, func(i, j int) bool { return encs[i].order > encs[j].order })
	for i := range encs {
		if i > 0 && encs[i].order == encs[i-1].order {
			return trackEncodings{}, wrapf(ErrFormat, "duplicate ContentEncodingOrder %d", encs[i].order)
		}
		if err := encs[i].unsupported(); err != nil {
			return trackEncodings{}, err
		}
	}
	te := trackEncodings{frame: compile(encs, scopeFrame), private: compile(encs, scopePrivate)}
	for _, steps := range [][]decodeStep{te.frame, te.private} {
		n := 0
		prefixed := false
		for _, st := range steps {
			if st.zlib {
				n++
				if prefixed {
					// A prefix that feeds zlib can itself be a whole zlib
					// stream, inflated again for every (even empty)
					// frame. No muxer writes this; ffmpeg refuses
					// combined encodings altogether.
					return trackEncodings{}, fmt.Errorf("header stripping undone before zlib: %w", media.ErrUnsupported)
				}
			} else {
				prefixed = true
			}
			if len(st.prefix) > maxStripPrefix {
				// Every frame gets a copy of the prefix, so a large one
				// turns tiny laced frames into a lot of copying.
				return trackEncodings{}, wrapf(ErrTooLarge, "header-stripping prefix of %d bytes, more than %d", len(st.prefix), maxStripPrefix)
			}
		}
		if n > 1 {
			// Nested zlib multiplies the inflation ratio: a 1 KB block
			// could become a block-limit-sized frame at high CPU cost.
			return trackEncodings{}, fmt.Errorf("more than one zlib compression per scope: %w", media.ErrUnsupported)
		}
	}
	return te, nil
}

// compile turns supported encodings, in decoding order, into the steps
// for one scope. Undoing strip A and then strip B gives B+A+data, so
// consecutive strips merge into one prefix; empty prefixes are dropped.
func compile(encs []contentEncoding, scope uint64) []decodeStep {
	var steps []decodeStep
	for _, c := range encs {
		if c.scope&scope == 0 {
			continue
		}
		if c.algo == 0 {
			steps = append(steps, decodeStep{zlib: true})
			continue
		}
		if len(c.settings) == 0 {
			continue
		}
		if n := len(steps); n > 0 && !steps[n-1].zlib {
			steps[n-1].prefix = append(append([]byte(nil), c.settings...), steps[n-1].prefix...)
			continue
		}
		steps = append(steps, decodeStep{prefix: c.settings})
	}
	return steps
}

// decodeContent applies steps to p. The result holds at most limit bytes
// (a prefix may add its length on top); a zlib stream that inflates past
// limit gives ErrTooLarge. p is not modified; the result may alias it
// when there are no steps.
func decodeContent(z *inflater, p []byte, steps []decodeStep, limit int64) ([]byte, error) {
	for _, st := range steps {
		if st.zlib {
			var err error
			if p, err = z.inflate(p, limit); err != nil {
				return nil, err
			}
			continue
		}
		p = append(append(make([]byte, 0, len(st.prefix)+len(p)), st.prefix...), p...)
	}
	return p, nil
}

// inflater reuses one zlib reader across frames. It belongs to one
// Reader and is not safe for concurrent use.
type inflater struct {
	br bytes.Reader
	zr io.ReadCloser
	n  int64 // bytes inflated by the last call
}

// inflate decompresses a zlib stream of at most limit bytes. z.n is
// set to the bytes inflated, also on failure, so callers can charge the
// work done.
func (z *inflater) inflate(p []byte, limit int64) ([]byte, error) {
	z.n = 0
	z.br.Reset(p)
	var err error
	if z.zr == nil {
		z.zr, err = zlib.NewReader(&z.br)
	} else {
		err = z.zr.(zlib.Resetter).Reset(&z.br, nil)
	}
	if err != nil {
		return nil, zlibError(err)
	}
	// Grow by doubling, never past limit+1, so a 64 MiB result does not
	// allocate several times that on the way. The bound is computed so it
	// neither overflows when limit is "no limit" (math.MaxInt64 on 64-bit)
	// nor exceeds what an int can hold on 32-bit.
	bound := min(limit, math.MaxInt-1) + 1
	out := make([]byte, 0, min(bound, 4*int64(len(p))+512))
	for {
		if len(out) == cap(out) {
			if int64(len(out)) >= bound { // past limit, or all an int can hold
				return nil, wrapf(ErrTooLarge, "zlib data inflates past %d bytes", limit)
			}
			out = append(make([]byte, 0, min(2*int64(cap(out)), bound)), out...)
		}
		n, err := z.zr.Read(out[len(out):cap(out)])
		out = out[:len(out)+n]
		z.n = int64(len(out))
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, zlibError(err)
		}
	}
}

// zlibError wraps a zlib or flate error (which carry their own prefix)
// with ErrFormat.
func zlibError(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = errors.New("zlib: truncated stream")
	}
	return wrapf(ErrFormat, "%v", err)
}
