package httpencoding

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Content coding names, in the normalized form ParseCodings returns and
// Transport.AcceptEncoding accepts: lower case, with "x-gzip" already
// turned into Gzip.
const (
	Gzip    = "gzip"    // RFC 1952
	Deflate = "deflate" // zlib (RFC 1950) or raw DEFLATE (RFC 1951)
	Brotli  = "br"      // RFC 7932
	Zstd    = "zstd"    // RFC 8878
)

// Fixed limits. Unlike Limits they cannot be changed in v1. Sizes are in
// bytes.
const (
	// MaxCodings is the largest number of codings in one Content-Encoding
	// chain, not counting "identity". More is ErrTooManyCodings.
	MaxCodings = 4
	// MaxZstdWindow is the largest zstd window accepted: 8 MiB, the
	// window browsers accept for "zstd". A zstd stage holds about
	// 2*window + 256 KiB of memory. Larger is ErrWindow.
	MaxZstdWindow = 8 << 20
	// MaxBrotliWindow is the largest brotli window: 16 MiB, the most
	// RFC 7932 allows. Large-window brotli streams are ErrWindow.
	MaxBrotliWindow = 16 << 20
	// MaxChainWindow caps the sum of the windows that the stages of one
	// body declare: 24 MiB (gzip and deflate count 32 KiB each). It
	// admits one brotli plus one zstd stage, about 33 MiB of memory, and
	// rejects, say, four brotli stages (64 MiB). Larger is ErrWindow.
	MaxChainWindow = 24 << 20
	// MaxDrain is how many wire bytes after the end of the encoded data
	// a Reader reads and discards while looking for the end of the body:
	// 64 KiB. See NewReader.
	MaxDrain = 64 << 10
)

// Defaults used when a Limits field is zero.
const (
	// DefaultMaxDecodedBytes is the default cap on the bytes each stage
	// of a body outputs, the final decoded body included: 1 GiB.
	DefaultMaxDecodedBytes = 1 << 30
	// DefaultMaxExpansion is the default cap on decoded bytes per wire
	// byte (a ratio, no unit): 1000.
	DefaultMaxExpansion = 1000
	// ExpansionGrace is how many bytes a stage may output before the
	// expansion ratio is checked: 64 MiB. Real bodies of tens of MiB
	// compress far beyond 1000:1 (WPT's fetch/content-encoding decodes
	// 27,000,000 bytes from a 49-byte br body), so the ratio only cuts
	// bombs short between 64 MiB and MaxDecodedBytes.
	ExpansionGrace = 64 << 20
)

// Limits bound the work of decoding one body. A Limits is a plain value:
// Transport and NewReader copy it, so changing it later has no effect on
// bodies already being decoded.
//
// The zero Limits means every default. Each field's zero value means its
// default and a negative value means no limit, for trusted servers only:
// with no limits, a body of a few KiB can decode to more bytes than the
// machine has memory or disk for.
// The field names match web/fetch's Limits.
type Limits struct {
	// MaxDecodedBytes caps the bytes each stage of a chain outputs,
	// including the final body, in bytes. Zero means
	// DefaultMaxDecodedBytes (1 GiB); a negative value means no limit
	// (trusted servers only, see Limits). Going over makes Read return an
	// error matching ErrTooLarge, after the bytes within the cap.
	MaxDecodedBytes int64
	// MaxExpansion caps a stage's output bytes per wire byte read so far
	// (a ratio), checked once the stage has output ExpansionGrace bytes,
	// as out/MaxExpansion > wire (a division, so a huge value cannot
	// overflow). Zero means DefaultMaxExpansion (1000); a negative value
	// means no limit (trusted servers only, see Limits). Going over makes
	// Read return an error matching ErrExpansion and ErrTooLarge.
	MaxExpansion int
}

// maxDecoded returns the size cap: math.MaxInt64 for no limit.
func (l *Limits) maxDecoded() int64 {
	switch {
	case l == nil || l.MaxDecodedBytes == 0:
		return DefaultMaxDecodedBytes
	case l.MaxDecodedBytes < 0:
		return math.MaxInt64 // no limit
	}
	return l.MaxDecodedBytes
}

// maxExpansion returns the ratio cap, or -1 for no limit.
func (l *Limits) maxExpansion() int {
	switch {
	case l == nil || l.MaxExpansion == 0:
		return DefaultMaxExpansion
	case l.MaxExpansion < 0:
		return -1 // no limit
	}
	return l.MaxExpansion
}

// expanded reports whether a stage that output out bytes from wire wire
// bytes is over the ratio. It divides rather than multiplies so that a
// huge MaxExpansion cannot overflow.
func (l *Limits) expanded(out, wire int64) bool {
	m := l.maxExpansion()
	return m > 0 && out > ExpansionGrace && out/int64(m) > wire
}

// Errors. Test for them with errors.Is: every decoding failure arrives as
// a *DecodeError that wraps one of them. Problems visible in the headers
// (ErrUnsupported, ErrTooManyCodings, ErrPartial) come from
// Transport.RoundTrip, ParseCodings or NewReader, before any body is
// read; the others come from Reader.Read while the body streams.
var (
	// ErrUnsupported reports a content coding this package cannot decode
	// (including dcb and dcz): from ParseCodings and NewReader, and from
	// RoundTrip only with Transport.RejectUnknown. RoundTrip also returns
	// it for an AcceptEncoding entry it cannot send.
	ErrUnsupported = errs.Unsupported("httpencoding: unsupported content coding")
	// ErrTooManyCodings reports a chain longer than MaxCodings.
	ErrTooManyCodings = errors.New("httpencoding: too many content codings")
	// ErrPartial reports a 206 (Partial Content) response with a content
	// coding: a byte range of an encoded body cannot be decoded alone.
	ErrPartial = errors.New("httpencoding: partial response with a content coding")
	// ErrCorrupt reports malformed or truncated encoded data. The
	// DecodeError's Cause holds the codec's own error (gzip.ErrHeader,
	// brotli.ErrCorrupt, ...). A body cut short by the network is not
	// ErrCorrupt; see DecodeError.
	ErrCorrupt = errors.New("httpencoding: corrupt encoded body")
	// ErrTooLarge reports that a size limit was exceeded: Limits, or a
	// window limit.
	ErrTooLarge = errors.New("httpencoding: decoded body too large")
	// ErrExpansion reports that Limits.MaxExpansion was exceeded. It
	// wraps ErrTooLarge, so it matches both.
	ErrExpansion error = &tooLargeError{"httpencoding: expansion ratio exceeded"}
	// ErrWindow reports a window above MaxZstdWindow or MaxBrotliWindow,
	// or a chain above MaxChainWindow. It wraps ErrTooLarge.
	ErrWindow error = &tooLargeError{"httpencoding: window too large"}
)

// tooLargeError is a sentinel that also matches ErrTooLarge, without
// repeating ErrTooLarge's text in its message.
type tooLargeError struct{ msg string }

func (e *tooLargeError) Error() string        { return e.msg }
func (e *tooLargeError) Is(target error) bool { return target == ErrTooLarge }

// DecodeError describes a failed decode: which coding failed and why.
// errors.Is matches both its Err and its Cause.
//
// Errors that are not about the encoded data are never DecodeErrors:
// errors from the Base transport, and errors from the wire body (a
// cancelled context, a reset connection, io.ErrUnexpectedEOF when the
// body is shorter than its Content-Length) are returned as they are, even
// when they also make a decoder fail.
type DecodeError struct {
	// Coding is the normalized name of the coding that failed ("gzip",
	// ...). For ErrUnsupported it is the unknown token as received, lower
	// cased. Empty when the error is about the chain as a whole.
	Coding string
	// Stage is the coding's index in Content-Encoding order (0 is the
	// first listed, which is decoded last), or -1 for the whole chain.
	Stage int
	// Offset is the number of wire (encoded) bytes read when the error
	// happened; 0 for errors found in the headers.
	Offset int64
	// Err is one of the package's sentinel errors (ErrCorrupt, ...).
	Err error
	// Cause is the underlying codec error, or nil.
	Cause error
}

// Error returns "httpencoding: <coding>: <Err>[: <Cause>]". It does not
// panic when Err or Cause is nil.
func (e *DecodeError) Error() string {
	s := "decode error"
	if e.Err != nil {
		s = strings.TrimPrefix(e.Err.Error(), "httpencoding: ")
	}
	if e.Coding != "" {
		s = e.Coding + ": " + s
	}
	if e.Cause != nil {
		s += ": " + e.Cause.Error()
	}
	return "httpencoding: " + s
}

// Unwrap returns the non-nil ones of Err and Cause, for errors.Is and
// errors.As.
func (e *DecodeError) Unwrap() []error {
	var errs []error
	for _, err := range []error{e.Err, e.Cause} {
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// ParseCodings returns the content codings named by h's Content-Encoding
// fields, in the order listed (decoding goes in the reverse order).
// Several fields are joined as one comma-separated list. Tokens are
// trimmed and lower cased, "x-gzip" becomes Gzip, and "identity" and
// empty list members are dropped. A header without codings gives nil,
// nil.
//
// It returns a *DecodeError wrapping ErrUnsupported for any coding other
// than gzip, deflate, br and zstd, and ErrTooManyCodings for more than
// MaxCodings. It does not retain h; the slice is newly allocated. Safe
// for concurrent use.
func ParseCodings(h http.Header) ([]string, error) {
	var out []string
	for _, v := range h.Values("Content-Encoding") {
		for _, tok := range strings.Split(v, ",") {
			tok = strings.ToLower(strings.TrimSpace(tok))
			switch tok {
			case "", "identity":
				continue
			case "x-gzip":
				tok = Gzip
			case Gzip, Deflate, Brotli, Zstd:
			default:
				return nil, &DecodeError{Coding: tok, Stage: len(out), Err: ErrUnsupported}
			}
			out = append(out, tok)
		}
	}
	if len(out) > MaxCodings {
		return nil, &DecodeError{Stage: -1, Err: ErrTooManyCodings}
	}
	return out, nil
}

// Reader is a decoded body: it reads encoded bytes from an underlying
// reader and returns them decoded. Create one with NewReader; Transport
// creates one for each response body it decodes. The zero Reader is not
// usable.
//
// Read must be called from one goroutine at a time. Close, Codings,
// EncodedBytes and DecodedBytes are safe to call from any goroutine at
// any time, also while a Read is running.
type Reader struct {
	_ [0]func() // not comparable; fields to come
}

// NewReader returns a Reader that removes codings from r. codings is in
// Content-Encoding order, as ParseCodings returns it; the last one is
// removed first. Names are normalized as ParseCodings does. A nil or
// empty list passes r through unchanged, still counting bytes; no limit
// applies then. lim may be nil for the defaults; it is copied. codings is
// not retained.
//
// It returns a *DecodeError wrapping ErrUnsupported or ErrTooManyCodings
// for a bad list, and then reads nothing from r. Otherwise it reads
// nothing until the first Read.
//
// The Reader owns r from then on: Close closes r if r is an io.Closer.
//
// How Read behaves:
//
//   - Data decoded before a failure is returned first, then the error.
//   - Corrupt data gives an error matching ErrCorrupt; a broken limit,
//     ErrTooLarge (and ErrExpansion or ErrWindow where they apply).
//   - The first error other than io.EOF from r itself is returned as is,
//     ahead of any decoder error it causes, so a truncated or reset body
//     is not reported as ErrCorrupt.
//   - An empty input gives an empty output, without error, for every
//     coding (servers send "Content-Encoding: br" with no body).
//   - Input that ends cleanly in the middle of an encoded stream gives
//     an error matching ErrCorrupt and io.ErrUnexpectedEOF, after the
//     data decoded so far. Browsers accept such bodies; the Fetch
//     Standard calls them a decoding failure.
//   - Only the first gzip member is decoded. Its 8-byte trailer is
//     skipped without checking CRC-32 or size, and every byte after it,
//     a further member included, is ignored. Chromium and Firefox do the
//     same. After a complete deflate or br stream, any bytes are ignored.
//     zstd is strict, as in both browsers: bytes after a frame that do
//     not form another frame give ErrCorrupt.
//   - deflate is first decoded as zlib (RFC 1950). If that fails within
//     the first 1000 wire bytes before any output, the stage restarts on
//     the same bytes as raw DEFLATE (RFC 1951), as Chromium does.
//   - After the encoded data ends, the Reader reads and discards up to
//     MaxDrain more bytes looking for r's io.EOF, then returns io.EOF.
//     Reaching r's io.EOF is what lets net/http set HTTP trailers and
//     net/httpcache store the response; a body with more trailing data
//     than MaxDrain gets neither.
func NewReader(codings []string, r io.Reader, lim *Limits) (*Reader, error) {
	panic("unimplemented")
}

// Read reads up to len(p) decoded bytes into p, following io.Reader. See
// NewReader for what it returns. After Close it returns an error.
func (r *Reader) Read(p []byte) (int, error) { panic("unimplemented") }

// Close stops decoding and closes the underlying reader if it is an
// io.Closer, returning that Close's error. It is idempotent.
//
// Close may be called from another goroutine to abort a Read that is
// blocked on the network: the Read returns an error. Close itself only
// marks the Reader closed and closes the underlying reader; the decoders
// are released by the goroutine that owns them (the running Read before
// it returns, or Close when no Read is running), so Close never races
// with a Read.
func (r *Reader) Close() error { panic("unimplemented") }

// Codings returns the normalized codings being removed, in
// Content-Encoding order. When the base transport had already decoded
// the body (http.Response.Uncompressed), it is ["gzip"]. The slice is a
// copy the caller may keep.
func (r *Reader) Codings() []string { panic("unimplemented") }

// EncodedBytes returns how many wire (still encoded) bytes have been read
// from the underlying reader so far. After io.EOF it is the encoded body
// size of Resource Timing. It may run ahead of what DecodedBytes implies,
// by the decoders' read-ahead (up to 64 KiB). It is -1 when the base
// transport had already decoded the body.
func (r *Reader) EncodedBytes() int64 { panic("unimplemented") }

// DecodedBytes returns how many decoded bytes Read has returned so far.
func (r *Reader) DecodedBytes() int64 { panic("unimplemented") }

// Stats reports what Transport did with one response: whether it decoded
// the body, which codings it saw, and the encoded and decoded byte counts.
//
// Attach a Stats to a request with WithStats, then read it during or
// after reading the body. This works however the body is wrapped later:
// http.Client, for example, wraps the body when Client.Timeout is set, so
// a type assertion of resp.Body to *Reader can fail where Stats does not.
//
// The zero Stats is ready to use and reports nothing decoded. Its methods
// are safe for concurrent use and its counts update live while the body
// is read. Use one Stats per request: with redirects, http.Client sends
// every hop with the same context, so the Stats ends up describing the
// last response Transport handled.
type Stats struct {
	_ [0]func() // not comparable; fields to come
}

// Decoded reports whether the last response's body was replaced by a
// Reader. It is false before a response arrives, for pass-through cases
// (a caller-set Accept-Encoding, an unsupported coding) and for
// responses without
// a body.
func (s *Stats) Decoded() bool { panic("unimplemented") }

// Codings returns the last response's normalized codings as
// Reader.Codings does, or nil if it had none. When the body was passed
// through because of an unsupported coding, it holds the lower-cased
// tokens as received. The slice is a copy.
func (s *Stats) Codings() []string { panic("unimplemented") }

// EncodedBytes returns Reader.EncodedBytes of the last decoded body, in
// bytes, or 0 if there was none.
func (s *Stats) EncodedBytes() int64 { panic("unimplemented") }

// DecodedBytes returns Reader.DecodedBytes of the last decoded body, in
// bytes, or 0 if there was none.
func (s *Stats) DecodedBytes() int64 { panic("unimplemented") }

type statsKey struct{}

// WithStats returns a copy of ctx that makes Transport record into s for
// every request made with it. s must not be nil; the context keeps a
// pointer to it, so s must stay alive as long as the requests do.
func WithStats(ctx context.Context, s *Stats) context.Context {
	return context.WithValue(ctx, statsKey{}, s)
}

// Transport is an http.RoundTripper that asks servers for compressed
// responses and decodes them. Put it in http.Client.Transport, or call
// RoundTrip directly.
//
// The zero Transport is ready to use: it sends through
// http.DefaultTransport, advertises the default codings, decodes with the
// default Limits, and removes Content-Encoding and Content-Length from
// decoded responses, like net/http. A Transport is safe for concurrent
// use by many goroutines; do not change its fields after first use. It
// holds no resources of its own and needs no Close.
//
// RoundTrip never modifies the caller's request; it sends a clone with
// Accept-Encoding added:
//
//   - If the request already has Accept-Encoding, request and response
//     pass through untouched, as in net/http: the caller has taken over.
//   - A request with a Range header gets "Accept-Encoding: identity", as
//     the Fetch Standard does.
//   - Otherwise the request gets AcceptEncoding, or by default
//     "gzip, deflate, br, zstd" for https and wss URLs and "gzip, deflate"
//     for other schemes (browsers keep br and zstd off cleartext). HEAD
//     gets the same value as GET, as browsers send it, so its headers
//     describe what a GET would get.
//
// What it does with the response:
//
//   - A 101, 204 or 304 response, a response to HEAD, and a body of
//     http.NoBody are returned unchanged, headers included. So with
//     KeepHeaders false, a HEAD response keeps Content-Encoding and
//     Content-Length while the matching GET response loses them.
//   - If the base already decoded the body (http.Response.Uncompressed),
//     the body is wrapped only to count bytes.
//   - Content-Encoding is parsed as by ParseCodings. Too many codings, or
//     a 206 with any coding, make RoundTrip close the body and return a
//     nil response and a *DecodeError.
//   - If any coding is unsupported, the whole response is returned
//     undecoded, body and headers as received, as the Fetch Standard
//     ("if codings are not supported, return bytes") and Chromium do.
//     RejectUnknown makes it an ErrUnsupported failure instead. A coding
//     the request did not advertise counts as unsupported (br over http
//     by default), except gzip and deflate, which are always accepted,
//     as in Firefox.
//   - Otherwise Body becomes a *Reader that the caller must Close as
//     usual, ContentLength becomes -1 (unknown) and Uncompressed becomes
//     true. Header changes only as KeepHeaders says. Trailer is filled
//     by net/http when the body reaches io.EOF.
//
// Errors from Base are returned unchanged. If the request context carries
// a *Stats (see WithStats), RoundTrip records into it.
type Transport struct {
	// Base sends the requests. Nil means http.DefaultTransport. For an
	// *http.Transport, set DisableCompression: this Transport always
	// sets Accept-Encoding, so net/http will not decode anyway, but the
	// setting makes the intent plain.
	Base http.RoundTripper

	// AcceptEncoding lists the codings to advertise, in order of
	// preference, on every URL scheme. Nil means the defaults above. A
	// non-nil empty slice sends "Accept-Encoding: identity" (ask for no
	// coding). Each entry must be exactly "gzip", "deflate", "br", "zstd"
	// or "identity"; "*", "x-gzip", other codings and parameters such as
	// ";q=0.5" make RoundTrip fail with ErrUnsupported without sending.
	// The slice is only read; do not change it after first use.
	AcceptEncoding []string

	// KeepHeaders keeps Content-Encoding and Content-Length as the server
	// sent them, as the Fetch Standard requires; web/fetch sets it. Then
	// Content-Length is the encoded size, not the size of Body. The zero
	// value, false, removes both, like net/http, so code that trusts
	// Content-Length or decodes by Content-Encoding is not misled by a
	// body that is already decoded. Either way Stats has the codings and
	// sizes.
	KeepHeaders bool

	// RejectUnknown makes a response whose Content-Encoding names a
	// coding this package cannot decode fail with ErrUnsupported (the
	// body is closed). The zero value, false, returns such a response
	// undecoded with body and headers as received, as the Fetch Standard,
	// Chromium and net/http do; then Stats.Decoded is false. Set it when
	// undecoded bytes would be misread as content.
	RejectUnknown bool

	// Limits bound each decoded body. The zero value means the defaults
	// (see Limits).
	Limits Limits
}

// RoundTrip sends req through Base and decodes the response as described
// on Transport. It implements http.RoundTripper and is safe for
// concurrent use. It returns Base's error unchanged, or a *DecodeError
// for a response it refuses (see Transport); then the response is nil
// and its body already closed.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	panic("unimplemented")
}
