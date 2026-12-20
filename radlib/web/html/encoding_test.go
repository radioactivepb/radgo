package html

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// html5lib-tests encoding/*.dat: the prescan must find the expected
// encoding (Windows-1252 when nothing is declared).
func TestEncodingSniffing(t *testing.T) {
	files, _ := filepath.Glob("testdata/encoding/*.dat")
	n := 0
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, chunk := range strings.Split("\n"+string(b), "\n#data\n")[1:] {
			data, enc, ok := strings.Cut(chunk, "\n#encoding\n")
			if !ok {
				continue
			}
			want := textenc.Lookup(strings.TrimSpace(strings.SplitN(enc, "\n", 2)[0]))
			var o Parser
			_, got := o.DecodeAndParse([]byte(data))
			n++
			if got != want {
				t.Errorf("%s: %q: got %v, want %v", filepath.Base(f), trunc(data), got, want)
			}
		}
	}
	if n < 50 {
		t.Fatalf("only %d cases", n)
	}
	t.Logf("%d cases", n)
}

func trunc(s string) string {
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// TestPrescanCharsetAfterContent is the regression test for #246: a
// charset attribute only counts while charset is still null.
func TestPrescanCharsetAfterContent(t *testing.T) {
	b := []byte(`<meta content="text/html; charset=utf-8" charset="iso-8859-2">`)
	if enc := Prescan(b); enc != nil {
		t.Errorf("Prescan = %s, want nil (need pragma is true, no http-equiv)", enc.Name())
	}
	b = []byte(`<meta http-equiv="content-type" content="text/html; charset=utf-8" charset="iso-8859-2">`)
	if enc := Prescan(b); enc == nil || enc.Name() != "UTF-8" {
		t.Errorf("Prescan = %v, want UTF-8 (content came first)", enc)
	}
	b = []byte(`<meta charset="iso-8859-2" content="text/html; charset=utf-8">`)
	if enc := Prescan(b); enc == nil || enc.Name() != "ISO-8859-2" {
		t.Errorf("Prescan = %v, want ISO-8859-2 (charset came first)", enc)
	}
}
