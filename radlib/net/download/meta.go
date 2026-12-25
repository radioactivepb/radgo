package download

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// maxMeta bounds the ".part.meta" file that is read back.
const maxMeta = 4 << 10

// maxValidator bounds an ETag or Last-Modified value that is stored.
const maxValidator = 1 << 10

// validator identifies the remote file the bytes of a ".part" file came
// from.
type validator struct {
	etag         string // strong entity tag, quotes included; "" if none
	lastModified string // "" if none
	length       int64  // the file's size, -1 when unknown
	source       string // sourceOf the URL asked for; "" for a Reader's
	query        string // queryOf the URL asked for, when there is no etag
}

// sourceOf returns the hash of rawURL that a ".part.meta" file keeps, so
// that the bytes one URL gave are never continued from another, whose
// server may use the same validator by chance or on purpose. The query is
// left out (see queryOf), since signed download links change it for each request; so are
// the user name and password. It is a hash because a path may be private.
func sourceOf(rawURL string) string {
	id := rawURL
	if u, err := url.Parse(rawURL); err == nil {
		id = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath()
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// queryOf returns the hash of rawURL's query. The query may name another file
// (/get?id=2), and two files often have the same date, so a date continues
// only the bytes of the same query. A strong entity tag does it for any.
func queryOf(rawURL string) string {
	var q string
	if u, err := url.Parse(rawURL); err == nil {
		q = u.RawQuery
	}
	sum := sha256.Sum256([]byte(q))
	return hex.EncodeToString(sum[:])
}

// isSource reports whether s looks like a result of sourceOf or queryOf.
func isSource(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

// validatorOf returns the validators of a full (200) response that If-Range
// can use: a strong ETag, or Last-Modified.
func validatorOf(resp *http.Response) validator {
	v := validator{length: resp.ContentLength}
	if e := resp.Header.Get("ETag"); isStrongETag(e) {
		v.etag = e
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" && len(lm) <= maxValidator && clean(lm) {
		if _, err := http.ParseTime(lm); err == nil {
			v.lastModified = lm
		}
	}
	return v
}

// isStrongETag reports whether e is a well-formed strong entity tag
// (RFC 9110, section 8.8.3): weak tags cannot be used with If-Range.
func isStrongETag(e string) bool {
	if len(e) < 2 || len(e) > maxValidator || e[0] != '"' || e[len(e)-1] != '"' {
		return false
	}
	for i := 1; i < len(e)-1; i++ {
		if c := e[i]; c == '"' || c < 0x21 || c == 0x7f {
			return false
		}
	}
	return true
}

// clean reports whether s has no control characters, so it can be stored
// on one line and sent in a header.
func clean(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

func (v validator) ok() bool { return v.etag != "" || v.lastModified != "" }

// ifRange returns the If-Range value: the entity tag when there is one,
// else the date.
func (v validator) ifRange() string {
	if v.etag != "" {
		return v.etag
	}
	return v.lastModified
}

// matches reports whether a full response is for the same remote file as v.
// A date is compared also when the response has an entity tag: v has none
// when the server's tag was weak then, as Apache's is for a file written in
// the last second.
func (v validator) matches(resp *http.Response) bool {
	w := validatorOf(resp)
	if !v.ok() || (v.length >= 0 && w.length >= 0 && v.length != w.length) {
		return false
	}
	if v.etag != "" {
		return v.etag == w.etag
	}
	return v.lastModified == w.lastModified
}

// conflicts reports whether a partial response shows that it is of another
// version of the file than v: not every server honours If-Range.
func (v validator) conflicts(resp *http.Response) bool {
	w := validatorOf(resp)
	if v.etag != "" {
		return w.etag != "" && w.etag != v.etag
	}
	return v.lastModified != "" && w.lastModified != "" && w.lastModified != v.lastModified
}

// strongDate reports whether a response's Last-Modified can validate a
// resume (RFC 9110, section 8.8.2.2): it lies before the response's Date.
// Otherwise the file may change again within the second the date names.
func strongDate(h http.Header) bool {
	modified, err := http.ParseTime(h.Get("Last-Modified"))
	if err != nil {
		return false
	}
	sent, err := http.ParseTime(h.Get("Date"))
	return err == nil && modified.Before(sent)
}

func (v validator) marshal() []byte {
	var b bytes.Buffer
	b.WriteString("radlib-download 1\n")
	if v.etag != "" {
		b.WriteString("etag " + v.etag + "\n")
	}
	if v.lastModified != "" {
		b.WriteString("last-modified " + v.lastModified + "\n")
	}
	b.WriteString("source " + v.source + "\n")
	if v.query != "" {
		b.WriteString("query " + v.query + "\n")
	}
	b.WriteString("length " + strconv.FormatInt(v.length, 10) + "\n")
	return b.Bytes()
}

// parseMeta reads what marshal wrote; ok is false for anything else.
func parseMeta(data []byte) (v validator, ok bool) {
	if len(data) > maxMeta {
		return validator{}, false
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 || lines[0] != "radlib-download 1" || lines[len(lines)-1] != "" {
		return validator{}, false
	}
	haveLength := false
	for _, l := range lines[1 : len(lines)-1] {
		key, val, found := strings.Cut(l, " ")
		if !found {
			return validator{}, false
		}
		switch key {
		case "etag":
			if !isStrongETag(val) {
				return validator{}, false
			}
			v.etag = val
		case "last-modified":
			if _, err := http.ParseTime(val); err != nil || !clean(val) {
				return validator{}, false
			}
			v.lastModified = val
		case "source":
			if !isSource(val) {
				return validator{}, false
			}
			v.source = val
		case "query":
			if !isSource(val) {
				return validator{}, false
			}
			v.query = val
		case "length":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < -1 {
				return validator{}, false
			}
			v.length, haveLength = n, true
		default:
			return validator{}, false
		}
	}
	if !haveLength || v.source == "" || !v.ok() {
		return validator{}, false
	}
	return v, true
}

// readMeta reads the validator file name, for bytes that rawURL is to
// continue: ok is false when they came from another URL.
// Anything but a regular file there is no validator.
func readMeta(name, rawURL string) (validator, bool) {
	lfi, err := os.Lstat(name)
	if err != nil || !lfi.Mode().IsRegular() {
		return validator{}, false
	}
	f, err := os.Open(name)
	if err != nil {
		return validator{}, false
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !os.SameFile(fi, lfi) {
		return validator{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMeta+1))
	if err != nil {
		return validator{}, false
	}
	v, ok := parseMeta(data)
	if !ok || v.source != sourceOf(rawURL) || (v.etag == "" && v.query != queryOf(rawURL)) {
		return validator{}, false
	}
	return v, true
}

// parseContentRange parses a Content-Range value (RFC 9110, section
// 14.4): "bytes first-last/size" or "bytes */size", with "*" for an
// unknown size. first and last are -1 in the second form, size is -1 when
// unknown.
func parseContentRange(s string) (first, last, size int64, ok bool) {
	rest, found := strings.CutPrefix(s, "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rng, sz, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, 0, false
	}
	size = -1
	if sz != "*" {
		n, ok := parseLength(sz)
		if !ok {
			return 0, 0, 0, false
		}
		size = n
	}
	if rng == "*" {
		return -1, -1, size, size >= 0
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, 0, false
	}
	first, ok1 := parseLength(a)
	last, ok2 := parseLength(b)
	if !ok1 || !ok2 || last < first || (size >= 0 && last >= size) {
		return 0, 0, 0, false
	}
	return first, last, size, true
}

// parseLength parses a non-negative decimal of at most 18 digits.
func parseLength(s string) (int64, bool) {
	if s == "" || len(s) > 18 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}
