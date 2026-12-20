package http3

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func hf(nv ...string) []HeaderField {
	var out []HeaderField
	for i := 0; i < len(nv); i += 2 {
		out = append(out, HeaderField{Name: nv[i], Value: nv[i+1]})
	}
	return out
}

// TestReadFrame checks the frame layout of RFC 9114 section 7.1 (type and
// length as QUIC variable-length integers, then the payload) and the errors
// for streams that end inside a frame.
func TestReadFrame(t *testing.T) {
	tests := []struct {
		name    string
		in      []byte
		max     uint64
		typ     uint64
		payload string
		err     error // matched with errors.Is; nil means success
		anyErr  bool  // any error
	}{
		{name: "DATA", in: []byte{0x00, 0x03, 'a', 'b', 'c'}, max: 10, typ: 0, payload: "abc"},
		{name: "HEADERS", in: []byte{0x01, 0x02, 'h', 'i'}, max: 10, typ: 1, payload: "hi"},
		{name: "empty payload", in: []byte{0x04, 0x00}, max: 10, typ: 4},
		{name: "two byte type", in: []byte{0x40, 0x41, 0x01, 'x'}, max: 10, typ: 0x41, payload: "x"},
		{name: "four byte type", in: []byte{0x80, 0x00, 0x40, 0x00, 0x00}, max: 10, typ: 0x4000},
		{name: "two byte length", in: append([]byte{0x00, 0x40, 0x05}, "hello"...), max: 10, typ: 0, payload: "hello"},
		{name: "length at the limit", in: []byte{0x00, 0x02, 'a', 'b'}, max: 2, typ: 0, payload: "ab"},
		{name: "length over the limit", in: []byte{0x00, 0x03, 'a', 'b', 'c'}, max: 2, anyErr: true},
		{name: "huge declared length is refused before reading", in: []byte{0x00, 0xc0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, max: 1 << 20, anyErr: true},
		{name: "empty stream", in: nil, max: 10, err: io.EOF},
		{name: "end after type", in: []byte{0x00}, max: 10, err: io.ErrUnexpectedEOF},
		{name: "end inside type", in: []byte{0x40}, max: 10, err: io.ErrUnexpectedEOF},
		{name: "end inside length", in: []byte{0x00, 0x40}, max: 10, err: io.ErrUnexpectedEOF},
		{name: "end inside payload", in: []byte{0x00, 0x05, 'a', 'b'}, max: 10, err: io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typ, p, err := readFrame(bufio.NewReader(bytes.NewReader(tt.in)), tt.max)
			switch {
			case tt.anyErr:
				if err == nil {
					t.Fatalf("readFrame = %d, %q, nil; want an error", typ, p)
				}
			case tt.err != nil:
				if !errors.Is(err, tt.err) {
					t.Fatalf("error = %v, want %v", err, tt.err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if typ != tt.typ || string(p) != tt.payload {
					t.Errorf("readFrame = %d, %q; want %d, %q", typ, p, tt.typ, tt.payload)
				}
			}
		})
	}

	t.Run("consecutive frames", func(t *testing.T) {
		var b []byte
		b = appendFrame(b, 0x01, []byte("one"))
		b = appendFrame(b, 0x00, nil)
		b = appendFrame(b, 0x21, bytes.Repeat([]byte{7}, 300)) // two-byte length, reserved type
		br := bufio.NewReader(bytes.NewReader(b))
		for i, want := range []struct {
			typ uint64
			n   int
		}{{1, 3}, {0, 0}, {0x21, 300}} {
			typ, p, err := readFrame(br, 1000)
			if err != nil || typ != want.typ || len(p) != want.n {
				t.Fatalf("frame %d = %d, %d bytes, %v; want %d, %d", i, typ, len(p), err, want.typ, want.n)
			}
		}
		if _, _, err := readFrame(br, 1000); err != io.EOF {
			t.Errorf("after the last frame: %v, want io.EOF", err)
		}
	})
}

// TestAppendFrame checks the encoder against the layout above, including the
// length boundary where the length grows to two bytes.
func TestAppendFrame(t *testing.T) {
	tests := []struct {
		typ  uint64
		n    int
		head []byte
	}{
		{0x00, 0, []byte{0x00, 0x00}},
		{0x01, 63, []byte{0x01, 0x3f}},
		{0x01, 64, []byte{0x01, 0x40, 0x40}},
		{0x04, 16383, []byte{0x04, 0x7f, 0xff}},
		{0x04, 16384, []byte{0x04, 0x80, 0x00, 0x40, 0x00}},
		{0x21, 1, []byte{0x21, 0x01}},
		{0x40, 1, []byte{0x40, 0x40, 0x01}},
		{0x4001, 1, []byte{0x80, 0x00, 0x40, 0x01, 0x01}},
	}
	for _, tt := range tests {
		payload := bytes.Repeat([]byte{0xab}, tt.n)
		got := appendFrame([]byte{0xee}, tt.typ, payload)
		want := append(append([]byte{0xee}, tt.head...), payload...)
		if !bytes.Equal(got, want) {
			t.Errorf("appendFrame(%#x, %d bytes): header %x, want %x", tt.typ, tt.n, got[:min(len(got), 6)], want[:min(len(want), 6)])
		}
		typ, p, err := readFrame(bufio.NewReader(bytes.NewReader(got[1:])), 1<<20)
		if err != nil || typ != tt.typ || !bytes.Equal(p, payload) {
			t.Errorf("round trip of %#x/%d: %d, %d bytes, %v", tt.typ, tt.n, typ, len(p), err)
		}
	}
}

func TestReadVarint(t *testing.T) {
	tests := []struct {
		in   string
		want uint64
		err  error
	}{
		{"\x25", 37, nil},
		{"\x7b\xbd", 15293, nil},
		{"\x9d\x7f\x3e\x7d", 494878333, nil},
		{"\xc2\x19\x7c\x5e\xff\x14\xe8\x8c", 151288809941952652, nil}, // RFC 9000 A.1
		{"", 0, io.EOF},
		{"\x7b", 0, io.ErrUnexpectedEOF},
		{"\xc2\x19\x7c", 0, io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		got, err := readVarint(bufio.NewReader(strings.NewReader(tt.in)))
		if !errors.Is(err, tt.err) || got != tt.want {
			t.Errorf("readVarint(%q) = %d, %v; want %d, %v", tt.in, got, err, tt.want, tt.err)
		}
	}
	other := errors.New("stream reset")
	if got := midFrame(other); got != other {
		t.Errorf("midFrame changed a non-EOF error: %v", got)
	}
	if got := midFrame(io.EOF); got != io.ErrUnexpectedEOF {
		t.Errorf("midFrame(EOF) = %v", got)
	}
}

// TestRequestFieldsTable checks the http.Request to HTTP/3 field mapping
// (RFC 9114 section 4.3.1 and 4.2: pseudo-headers first, lower-case names,
// connection-specific fields removed).
func TestRequestFieldsTable(t *testing.T) {
	mk := func(method, url string, body io.Reader, hdr ...string) *http.Request {
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(hdr); i += 2 {
			req.Header.Add(hdr[i], hdr[i+1])
		}
		return req
	}
	tests := []struct {
		name string
		req  *http.Request
		want []HeaderField
		err  string // substring; empty means success
	}{
		{"get", mk("GET", "https://example.com/x?y=1", nil),
			hf(":method", "GET", ":scheme", "https", ":authority", "example.com", ":path", "/x?y=1"), ""},
		{"empty path becomes slash", mk("GET", "https://example.com", nil),
			hf(":method", "GET", ":scheme", "https", ":authority", "example.com", ":path", "/"), ""},
		{"default port dropped, other kept", mk("GET", "https://example.com:8443/", nil),
			hf(":method", "GET", ":scheme", "https", ":authority", "example.com:8443", ":path", "/"), ""},
		{"443 dropped", mk("GET", "https://example.com:443/", nil),
			hf(":method", "GET", ":scheme", "https", ":authority", "example.com", ":path", "/"), ""},
		{"Host overrides URL host", func() *http.Request {
			r := mk("GET", "https://example.com/", nil)
			r.Host = "virtual.test"
			return r
		}(), hf(":method", "GET", ":scheme", "https", ":authority", "virtual.test", ":path", "/"), ""},
		{"options star", func() *http.Request {
			r := mk("OPTIONS", "https://example.com/", nil)
			r.URL.Path, r.URL.RawPath = "*", ""
			return r
		}(), hf(":method", "OPTIONS", ":scheme", "https", ":authority", "example.com", ":path", "*"), ""},
		{"connect has only method and authority", mk("CONNECT", "https://example.com:8443", nil),
			hf(":method", "CONNECT", ":authority", "example.com:8443"), ""},
		{"fields sorted and lower-cased", mk("GET", "https://e.test/", nil, "Zeta", "1", "Alpha", "2", "Alpha", "3"),
			hf(":method", "GET", ":scheme", "https", ":authority", "e.test", ":path", "/", "alpha", "2", "alpha", "3", "zeta", "1"), ""},
		{"connection specific fields dropped", mk("GET", "https://e.test/", nil,
			"Connection", "close, X-Private", "X-Private", "p", "Keep-Alive", "5", "Proxy-Connection", "k",
			"Transfer-Encoding", "chunked", "Upgrade", "h2c", "Host", "ignored", "Content-Length", "99", "X-Keep", "k"),
			hf(":method", "GET", ":scheme", "https", ":authority", "e.test", ":path", "/", "x-keep", "k"), ""},
		{"te only trailers", mk("GET", "https://e.test/", nil, "TE", "gzip", "TE", "Trailers"),
			hf(":method", "GET", ":scheme", "https", ":authority", "e.test", ":path", "/", "te", "Trailers"), ""},
		{"post with body length", mk("POST", "https://e.test/", strings.NewReader("hello")),
			hf(":method", "POST", ":scheme", "https", ":authority", "e.test", ":path", "/", "content-length", "5"), ""},
		{"post without body gets zero length", mk("POST", "https://e.test/", nil),
			hf(":method", "POST", ":scheme", "https", ":authority", "e.test", ":path", "/", "content-length", "0"), ""},
		{"put without body gets zero length", mk("PUT", "https://e.test/", http.NoBody),
			hf(":method", "PUT", ":scheme", "https", ":authority", "e.test", ":path", "/", "content-length", "0"), ""},
		{"get without body has no length", mk("GET", "https://e.test/", http.NoBody),
			hf(":method", "GET", ":scheme", "https", ":authority", "e.test", ":path", "/"), ""},
		{"unknown length has no length", func() *http.Request {
			r := mk("POST", "https://e.test/", io.NopCloser(strings.NewReader("x")))
			r.ContentLength = -1
			return r
		}(), hf(":method", "POST", ":scheme", "https", ":authority", "e.test", ":path", "/"), ""},
		{"empty method means GET", func() *http.Request {
			r := mk("GET", "https://e.test/", nil)
			r.Method = ""
			return r
		}(), hf(":method", "GET", ":scheme", "https", ":authority", "e.test", ":path", "/"), ""},
		{"extended connect refused", mk("CONNECT", "https://e.test/", nil, ":protocol", "websocket"), nil, "extended CONNECT"},
		{"bad header name", mk("GET", "https://e.test/", nil, "bad name", "v"), nil, "invalid header name"},
		{"colon in header name", mk("GET", "https://e.test/", nil, "a:b", "v"), nil, "invalid header name"},
		{"newline in value", mk("GET", "https://e.test/", nil, "X", "a\nb"), nil, "invalid value"},
		{"nul in value", mk("GET", "https://e.test/", nil, "X", "a\x00b"), nil, "invalid value"},
		{"CR LF in Host (#532)", func() *http.Request {
			r := mk("GET", "https://e.test/", nil)
			r.Host = "e.test\r\nx-injected: 1"
			return r
		}(), nil, "invalid Host"},
		{"method is not a token (#532)", func() *http.Request {
			r := mk("GET", "https://e.test/", nil)
			r.Method = "GET /admin HTTP/1.1\r\nx: y"
			return r
		}(), nil, "invalid method"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := requestFields(tt.req)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("error = %v, want one containing %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("fields\n got %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestPseudoPathValidation(t *testing.T) {
	tests := []struct {
		v, method string
		want      bool
	}{
		{"/", "GET", true},
		{"/a/b?c=d", "POST", true},
		{"*", "OPTIONS", true},
		{"*", "GET", false},
		{"", "GET", false},
		{"a", "GET", false},
		{"http://x/", "GET", false},
		{"/a b", "GET", false},
		{"/a\tb", "GET", false},
		{"/a\x7fb", "GET", false},
		{"/\n", "GET", false},
		{"/é", "GET", true}, // bytes above 0x7f are not control characters
	}
	for _, tt := range tests {
		if got := validPseudoPath(tt.v, tt.method); got != tt.want {
			t.Errorf("validPseudoPath(%q, %s) = %v, want %v", tt.v, tt.method, got, tt.want)
		}
	}
	names := map[string]bool{
		"accept": true, "x-custom_1": true, "a": true, "": false, "Accept": false,
		"a b": false, ":path": false, "a:b": false, "é": false, "a\x7f": false, "a\x00": false,
	}
	for n, want := range names {
		if got := validFieldName(n); got != want {
			t.Errorf("validFieldName(%q) = %v, want %v", n, got, want)
		}
	}
}

func TestHostPortAndOrigin(t *testing.T) {
	tests := []struct {
		host, hostPort, origin string
	}{
		{"example.com", "example.com:443", "https://example.com:443"},
		{"example.com:8443", "example.com:8443", "https://example.com:8443"},
		{"EXAMPLE.com", "EXAMPLE.com:443", "https://example.com:443"},
		{"[::1]", "[::1]:443", "https://[::1]:443"},
		{"[::1]:8443", "[::1]:8443", "https://[::1]:8443"},
		{"::1", "[::1]:443", "https://[::1]:443"},
		{"192.0.2.1", "192.0.2.1:443", "https://192.0.2.1:443"},
	}
	for _, tt := range tests {
		if got := hostPort(tt.host); got != tt.hostPort {
			t.Errorf("hostPort(%q) = %q, want %q", tt.host, got, tt.hostPort)
		}
		if got := Origin(tt.host); got != tt.origin {
			t.Errorf("Origin(%q) = %q, want %q", tt.host, got, tt.origin)
		}
	}
	if got := connKey("name", "1.2.3.4:443"); got != "name|1.2.3.4:443" {
		t.Errorf("connKey = %q", got)
	}
}

func TestDialError(t *testing.T) {
	cause := errors.New("no route")
	var err error = &DialError{cause}
	if got := err.Error(); got != "http3: dial: no route" {
		t.Errorf("Error = %q", got)
	}
	if !errors.Is(err, cause) {
		t.Error("DialError does not unwrap to its cause")
	}
	var de *DialError
	if !errors.As(errors.Join(errors.New("x"), err), &de) || de.Err != cause {
		t.Error("errors.As does not find the DialError")
	}
}

func TestToHeader(t *testing.T) {
	h := toHeader(hf("content-type", "text/plain", "set-cookie", "a=1", "set-cookie", "b=2", "x-multi-word-name", "v"))
	want := http.Header{"Content-Type": {"text/plain"}, "Set-Cookie": {"a=1", "b=2"}, "X-Multi-Word-Name": {"v"}}
	if !reflect.DeepEqual(h, want) {
		t.Errorf("toHeader = %v, want %v", h, want)
	}
	if got := toHeader(nil); len(got) != 0 {
		t.Errorf("toHeader(nil) = %v", got)
	}
}
