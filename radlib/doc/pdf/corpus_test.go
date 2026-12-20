package pdf

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCorpusPages opens every file in $PDF_CORPUS and compares the page
// count with $PDF_CORPUS_REF, a JSON map from file name to the counts
// MuPDF and PDFium report (made by a throwaway script; see PLAN.md).
func TestCorpusPages(t *testing.T) {
	dir, ref := os.Getenv("PDF_CORPUS"), os.Getenv("PDF_CORPUS_REF")
	if dir == "" || ref == "" {
		t.Skip("PDF_CORPUS and PDF_CORPUS_REF not set")
	}
	var want map[string]struct {
		MuPDF  int  `json:"mupdf"`
		PDFium int  `json:"pdfium"`
		Enc    bool `json:"mupdf_enc"`
	}
	b, err := os.ReadFile(ref)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b, &want)
	ok, bad, skipped := 0, 0, 0
	for name, w := range want {
		if w.MuPDF != w.PDFium || w.MuPDF <= 0 {
			skipped++
			continue
		}
		start := time.Now()
		r, err := OpenFile(filepath.Join(dir, name), nil)
		if err != nil {
			if errors.Is(err, ErrPassword) && w.Enc {
				ok++
				continue
			}
			t.Errorf("%s: %v (want %d pages)", name, err, w.MuPDF)
			bad++
			continue
		}
		n := r.NumPages()
		r.Close()
		if el := time.Since(start); el > 2*time.Second {
			t.Logf("%s: slow, %v", name, el)
		}
		if n != w.MuPDF {
			t.Errorf("%s: %d pages, want %d", name, n, w.MuPDF)
			bad++
		} else {
			ok++
		}
	}
	t.Logf("%d agree, %d differ, %d skipped (references disagree)", ok, bad, skipped)
}
