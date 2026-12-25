package print

import (
	"context"
	"errors"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

var pdfLetter = pdf.Letter

func TestPageSize(t *testing.T) {
	a4 := pdf.Size{Width: 210 * 72 / 25.4, Height: 297 * 72 / 25.4}
	turned := pdf.Size{Width: a4.Height, Height: a4.Width}
	for _, c := range []struct {
		name string
		w, h float64
		o    Orientation
		want pdf.Size
		ok   bool
	}{
		{"portrait", 210, 297, Portrait, a4, true},
		{"no orientation", 210, 297, "", a4, true},
		{"landscape", 210, 297, Landscape, turned, true},
		{"reverse landscape", 210, 297, ReverseLandscape, turned, true},
		{"empty", 0, 0, "", pdf.Size{}, false},
		{"NaN", math.NaN(), 297, "", pdf.Size{}, false},
		{"Inf", 210, math.Inf(1), "", pdf.Size{}, false},
		{"negative", -210, 297, "", pdf.Size{}, false},
		{"tiny", 1, 297, "", pdf.Size{}, false},
		{"huge", 210, 1e7, "", pdf.Size{}, false},
	} {
		got, ok := (&Setup{Paper: Paper{Width: c.w, Height: c.h}, Orientation: c.o}).PageSize()
		if ok != c.ok || math.Abs(got.Width-c.want.Width) > 1e-9 || math.Abs(got.Height-c.want.Height) > 1e-9 {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
	if _, ok := (*Setup)(nil).PageSize(); ok {
		t.Error("nil Setup has a page size")
	}
}

func TestPrintJobTitle(t *testing.T) {
	s := Strings{}.filled()
	for _, c := range []struct {
		o    Options
		want string
	}{
		{Options{}, "Document"},
		{Options{Strings: Strings{Document: "Dokument"}}, "Dokument"},
		{Options{PDF: &pdfexport.Options{Info: pdf.Info{Title: "Info"}}}, "Info"},
		{Options{Title: "Job", PDF: &pdfexport.Options{Info: pdf.Info{Title: "Info"}}}, "Job"},
	} {
		if got := jobTitle(&c.o, c.o.Strings.filled()); got != c.want {
			t.Errorf("%+v: %q, want %q", c.o, got, c.want)
		}
	}
	if s != english {
		t.Errorf("empty Strings filled to %+v", s)
	}
}

func TestPrintNilArgs(t *testing.T) {
	ctx := context.Background()
	if _, err := Widget(ctx, nil, nil); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("Widget(nil): %v", err)
	}
	if _, err := PDF(ctx, nil, nil); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("PDF(nil): %v", err)
	}
}
