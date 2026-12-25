package fetch

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The expected values in these tables are written from the Fetch Standard
// (fetch.spec.whatwg.org, sections 2.2.1 Methods, 2.2.2 Headers and Port
// blocking), not copied from headers.go, so a wrong entry in a rule table
// fails here.

func TestCORSSafelistedMethod(t *testing.T) {
	for _, tc := range []struct {
		m    string
		want bool
	}{
		{"GET", true}, {"HEAD", true}, {"POST", true},
		// Byte-case-sensitive: the bindings normalize case before this.
		{"get", false}, {"Post", false},
		{"PUT", false}, {"DELETE", false}, {"OPTIONS", false}, {"PATCH", false},
		{"", false}, {"GET ", false},
	} {
		if got := isCORSSafelistedMethod(tc.m); got != tc.want {
			t.Errorf("isCORSSafelistedMethod(%q) = %v, want %v", tc.m, got, tc.want)
		}
	}
}

func TestForbiddenMethod(t *testing.T) {
	for _, tc := range []struct {
		m    string
		want bool
	}{
		{"CONNECT", true}, {"TRACE", true}, {"TRACK", true},
		// Byte-case-insensitive.
		{"connect", true}, {"Trace", true}, {"tRaCk", true},
		{"GET", false}, {"POST", false}, {"OPTIONS", false}, {"", false},
		{"CONNECTX", false}, {" TRACE", false},
	} {
		if got := isForbiddenMethod(tc.m); got != tc.want {
			t.Errorf("isForbiddenMethod(%q) = %v, want %v", tc.m, got, tc.want)
		}
	}
}

func TestIsToken(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want bool
	}{
		{"GET", true}, {"X-Custom-Header", true}, {"a1!#$%&'*+-.^_`|~", true},
		{"", false}, {"a b", false}, {"a,b", false}, {"a:b", false},
		{"a\"b", false}, {"(a)", false}, {"a/b", false}, {"a\tb", false},
		{"caf\xc3\xa9", false}, {"a\x7f", false},
	} {
		if got := isToken(tc.s); got != tc.want {
			t.Errorf("isToken(%q) = %v, want %v", tc.s, got, tc.want)
		}
	}
}

// specForbiddenRequestHeaders is the Fetch Standard's list of forbidden
// request-header names (before the proxy-/sec- prefixes and the method
// override rule).
var specForbiddenRequestHeaders = []string{
	"Accept-Charset", "Accept-Encoding", "Access-Control-Request-Headers",
	"Access-Control-Request-Method", "Connection", "Content-Length",
	"Cookie", "Cookie2", "Date", "DNT", "Expect", "Host", "Keep-Alive",
	"Origin", "Referer", "Set-Cookie", "TE", "Trailer",
	"Transfer-Encoding", "Upgrade", "Via",
}

func TestForbiddenRequestHeaderTable(t *testing.T) {
	// The map must hold exactly the spec's names, lowercased.
	want := map[string]bool{}
	for _, n := range specForbiddenRequestHeaders {
		want[strings.ToLower(n)] = true
	}
	if !reflect.DeepEqual(forbiddenRequestHeaders, want) {
		for n := range want {
			if !forbiddenRequestHeaders[n] {
				t.Errorf("forbiddenRequestHeaders lacks %q", n)
			}
		}
		for n := range forbiddenRequestHeaders {
			if !want[n] {
				t.Errorf("forbiddenRequestHeaders has extra %q", n)
			}
		}
	}
	// Every name is matched case-insensitively.
	for _, n := range specForbiddenRequestHeaders {
		for _, v := range []string{n, strings.ToLower(n), strings.ToUpper(n)} {
			if !isForbiddenRequestHeader(v, "x") {
				t.Errorf("isForbiddenRequestHeader(%q) = false, want true", v)
			}
		}
	}
}

func TestForbiddenRequestHeader(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		// Prefixes.
		{"Proxy-Authorization", "x", true},
		{"proxy-", "", true},
		{"PROXY-Foo", "x", true},
		{"Sec-Fetch-Mode", "cors", true},
		{"sec-websocket-key", "x", true},
		{"Sec-", "", true},
		{"Proxy", "x", false},
		{"Secret", "x", false},
		{"X-Sec-Foo", "x", false},
		// Method override headers: forbidden only when a listed method is
		// forbidden.
		{"X-HTTP-Method", "TRACE", true},
		{"X-HTTP-Method-Override", "connect", true},
		{"X-Method-Override", "GET, TRACK", true},
		{"x-method-override", " track ", true},
		{"X-Method-Override", `"TRACE"`, true},
		{"X-HTTP-Method", "GET", false},
		{"X-HTTP-Method-Override", "PUT, DELETE", false},
		{"X-Method-Override", "", false},
		{"X-Other-Override", "TRACE", false},
		// Ordinary headers.
		{"Accept", "*/*", false},
		{"Content-Type", "text/plain", false},
		{"Authorization", "Basic x", false},
		{"User-Agent", "x", false},
		{"Cookie3", "x", false},
	} {
		if got := isForbiddenRequestHeader(tc.name, tc.value); got != tc.want {
			t.Errorf("isForbiddenRequestHeader(%q, %q) = %v, want %v", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestForbiddenResponseHeaderName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Set-Cookie", true}, {"set-cookie", true}, {"SET-COOKIE2", true}, {"Set-Cookie2", true},
		{"Cookie", false}, {"Set-Cookie3", false}, {"Set-Cookies", false}, {"", false},
	} {
		if got := isForbiddenResponseHeaderName(tc.name); got != tc.want {
			t.Errorf("isForbiddenResponseHeaderName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRequestBodyHeaderTable(t *testing.T) {
	want := []string{"Content-Encoding", "Content-Language", "Content-Location", "Content-Type"}
	if !reflect.DeepEqual(requestBodyHeaders, want) {
		t.Errorf("requestBodyHeaders = %q, want %q", requestBodyHeaders, want)
	}
}

func TestCORSUnsafeRequestHeaderByte(t *testing.T) {
	unsafe := map[byte]bool{
		'"': true, '(': true, ')': true, ':': true, '<': true, '>': true, '?': true,
		'@': true, '[': true, '\\': true, ']': true, '{': true, '}': true, 0x7F: true,
	}
	for c := 0; c < 0x20; c++ {
		if c != 0x09 {
			unsafe[byte(c)] = true
		}
	}
	for c := 0; c < 256; c++ {
		if got := isCORSUnsafeRequestHeaderByte(byte(c)); got != unsafe[byte(c)] {
			t.Errorf("isCORSUnsafeRequestHeaderByte(%#x) = %v, want %v", c, got, unsafe[byte(c)])
		}
	}
}

func TestCORSSafelistedRequestHeader(t *testing.T) {
	long := strings.Repeat("a", 129)
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		// accept: any value without a CORS-unsafe byte.
		{"Accept", "*/*", true},
		{"accept", "text/html, application/json;q=0.9", true},
		{"Accept", "caf\xc3\xa9", true},
		{"Accept", "\t", true},
		{"Accept", "text/html\x01", false},
		{"Accept", "a(b)", false},
		{"Accept", "a@b", false},
		{"Accept", strings.Repeat("a", 128), true},
		{"Accept", long, false},
		// accept-language and content-language: 0-9 A-Z a-z space * , - . ; =.
		{"Accept-Language", "en-US,en;q=0.9", true},
		{"Content-Language", "de-DE, *", true},
		{"accept-language", "", true},
		{"Accept-Language", "en_US", false},
		{"Content-Language", "en\t", false},
		{"Accept-Language", "fr:CA", false},
		{"Content-Language", "caf\xc3\xa9", false},
		{"Content-Language", long, false},
		// content-type: essence is one of three, no CORS-unsafe byte.
		{"Content-Type", "text/plain", true},
		{"Content-Type", "TEXT/PLAIN; charset=utf-8", true},
		{"Content-Type", "application/x-www-form-urlencoded", true},
		{"content-type", "multipart/form-data; boundary=x", true},
		{"Content-Type", "application/json", false},
		{"Content-Type", "text/html", false},
		{"Content-Type", "text/plain; charset=\"utf-8\"", false}, // '"' is unsafe
		{"Content-Type", "text/plain; x={}", false},
		{"Content-Type", "text", false},
		{"Content-Type", "", false},
		// range: a single range with a start, no whitespace.
		{"Range", "bytes=0-", true},
		{"Range", "bytes=10-20", true},
		{"Range", "bytes=-5", false}, // suffix range: first is null
		{"Range", "bytes= 0-", false},
		{"Range", "bytes=0-1,3-4", false},
		{"Range", "bytes=5-1", false},
		{"Range", "Bytes=0-", false},
		{"Range", "items=0-", false},
		// Anything else is not safelisted.
		{"X-Custom", "x", false},
		{"Content-Encoding", "gzip", false},
		{"Authorization", "x", false},
		{"DPR", "2", false},
	} {
		if got := isCORSSafelistedRequestHeader(tc.name, tc.value); got != tc.want {
			t.Errorf("isCORSSafelistedRequestHeader(%q, %q) = %v, want %v", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestParseSingleRange(t *testing.T) {
	for _, tc := range []struct {
		v          string
		ws         bool
		start, end int64
		ok         bool
	}{
		{"bytes=0-", false, 0, -1, true},
		{"bytes=0-0", false, 0, 0, true},
		{"bytes=10-20", false, 10, 20, true},
		{"bytes=-20", false, -1, 20, true},
		{"bytes=20-10", false, 0, 0, false},
		{"bytes=-", false, 0, 0, false},
		{"bytes=", false, 0, 0, false},
		{"bytes", false, 0, 0, false},
		{"bytes0-1", false, 0, 0, false},
		{"bytes=0", false, 0, 0, false},
		{"bytes=0-1x", false, 0, 0, false},
		{"bytes=a-1", false, 0, 0, false},
		{"BYTES=0-1", false, 0, 0, false},
		{"bytes=99999999999999999999-", false, 0, 0, false},
		{"bytes = 1 - 2", false, 0, 0, false},
		{"bytes = 1 - 2", true, 1, 2, true},
		{"bytes=\t1-\t", true, 1, -1, true},
		{"bytes=1-2 ", true, 0, 0, false}, // no whitespace allowed at the end
	} {
		s, e, ok := parseSingleRange(tc.v, tc.ws)
		if ok != tc.ok || ok && (s != tc.start || e != tc.end) {
			t.Errorf("parseSingleRange(%q, %v) = %d, %d, %v; want %d, %d, %v",
				tc.v, tc.ws, s, e, ok, tc.start, tc.end, tc.ok)
		}
	}
}

func TestCORSUnsafeRequestHeaderNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    http.Header
		want []string
	}{
		{"empty", http.Header{}, nil},
		{"safelisted", http.Header{"Accept": {"*/*"}, "Content-Type": {"text/plain"}}, nil},
		{"unsafe sorted lowercase unique",
			http.Header{"X-B": {"1"}, "X-A": {"1", "2"}, "Content-Type": {"application/json"}, "Accept": {"*/*"}},
			[]string{"content-type", "x-a", "x-b"}},
		{"one bad value makes the name unsafe",
			http.Header{"Accept": {"*/*", "a(b)"}},
			[]string{"accept"}},
		{"safelisted values over 1024 bytes in total",
			http.Header{
				"Accept":           {strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128)},
				"Accept-Language":  {strings.Repeat("a", 128), strings.Repeat("a", 128)},
				"Content-Language": {strings.Repeat("a", 128), strings.Repeat("a", 128), "a"},
			},
			[]string{"accept", "accept-language", "content-language"}},
		{"exactly 1024 bytes stays safe",
			http.Header{
				"Accept":          {strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128)},
				"Accept-Language": {strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128), strings.Repeat("a", 128)},
			},
			nil},
	} {
		got := corsUnsafeRequestHeaderNames(tc.h)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: corsUnsafeRequestHeaderNames = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSplitList(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want []string
	}{
		{"", []string{""}},
		{"a", []string{"a"}},
		{"a,b", []string{"a", "b"}},
		{" a ,\tb\t, c", []string{"a", "b", "c"}},
		{"a,,b", []string{"a", "", "b"}},
		{"a,", []string{"a", ""}},
		{`"a,b",c`, []string{"a,b", "c"}},
		{`"a\"b",c`, []string{`a"b`, "c"}},
		{`x"y,z"w,v`, []string{"xy,zw", "v"}},
		{`"unterminated, still one`, []string{"unterminated, still one"}},
	} {
		if got := splitList(tc.v); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitList(%q) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestParseAllowList(t *testing.T) {
	many := strings.TrimSuffix(strings.Repeat("a,", maxListItems), ",")
	for _, tc := range []struct {
		name   string
		values []string
		want   []string
		ok     bool
	}{
		{"absent", nil, nil, true},
		{"one", []string{"PUT"}, []string{"PUT"}, true},
		{"case kept", []string{"put, X-Custom"}, []string{"put", "X-Custom"}, true},
		{"several lines", []string{"GET, PUT", "DELETE"}, []string{"GET", "PUT", "DELETE"}, true},
		{"empty elements skipped", []string{" , PUT,,\t", ""}, []string{"PUT"}, true},
		{"wildcard", []string{"*"}, []string{"*"}, true},
		{"not a token", []string{"PUT, X Y"}, nil, false},
		{"quoted", []string{`"PUT"`}, nil, false},
		{"slash", []string{"a/b"}, nil, false},
		{"at the cap", []string{many}, nil, true},
		{"over the cap", []string{many + ",b"}, nil, false},
	} {
		got, ok := ParseAllowList(tc.values)
		if ok != tc.ok {
			t.Errorf("%s: ParseAllowList ok = %v, want %v", tc.name, ok, tc.ok)
			continue
		}
		if tc.name == "at the cap" {
			if len(got) != maxListItems {
				t.Errorf("%s: got %d items, want %d", tc.name, len(got), maxListItems)
			}
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: ParseAllowList = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseMaxAge(t *testing.T) {
	for _, tc := range []struct {
		values []string
		want   int64
		ok     bool
	}{
		{nil, 0, false},
		{[]string{"0"}, 0, true},
		{[]string{"600"}, 600, true},
		{[]string{" 86400\t"}, 86400, true},
		{[]string{"2147483647"}, 1<<31 - 1, true},
		{[]string{"2147483648"}, 1<<31 - 1, true},
		{[]string{"99999999999999999999999"}, 1<<31 - 1, true},
		{[]string{""}, 0, false},
		{[]string{"-1"}, 0, false},
		{[]string{"+5"}, 0, false},
		{[]string{"1.5"}, 0, false},
		{[]string{"5, 6"}, 0, false},
		{[]string{"5", "6"}, 0, false},
		{[]string{"0x10"}, 0, false},
	} {
		got, ok := ParseMaxAge(tc.values)
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("ParseMaxAge(%q) = %d, %v; want %d, %v", tc.values, got, ok, tc.want, tc.ok)
		}
	}
}

// specBadPorts is the Fetch Standard's bad port table (Port blocking).
var specBadPorts = []int{
	0, 1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 69, 77,
	79, 87, 95, 101, 102, 103, 104, 109, 110, 111, 113, 115, 117, 119, 123, 135,
	137, 139, 143, 161, 179, 389, 427, 465, 512, 513, 514, 515, 526, 530, 531,
	532, 540, 548, 554, 556, 563, 587, 601, 636, 989, 990, 993, 995, 1719, 1720,
	1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667,
	6668, 6669, 6679, 6697, 10080,
}

func TestIsBadPort(t *testing.T) {
	bad := map[int]bool{}
	for _, p := range specBadPorts {
		bad[p] = true
	}
	for p := -1; p <= 65536; p++ {
		if got := IsBadPort(p); got != bad[p] {
			t.Errorf("IsBadPort(%d) = %v, want %v", p, got, bad[p])
		}
	}
	if len(badPorts) != len(specBadPorts) {
		t.Errorf("badPorts has %d entries, want %d", len(badPorts), len(specBadPorts))
	}
}
