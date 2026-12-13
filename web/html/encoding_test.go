package html

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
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
