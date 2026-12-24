package print

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

// onPaper is a Setup for paper of size, as the macOS panel gives it.
func onPaper(size pdf.Size) *Setup {
	p := macPrefs{orient: 1, paperW: min(size.Width, size.Height), paperH: max(size.Width, size.Height)}
	if size.Width > size.Height {
		p.orient = 2
	}
	return p.setup()
}

// The preview, the job and a paper the user goes back to share one
// layout.
func TestLayoutsOncePerPaper(t *testing.T) {
	var wrote []string
	l := &layouts{job: job{write: func(s *Setup, w io.Writer) error {
		size, _ := s.PageSize()
		wrote = append(wrote, fmt.Sprintf("%.0fx%.0f", size.Width, size.Height))
		_, err := io.WriteString(w, wrote[len(wrote)-1])
		return err
	}}}
	turned := pdf.Size{Width: pdf.A4.Height, Height: pdf.A4.Width}
	for _, size := range []pdf.Size{pdf.A4, pdf.A4, pdf.Letter, pdf.A4, turned, pdf.Letter, turned} {
		got, err := l.at(onPaper(size))
		if want := fmt.Sprintf("%.0fx%.0f", size.Width, size.Height); err != nil || string(got) != want {
			t.Fatalf("at(%s) = %q, %v", want, got, err)
		}
	}
	if got := strings.Join(wrote, " "); got != "595x842 612x792 842x595" {
		t.Errorf("laid out %s", got)
	}
}

// Only the last few documents stay in memory.
func TestLayoutsLimits(t *testing.T) {
	for _, tc := range []struct{ size, papers, kept int }{
		{10, 10, maxLayouts},
		{maxLayoutBytes/2 - 1, 4, 2},
		{maxLayoutBytes + 1, 3, 1},
	} {
		n := 0
		l := &layouts{job: job{write: func(_ *Setup, w io.Writer) error {
			n++
			_, err := w.Write(make([]byte, tc.size))
			return err
		}}}
		last := func(i int) *Setup { return onPaper(pdf.Size{Width: 300 + float64(i), Height: 900}) }
		for i := range tc.papers {
			if _, err := l.at(last(i)); err != nil {
				t.Fatal(err)
			}
		}
		if len(l.kept) != tc.kept {
			t.Errorf("%d papers of %d bytes: %d kept, want %d", tc.papers, tc.size, len(l.kept), tc.kept)
		}
		if l.at(last(tc.papers - 1)); n != tc.papers {
			t.Errorf("%d bytes: the last document was made again", tc.size)
		}
	}
}

// A layout that fails is tried again, for the job as well.
func TestLayoutsError(t *testing.T) {
	fail := errors.New("no room")
	l := &layouts{job: job{write: func(_ *Setup, w io.Writer) error {
		io.WriteString(w, "half")
		return fail
	}}}
	if _, err := l.at(onPaper(pdf.A4)); err != fail {
		t.Fatalf("err %v", err)
	}
	fail = nil
	if b, err := l.at(onPaper(pdf.A4)); err != nil || string(b) != "half" {
		t.Fatalf("%q, %v", b, err)
	}
}

// A document that does not depend on the paper is made once: a reader
// can be read only once.
func TestLayoutsFixed(t *testing.T) {
	l := &layouts{job: pdfJob(strings.NewReader("%PDF-x"))}
	for _, s := range []*Setup{nil, onPaper(pdf.A4), onPaper(pdf.Letter)} {
		if b, err := l.at(s); err != nil || string(b) != "%PDF-x" {
			t.Fatalf("%q, %v", b, err)
		}
	}
	if widgetJob(nil, nil).fixed || widgetJob(nil, &Options{PDF: &pdfexport.Options{Margin: 9}}).fixed {
		t.Error("a widget on the panel's paper is said not to depend on it")
	}
	if !widgetJob(nil, &Options{PDF: &pdfexport.Options{Size: pdf.A5}}).fixed {
		t.Error("a widget with a size of its own is said to depend on the paper")
	}
}

// The same widget can be laid out for one paper after another, and gives
// what a fresh one does.
func TestLayoutsWidgetAgain(t *testing.T) {
	src := "# Trip\n\n" + strings.Repeat("A paragraph of text that is long enough to be broken into lines.\n\n", 80) +
		"| a | b |\n|---|---|\n| 1 | 2 |\n"
	opt := &Options{Title: "Trip", PDF: &pdfexport.Options{PageNumbers: true,
		Info: pdf.Info{Created: time.Unix(1, 0)}}}
	view := widget.NewMarkdownView(src)
	pages := map[pdf.Size]int{}
	for i, size := range []pdf.Size{pdf.A4, pdf.A5, pdf.Letter, pdf.A4} {
		var got, want bytes.Buffer
		if err := widgetJob(view, opt).write(onPaper(size), &got); err != nil {
			t.Fatal(err)
		}
		if err := widgetJob(widget.NewMarkdownView(src), opt).write(onPaper(size), &want); err != nil {
			t.Fatal(err)
		}
		// All but the file's random ID, in the trailer.
		g, _, _ := bytes.Cut(got.Bytes(), []byte("/ID ["))
		w, _, _ := bytes.Cut(want.Bytes(), []byte("/ID ["))
		if len(g) < 1000 || !bytes.Equal(g, w) {
			t.Errorf("layout %d: %d bytes differ from a fresh widget's %d", i, got.Len(), want.Len())
		}
		r, err := pdf.Open(bytes.NewReader(got.Bytes()), int64(got.Len()), nil)
		if err != nil {
			t.Fatal(err)
		}
		pages[size] = r.NumPages()
	}
	if pages[pdf.A5] <= pages[pdf.A4] {
		t.Errorf("%d pages of A5, %d of A4", pages[pdf.A5], pages[pdf.A4])
	}
}

func TestMacPageOrient(t *testing.T) {
	for _, tc := range []struct {
		w, h   float64
		rotate int
		want   int
	}{
		{595, 842, 0, 1}, {842, 595, 0, 2}, {595, 842, 90, 2}, {842, 595, 270, 1},
		{595, 842, 180, 1}, {595, 842, -90, 2}, {500, 500, 90, 0},
	} {
		if got := macPageOrient(tc.w, tc.h, tc.rotate); got != tc.want {
			t.Errorf("%vx%v turned %d: %d, want %d", tc.w, tc.h, tc.rotate, got, tc.want)
		}
	}
}
