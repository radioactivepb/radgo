package download

// What nginx 1.24.0 and Apache 2.4.58, and servers that ignore parts of
// RFC 9110, did with resumed downloads, played back by a handler.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
)

// reply is how a played server answers one request.
type reply struct {
	data     []byte
	etag     string // as sent, W/ included; "" for none
	modified time.Time
	date     time.Time // zero means the time of the request
	ranges   bool      // honour Range
	ifRange  bool      // honour If-Range
	cut      int       // cut the connection after this many body bytes; 0: don't
	star     int       // answer a Range with at most this many bytes and "/*"; 0: don't
	chunked  bool      // no Content-Length
}

// play serves f's reply to each request.
func play(t *testing.T, f func(n int) reply) (url string, seen *[]string) {
	t.Helper()
	var log []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := f(len(log))
		log = append(log, r.Header.Get("Range"))
		h := w.Header()
		if p.etag != "" {
			h.Set("ETag", p.etag)
		}
		if !p.modified.IsZero() {
			h.Set("Last-Modified", p.modified.UTC().Format(http.TimeFormat))
		}
		if !p.date.IsZero() {
			h.Set("Date", p.date.UTC().Format(http.TimeFormat))
		}
		data, status := p.data, http.StatusOK
		ir := r.Header.Get("If-Range")
		match := ir == "" || ir == p.etag || ir == h.Get("Last-Modified")
		if rng := r.Header.Get("Range"); rng != "" && p.ranges && (match || !p.ifRange) {
			start, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
			if start >= len(data) {
				// Apache's 416 has no Content-Range
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			data, status = data[start:], http.StatusPartialContent
			if p.star > 0 {
				data = data[:min(p.star, len(data))]
				h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/*", start, start+len(data)-1))
			}
		}
		if !p.chunked {
			h.Set("Content-Length", strconv.Itoa(len(data)))
		}
		w.WriteHeader(status)
		if p.cut > 0 && p.cut < len(data) {
			w.Write(data[:p.cut])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(data)
	}))
	t.Cleanup(s.Close)
	return s.URL + "/v.bin", &log
}

func once() *Options {
	return &Options{Retry: &retry.Options{MaxAttempts: 1}}
}

func wantFile(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s holds %d bytes, not the %d wanted (%.20q...)", name, len(got), len(want), got)
	}
}

var (
	oldData = []byte(strings.Repeat("a", 4000))
	newData = []byte(strings.Repeat("k", 4000))
	anHour  = time.Now().Add(-time.Hour).Truncate(time.Second)
)

// Apache sends no Content-Range with 416, so a complete ".part" file could
// not be confirmed by asking for what comes after it.
func TestCompletePartNoContentRange(t *testing.T) {
	url, seen := play(t, func(n int) reply {
		p := reply{data: oldData, etag: `"fa0-66374100a39cb"`, modified: anHour, ranges: true, ifRange: true}
		if n == 0 {
			p.cut = 1000
		}
		return p
	})
	name := filepath.Join(t.TempDir(), "v.bin")
	if _, err := File(context.Background(), url, name, once()); err == nil {
		t.Fatal("no error from a cut download")
	}
	os.WriteFile(name+PartSuffix, oldData, 0o644) // all there, never renamed
	res, err := File(context.Background(), url, name, once())
	if err != nil {
		t.Fatal(err)
	}
	wantFile(t, name, oldData)
	if res.Resumed != 4000 || (*seen)[1] != "bytes=3999-" {
		t.Errorf("resumed %d, requests %q", res.Resumed, *seen)
	}
}

// Apache tags a file written in this second weakly, and Last-Modified is
// its Date: written again within the second, it has the same date. The
// bytes of the two must not be joined.
func TestFreshFileNotResumedByDate(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	url, _ := play(t, func(n int) reply {
		p := reply{data: oldData, etag: `W/"fa0-66374170e32df"`, modified: now, date: now, ranges: true, ifRange: true}
		if n == 0 {
			p.cut = 1000
		} else {
			p.data = newData
		}
		return p
	})
	name := filepath.Join(t.TempDir(), "v.bin")
	if _, err := File(context.Background(), url, name, once()); err == nil {
		t.Fatal("no error from a cut download")
	}
	// Nothing to resume it with, so it is not left behind.
	if _, err := os.Lstat(name + PartSuffix); !os.IsNotExist(err) {
		t.Errorf("an unresumable .part file was kept: %v", err)
	}
	res, err := File(context.Background(), url, name, once())
	if err != nil {
		t.Fatal(err)
	}
	wantFile(t, name, newData)
	if res.Resumed != 0 {
		t.Errorf("resumed %d", res.Resumed)
	}
}

// A weak tag leaves the date to resume with. Once the server's tag is
// strong, ToDir must still find its own ".part" file.
func TestToDirResumesAfterWeakTag(t *testing.T) {
	url, _ := play(t, func(n int) reply {
		p := reply{data: oldData, etag: `W/"fa0-1"`, modified: anHour, ranges: true, ifRange: true}
		if n == 0 {
			p.cut = 1000
		} else {
			p.etag = `"fa0-1"`
		}
		return p
	})
	dir := t.TempDir()
	if _, err := ToDir(context.Background(), url, dir, once()); err == nil {
		t.Fatal("no error from a cut download")
	}
	res, err := ToDir(context.Background(), url, dir, once())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Name) != "v.bin" || res.Resumed != 1000 {
		t.Errorf("got %s, resumed %d", filepath.Base(res.Name), res.Resumed)
	}
	wantFile(t, res.Name, oldData)
}

// Some servers ignore If-Range and send the range of the new file. Its
// entity tag or its size shows it.
func TestIfRangeIgnored(t *testing.T) {
	for what, second := range map[string]reply{
		"another tag":  {data: newData, etag: `"2"`},
		"another size": {data: newData[:3000], etag: `"1"`},
		"another date": {data: newData, modified: anHour.Add(time.Minute)},
	} {
		t.Run(what, func(t *testing.T) {
			url, _ := play(t, func(n int) reply {
				if n == 0 {
					p := reply{data: oldData, etag: `"1"`, ranges: true, cut: 1000}
					if second.etag == "" {
						p.etag, p.modified = "", anHour
					}
					return p
				}
				p := second
				p.ranges = true
				return p
			})
			name := filepath.Join(t.TempDir(), "v.bin")
			if _, err := File(context.Background(), url, name, once()); err == nil {
				t.Fatal("no error from a cut download")
			}
			if _, err := File(context.Background(), url, name, once()); err != nil {
				t.Fatal(err)
			}
			wantFile(t, name, second.data)
		})
	}
}

// A server without ranges that cuts at varying points made some progress
// every other attempt, which started the count of attempts over, for ever.
func TestRetriesEndWithoutRanges(t *testing.T) {
	url, seen := play(t, func(n int) reply {
		return reply{data: oldData, etag: `"1"`, cut: 1000 + n%2*500}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := File(ctx, url, filepath.Join(t.TempDir(), "v.bin"),
		&Options{Retry: &retry.Options{MaxAttempts: 3, Initial: time.Millisecond, Max: time.Millisecond}})
	if !errors.Is(err, retry.ErrExhausted) || ctx.Err() != nil {
		t.Fatalf("after %d attempts: %v", len(*seen), err)
	}
	if len(*seen) > 5 {
		t.Errorf("%d attempts", len(*seen))
	}
}

// A 206 whose size is "*" says nothing of where the file ends: its part was
// published as the whole file.
func TestUnknownSizeRange(t *testing.T) {
	for _, tc := range []struct {
		name     string
		chunked  bool // the first answer gave no size either
		star     int
		requests []string
		resumed  int64
	}{
		{"part of the rest", false, 1000, []string{"", "bytes=1000-", ""}, 0},
		{"all of the rest", false, 4000, []string{"", "bytes=1000-"}, 1000},
		{"size never known", true, 4000, []string{"", "bytes=1000-", ""}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, seen := play(t, func(n int) reply {
				p := reply{data: oldData, etag: `"v1"`, ranges: true, ifRange: true, star: tc.star, chunked: tc.chunked}
				if n == 0 {
					p.cut = 1000
				}
				return p
			})
			name := filepath.Join(t.TempDir(), "v.bin")
			if _, err := File(context.Background(), url, name, once()); err == nil {
				t.Fatal("no error from a cut download")
			}
			res, err := File(context.Background(), url, name, once())
			if err != nil {
				t.Fatal(err)
			}
			wantFile(t, name, oldData)
			if res.Resumed != tc.resumed || !slices.Equal(*seen, tc.requests) {
				t.Errorf("resumed %d, requests %q", res.Resumed, *seen)
			}
		})
	}
}

// /get?id=1 and /get?id=2 may be two files with the same date and size: only
// a strong ETag continues one query's bytes with another's.
func TestDownloadOtherQuery(t *testing.T) {
	for _, tc := range []struct {
		name, etag, query2 string
		resumed            int64
	}{
		{"date, same query", "", "id=1", 1000},
		{"date, other query", "", "id=2", 0},
		{"date, no query", "", "", 0},
		{"weak ETag, other query", `W/"v"`, "id=2", 0},
		{"strong ETag, other query", `"v"`, "id=2", 1000},
	} {
		for _, toDir := range []bool{false, true} {
			// The second file's bytes differ where it is another file.
			second := oldData
			if tc.resumed == 0 {
				second = newData
			}
			u, _ := play(t, func(n int) reply {
				r := reply{data: oldData, etag: tc.etag, modified: anHour, ranges: true, ifRange: true}
				if n == 0 {
					r.cut = 1000
				} else {
					r.data = second
				}
				return r
			})
			dir := t.TempDir()
			get := func(query string) (*Result, error) {
				if toDir {
					return ToDir(context.Background(), u+"?"+query, dir, once())
				}
				return File(context.Background(), u+"?"+query, filepath.Join(dir, "v.bin"), once())
			}
			if _, err := get("id=1"); err == nil {
				t.Fatal("the first download did not fail")
			}
			res, err := get(tc.query2)
			if err != nil {
				t.Fatalf("%s, toDir %v: %v", tc.name, toDir, err)
			}
			if res.Resumed != tc.resumed {
				t.Errorf("%s, toDir %v: resumed %d bytes, want %d", tc.name, toDir, res.Resumed, tc.resumed)
			}
			wantFile(t, res.Name, second)
		}
	}
}
