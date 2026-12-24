package print

// The platform-neutral half of the page preview in the macOS print
// panel. It builds everywhere so it can be tested on Linux.

import (
	"bytes"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// layouts makes a job's document for the paper of a Setup and keeps the
// last ones, so that a paper is laid out once: for the preview, for the
// job, and when the user goes back to it. One goroutine uses it.
type layouts struct {
	job  job
	kept []layout // the last one used at the end
}

type layout struct {
	paper pdf.Size
	pdf   []byte
}

// Limits on what layouts keeps. The last document stays whatever its
// size.
const (
	maxLayouts     = 4
	maxLayoutBytes = 64 << 20
)

// paper is what the document for s depends on: zero when s names no
// paper, or when every Setup gives the same document.
func (l *layouts) paper(s *Setup) pdf.Size {
	if l.job.fixed {
		return pdf.Size{}
	}
	size, _ := s.PageSize()
	return size
}

// at returns the document for s. The caller must not change it.
func (l *layouts) at(s *Setup) ([]byte, error) {
	paper := l.paper(s)
	for i, k := range l.kept {
		if k.paper == paper {
			l.kept = append(append(l.kept[:i:i], l.kept[i+1:]...), k)
			return k.pdf, nil
		}
	}
	var b bytes.Buffer
	if err := l.job.write(s, &b); err != nil {
		return nil, err
	}
	l.kept = append(l.kept, layout{paper, b.Bytes()})
	total := 0
	for _, k := range l.kept {
		total += len(k.pdf)
	}
	for len(l.kept) > 1 && (len(l.kept) > maxLayouts || total > maxLayoutBytes) {
		total -= len(l.kept[0].pdf)
		l.kept[0] = layout{} // for the garbage collector
		l.kept = l.kept[1:]
	}
	return b.Bytes(), nil
}

// macPageOrient is the orientation, as macPrefs has it, of a page whose
// box is w by h and that is shown turned by rotate degrees. 0 is a square
// page, which names none.
func macPageOrient(w, h float64, rotate int) int {
	if rotate%180 != 0 {
		w, h = h, w
	}
	switch {
	case w > h:
		return 2
	case w < h:
		return 1
	}
	return 0
}
