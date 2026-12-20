package rtf

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/docx"
)

var update = flag.Bool("update", false, "rewrite the testdata/*.md goldens")

func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.rtf")
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	for _, f := range files {
		d, err := ReadFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		got := d.Markdown(func(*docx.Image) string { return "image" })
		golden := strings.TrimSuffix(f, ".rtf") + ".md"
		if *update {
			os.WriteFile(golden, []byte(got), 0o644)
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: Markdown differs from %s:\n%s", f, golden, got)
		}
	}
}
