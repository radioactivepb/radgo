// Package httpencoding decodes HTTP response bodies that a server
// compressed with a content coding (the Content-Encoding header field,
// RFC 9110 8.4). It works as an http.RoundTripper, so any http.Client can
// use it, and as a plain io.Reader for bodies that are already stored.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch, so do not use it
// in applications. NewReader, Transport.RoundTrip and every Reader and Stats
// method panic with "unimplemented"; only ParseCodings, WithStats, the errors
// and the Limits defaults work.
//
// # What it decodes
//
// Supported codings:
//
//   - gzip (RFC 1952), also spelled x-gzip. As in Chromium and Firefox,
//     only the first member is decoded and bytes after it are ignored.
//   - deflate: zlib-wrapped (RFC 1950), or raw DEFLATE (RFC 1951) when
//     zlib decoding fails at the start.
//   - br, Brotli (RFC 7932), window up to 16 MiB.
//   - zstd, Zstandard (RFC 8878), window up to 8 MiB, no dictionaries.
//
// A body may carry a chain such as "Content-Encoding: gzip, br" (gzip was
// applied first, then br). Chains of up to [MaxCodings] codings decode in
// reverse order, last listed first. A response with any other coding is
// returned undecoded, as the Fetch Standard says, unless
// [Transport.RejectUnknown] is set.
//
// # When to use it
//
// Use it when a Go program needs more than net/http offers. net/http's
// http.Transport decodes only gzip, only when it added Accept-Encoding
// itself, and has no size limits. This package adds br, zstd and deflate,
// chains, limits against decompression bombs, byte counts (encoded and
// decoded), and a mode that keeps the response headers as the server sent
// them, which web/fetch and browsers need.
//
// Do not use it to compress request bodies (it never encodes anything),
// for Transfer-Encoding (net/http already removes chunked framing), or
// for a server: it decodes responses on the client side only. If plain
// gzip from trusted servers is all you need, net/http's built-in support
// is enough.
//
// # Quick start: a plain client
//
// Wrap a transport whose own compression is turned off. The zero
// Transport advertises the default codings, applies the default limits,
// and, like net/http, removes Content-Encoding and Content-Length from
// decoded responses:
//
//	client := &http.Client{Transport: &httpencoding.Transport{
//		Base: &http.Transport{DisableCompression: true},
//	}}
//	resp, err := client.Get("https://example.com/")
//	if err != nil {
//		return err
//	}
//	defer resp.Body.Close()
//	body, err := io.ReadAll(resp.Body) // decoded bytes
//
// A body that is corrupt or breaks a limit fails while it is read: Read
// returns an error that matches [ErrCorrupt] or [ErrTooLarge] with
// errors.Is. A response with an unsupported coding comes back undecoded
// with its headers intact; check [Stats] or set [Transport.RejectUnknown]
// to make Do (Get) fail with [ErrUnsupported] instead.
//
// To learn what was decoded and how big it was on the wire, attach a
// [Stats] to the request's context with [WithStats] and read it after the
// body.
//
// # Quick start: fetch-style (headers as received)
//
// A browser keeps Content-Encoding and Content-Length as the server sent
// them while handing out the decoded body. Set KeepHeaders, and put the
// decoder above a cache so that the cache stores the encoded bytes:
//
//	t := &httpencoding.Transport{
//		Base:        &httpcache.Transport{Base: &http.Transport{DisableCompression: true}},
//		KeepHeaders: true,
//		Limits:      httpencoding.Limits{MaxDecodedBytes: 256 << 20},
//	}
//
// # Decoding without HTTP
//
// [ParseCodings] turns Content-Encoding header fields into a list, and
// [NewReader] decodes a stored body with that list under the same limits.
//
// # Limits
//
// Every body is bounded by [Limits]: at most 1 GiB decoded per stage by
// default, at most 1000 decoded bytes per wire byte after the first
// 64 MiB, and at most [MaxChainWindow] bytes of decoder windows per body.
// The zero Limits are these safe defaults. To allow more, set a larger
// value; a negative value means no limit, for trusted servers only.
//
// # Concurrency
//
// A Transport is safe for concurrent use by many goroutines. A Reader is
// read from one goroutine, but may be closed from another.
//
// # Status
//
// Experimental: an API sketch. ParseCodings, the errors and the limit
// defaults work; every decoding function panics with "unimplemented"
// (see DESIGN.md). The zstd window limit will use compress/zstd's
// ReaderOptions.MaxWindow (zstd.HTTPMaxWindow, 8 MiB). Compression
// Dictionary Transport (RFC 9842, the dcb and dcz codings) is not
// supported.
package httpencoding
