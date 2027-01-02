package widget

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestIntlPlain: one widget that makes its formatter with number.New or its
// like puts megabytes of names into every app (see intlplain.go).
func TestIntlPlain(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	full := regexp.MustCompile(`\b(number|datetime|message)\.New\(`)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if at := full.Find(b); at != nil {
			t.Errorf("%s calls %s): use plainNumber, plainDate or plainMessage", f.Name(), at)
		}
	}
}
