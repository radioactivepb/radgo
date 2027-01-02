package download

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDownloadParseDisposition(t *testing.T) {
	for _, tc := range []struct{ in, typ, name string }{
		// RFC 6266, appendix D and section 5.
		{`Attachment; filename=example.html`, "attachment", "example.html"},
		{`INLINE; FILENAME= "an example.html"`, "inline", "an example.html"},
		{`attachment; filename*= UTF-8''%e2%82%ac%20rates`, "attachment", "€ rates"},
		{`attachment; filename="EURO rates"; filename*=utf-8''%e2%82%ac%20rates`, "attachment", "€ rates"},
		{`attachment; filename*=iso-8859-1'en'%A3%20rates`, "attachment", "£ rates"},
		// Lenient forms browsers accept.
		{`attachment; filename=foo bar.zip`, "attachment", "foo bar.zip"},
		{`attachment; filename="a\"b.txt"`, "attachment", `a"b.txt`},
		{`attachment; filename="first.txt"; filename="second.txt"`, "attachment", "first.txt"},
		{`filename=noType.txt`, "", "noType.txt"},
		{`attachment; filename="unterminated.txt`, "attachment", "unterminated.txt"},
		{`attachment; filename="=?UTF-8?B?w6TDtsO8LnR4dA==?="`, "attachment", "äöü.txt"},
		{"attachment; filename=\"caf\xe9.txt\"", "attachment", "café.txt"},
		{`attachment; filename*=UTF-8''%ZZ; filename=plain.txt`, "attachment", "plain.txt"},
		{`attachment; filename*=UTF-8''%FF; filename=plain.txt`, "attachment", "plain.txt"},
		{`attachment; filename*=koi8-r''abc; filename=plain.txt`, "attachment", "plain.txt"},
		{`attachment; filename*="UTF-8''quoted.txt"`, "attachment", "quoted.txt"},
		{`attachment; size=5; filename=x; ;`, "attachment", "x"},
		{`attachment`, "attachment", ""},
		{``, "", ""},
		{"attachment; filename=" + strings.Repeat("a", MaxDispositionLength), "", ""},
	} {
		typ, name := ParseDisposition(tc.in)
		if typ != tc.typ || name != tc.name {
			t.Errorf("ParseDisposition(%q) = %q, %q; want %q, %q", tc.in, typ, name, tc.typ, tc.name)
		}
	}
}

func TestDownloadSafeName(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	for _, tc := range []struct{ in, want string }{
		{"report.pdf", "report.pdf"},
		{"../../etc/passwd", "_.._etc_passwd"},
		{`C:\Windows\evil.dll`, "C__Windows_evil.dll"},
		{"..", ""},
		{"...", ""},
		{" . ", ""},
		{".bashrc", "bashrc"},
		{"name. ", "name"},
		{"a<b>c:d\"e|f?g*h", "a_b_c_d_e_f_g_h"},
		{"tab\there\x00nul\x7f", "tab_here_nul_"},
		{"invoice\u202Etxt.exe", "invoice_txt.exe"},
		{"bad\xffutf8", "bad_utf8"},
		{"CON", "_CON"},
		{"nul.txt", "_nul.txt"},
		{"com1.tar.gz", "_com1.tar.gz"},
		{"LPT9", "_LPT9"},
		{"console.txt", "console.txt"},
		{"COM10", "COM10"},
		{"", ""},
		{long + ".tar.gz", strings.Repeat("é", 124) + ".tar.gz"},
		{long, strings.Repeat("é", 127)},
	} {
		if got := SafeName(tc.in); got != tc.want {
			t.Errorf("SafeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDownloadNumbered(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"a.txt", 0, "a.txt"},
		{"a.txt", 1, "a (1).txt"},
		{"a.tar.gz", 2, "a (2).tar.gz"},
		{"noext", 3, "noext (3)"},
		{"a." + strings.Repeat("x", 40), 1, "a." + strings.Repeat("x", 40) + " (1)"},
	} {
		if got := numbered(tc.in, tc.n); got != tc.want {
			t.Errorf("numbered(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
	long := SafeName(strings.Repeat("x", 300) + ".bin")
	if got := numbered(long, 999); len(got) > maxNameBytes || !strings.HasSuffix(got, " (999).bin") {
		t.Errorf("numbered long: %d bytes, %q", len(got), got[len(got)-12:])
	}
}

func FuzzDownloadDisposition(f *testing.F) {
	for _, s := range []string{
		`attachment; filename="a.txt"`,
		`attachment; filename*=UTF-8''%e2%82%ac`,
		`inline; filename="=?UTF-8?B?w6Q=?="; filename*=iso-8859-1''%A3`,
		"attachment; filename=\"\\\"..\\\\..\\x00",
		`CON.txt`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, name := ParseDisposition(s)
		safe := SafeName(name)
		for _, in := range []string{safe, SafeName(s)} {
			if len(in) > maxNameBytes || !utf8.ValidString(in) {
				t.Fatalf("SafeName gave %q", in)
			}
			if strings.ContainsAny(in, "/\\\x00<>:\"|?*") || in == "." || in == ".." ||
				strings.HasPrefix(in, ".") || strings.HasSuffix(in, ".") || strings.HasSuffix(in, " ") {
				t.Fatalf("unsafe name %q", in)
			}
			if in != "" && SafeName(in) != in {
				t.Fatalf("SafeName not idempotent: %q -> %q", in, SafeName(in))
			}
			if n := numbered(in, 12); in != "" && (len(n) > maxNameBytes || !utf8.ValidString(n)) {
				t.Fatalf("numbered gave %q", n)
			}
		}
	})
}

func FuzzDownloadMeta(f *testing.F) {
	f.Add([]byte(validator{etag: `"x"`, length: 5, source: sourceOf("https://example.org/f")}.marshal()))
	f.Add([]byte(validator{lastModified: "Fri, 02 Jan 2026 03:04:05 GMT", length: -1, source: sourceOf("https://example.org/f"), query: queryOf("https://example.org/f?a=1")}.marshal()))
	f.Add([]byte("bytes 0-5/10"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, ok := parseMeta(b); ok {
			if w, ok := parseMeta(v.marshal()); !ok || w != v {
				t.Fatalf("round trip of %+v: %+v %v", v, w, ok)
			}
		}
		if first, last, size, ok := parseContentRange(string(b)); ok {
			if size < -1 || (first >= 0 && last < first) || (size >= 0 && last >= size) {
				t.Fatalf("parseContentRange(%q) = %d %d %d", b, first, last, size)
			}
		}
	})
}

// A long name cut just after a no-break space kept it, and the next pass
// took it off (found by FuzzDownloadDisposition).
func TestSafeNameCutAtSpace(t *testing.T) {
	name := strings.Repeat("a", maxNameBytes-6) + "\u00a0bbbbbbbb.txt"
	got := SafeName(name)
	if again := SafeName(got); again != got || !strings.HasSuffix(got, "a.txt") {
		t.Fatalf("%q, then %q", got, again)
	}
}
