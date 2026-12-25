// Package download fetches a URL into a local file over net/http, so that
// an interrupted download resumes where it stopped, a damaged one is never
// published, and the user sees how far it got.
//
//	res, err := download.File(ctx, "https://example.org/big.iso", "/home/me/Downloads/big.iso", &download.Options{
//		Integrity: "sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=",
//		OnProgress: func(p download.Progress) {
//			fmt.Printf("%d of %d bytes, %.0f B/s\n", p.Done, p.Total, p.Rate)
//		},
//	})
//
// The data is written to the target's name plus ".part" and moved into
// place with sys/atomicfile's Rename once it is complete and verified, so
// the target is either missing (or its old contents) or the whole verified
// file. A failed or cancelled download keeps its ".part" file; the next
// call for the same target and URL picks it up and asks the server for the rest
// with a Range request (RFC 9110, section 14). The response's validator,
// a strong ETag or else Last-Modified, is kept next to it in a small
// ".part.meta" file and sent as If-Range, so a file that changed on the
// server is downloaded again from the start instead of being spliced onto
// old bytes. A server that ignores If-Range is caught by the size, ETag
// or date of its answer. A Last-Modified date counts only when it lies
// before the response's Date, since a file may be written again within the
// same second (section 8.8.2.2). Without a validator there is no resume:
// the download starts over, and a failed one leaves no ".part" file. It
// also starts over when the ".part" file came from another URL, since two
// servers can use the same validator for different files. A URL that differs
// only in the query is continued by a strong ETag, so a signed link that is
// new each time still resumes, but not by a date.
//
// A validator is only as good as the server's: two versions of a file that
// it gives the same ETag, date and size are joined. nginx makes its ETag
// from the size and the modification time in whole seconds. The same goes for
// two files of one path that differ only in the query, such as /get?id=1 and
// /get?id=2, if the server gives them the same strong ETag. Give
// Options.Integrity or Sum where that matters.
//
// Network errors and transient statuses (408, 429, 5xx) are retried with
// net/retry, honouring Retry-After; each retry resumes from the bytes
// already written, and the backoff starts over whenever an attempt got
// further than any before it. Options.Limiter caps the bandwidth (a net/retry Limiter, so
// one limiter can be shared by several downloads), and Options.OnProgress
// reports bytes, rate and estimated time left.
//
// There is no timeout of its own: a server that stops sending without
// closing is waited for until ctx ends (for a Reader, until Close). Bound it
// with ctx.
//
// Verification is by Subresource Integrity metadata (web/sri, such as
// "sha384-..."), by any hash.Hash and expected sum, or both. The hashes
// are fed as the data arrives (and from the ".part" file on resume), so
// there is no second read of the file. A file that fails verification is
// deleted with its ".part" file.
//
// ToDir names the file from the response: the Content-Disposition
// filename (RFC 6266, with RFC 8187 filename* preferred), else the last
// segment of the URL path, made safe by SafeName and numbered "name (1).ext"
// when the folder already has one. ParseDisposition and SafeName are
// exported for apps that choose the name themselves.
//
// Requests ask for "Accept-Encoding: identity", so the file holds the
// bytes the server sends and byte offsets mean the same on every attempt.
// A server that still answers with a Content-Encoding (a .tar.gz served
// as "Content-Encoding: gzip") gets those bytes saved as they are.
//
// Only one download may write a target at a time: the ".part" file is
// locked with sys/flock, and a second download of the same target fails
// with ErrBusy instead of mixing data.
//
// # Shared folders
//
// In a folder with the sticky bit that others may write to, such as /tmp,
// File refuses a file or symbolic link at the target's name or its ".part"
// name that belongs to another user (neither the process's own, the
// folder's owner nor root) with an error matching fs.ErrPermission, and
// ToDir takes another name. Elsewhere File follows a link at the target,
// as sys/atomicfile does, and ToDir never does. To hold the target's name
// against other users, ToDir (and File in such a folder) puts an empty file
// there just before the finished one replaces it. In a folder that others
// may write to without the sticky bit, they can replace the finished file
// at any time, so download to a folder of the user's own first. There are
// no such checks of the owner on Windows, where the folder's access rules
// decide.
//
// # Reading at any offset
//
// NewReader opens a remote file for reading without downloading it: the
// Reader it returns is an io.ReaderAt and io.ReadSeeker that asks for
// the bytes it needs with Range requests, a block (ReaderOptions.BlockSize,
// 256 KiB by default) at a time, and keeps the last blocks it read
// (ReaderOptions.CacheBlocks, 16 by default). It suits formats read from
// a directory at the end, such as ZIP archives (zip.NewReader(r,
// r.Size())), and media players seeking in a large file. Requests carry
// the validator of the first answer as If-Range, so a file that changed
// on the server fails with ErrChanged instead of mixing versions; a
// server that ignores Range fails with ErrNoRange (unless the file fits
// in one block). Each request is retried like a download's.
//
// # Limits
//
// A file larger than Options.MaxSize (DefaultMaxSize, 64 GiB) is refused,
// from its Content-Length when the server sends one and otherwise when
// the data passes the limit. The ".part.meta" file is read only up to
// 4 KiB. ParseDisposition works on at most MaxDispositionLength
// bytes. A Reader holds at most CacheBlocks blocks plus the ones being
// fetched; BlockSize is at most MaxBlockSize (64 MiB) and the cache at
// most MaxCacheBytes (1 GiB). SafeName keeps names to 255 bytes; ToDir keeps them to 245, so
// that the ".part.meta" file next to the target fits in 255 as well.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tried on Linux against nginx 1.24.0 (HTTP/1.1,
// and HTTP/2 over TLS) and Apache 2.4.58 (HTTP/1.1) on loopback: cut and
// resumed downloads, files changed between attempts, redirects, Basic
// authentication, compression, chunked answers and a Reader over a ZIP
// archive. The unit tests, file locking and rename among them, also run on
// GitHub's Windows and macOS machines. Not tried: CDNs, object stores,
// HTTP proxies, HTTP/3 and real networks. There is no download in parallel
// segments.
package download
