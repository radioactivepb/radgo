package idna

import (
	"bufio"
	"compress/gzip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var escRe = regexp.MustCompile(`\\u([0-9A-Fa-f]{4})|\\x\{([0-9A-Fa-f]+)\}`)

func unescape(s string) string {
	s = strings.TrimSpace(s)
	if s == `""` {
		return ""
	}
	return escRe.ReplaceAllStringFunc(s, func(m string) string {
		h := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(m, `\u`), `\x{`), "}")
		v, _ := strconv.ParseUint(h, 16, 32)
		return string(rune(v))
	})
}

func codes(s string) []string {
	s = strings.Trim(strings.TrimSpace(s), "[]")
	var out []string
	for _, c := range strings.Split(s, ",") {
		if c = strings.TrimSpace(c); c != "" && c != "X4_2" {
			out = append(out, c)
		}
	}
	return out
}

func TestConformance(t *testing.T) {
	f, err := os.Open("testdata/IdnaTestV2.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, _ := gzip.NewReader(f)
	sc := bufio.NewScanner(z)
	n, fails := 0, 0
	fail := func(format string, args ...any) {
		fails++
		if fails <= 30 {
			t.Errorf(format, args...)
		}
	}
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		col := strings.Split(line, ";")
		for len(col) < 7 {
			col = append(col, "")
		}
		src := unescape(col[0])
		toU := src
		if strings.TrimSpace(col[1]) != "" {
			toU = unescape(col[1])
		}
		uSt := codes(col[2])
		toAN := toU
		if strings.TrimSpace(col[3]) != "" {
			toAN = unescape(col[3])
		}
		anSt := uSt
		if strings.TrimSpace(col[4]) != "" {
			anSt = codes(col[4])
		}
		toAT := toAN
		if strings.TrimSpace(col[5]) != "" {
			toAT = unescape(col[5])
		}
		atSt := anSt
		if strings.TrimSpace(col[6]) != "" {
			atSt = codes(col[6])
		}
		n++
		nt := *Lookup
		tr := *Lookup
		tr.Transitional = true
		run := func(name string, f func(string) (string, error), want string, wantErr []string) {
			got, err := f(src)
			if (err != nil) != (len(wantErr) > 0) {
				fail("%s(%+q) = %+q, %v; want %+q, errors %v", name, src, got, err, want, wantErr)
				return
			}
			if err == nil && got != want {
				fail("%s(%+q) = %+q; want %+q", name, src, got, want)
			}
		}
		run("ToUnicode", nt.ToUnicode, toU, uSt)
		run("ToASCII", nt.ToASCII, toAN, anSt)
		run("ToASCII/T", tr.ToASCII, toAT, atSt)
	}
	t.Logf("%d lines, %d failures", n, fails)
}

func TestWHATWG(t *testing.T) {
	for in, want := range map[string]string{
		"Bücher.example": "xn--bcher-kva.example",
		"EXAMPLE.com":    "example.com",
		"faß.de":         "xn--fa-hia.de",
		"a_b.com":        "a_b.com",
		"xn--ls8h.la":    "xn--ls8h.la",
	} {
		got, err := WHATWG.ToASCII(in)
		if err != nil || got != want {
			t.Errorf("WHATWG.ToASCII(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if u, err := WHATWG.ToUnicode("xn--bcher-kva.example"); err != nil || u != "bücher.example" {
		t.Errorf("ToUnicode = %q, %v", u, err)
	}
}
