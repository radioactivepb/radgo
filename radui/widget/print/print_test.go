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

func TestPrintPageSize(t *testing.T) {
	a4 := pdf.Size{Width: 210 * 72 / 25.4, Height: 297 * 72 / 25.4}
	for _, c := range []struct {
		name string
		page map[string]any
		want pdf.Size
		ok   bool
	}{
		{"portrait", map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "portrait"}, a4, true},
		{"no orientation", map[string]any{"Width": 210.0, "Height": 297.0}, a4, true},
		{"landscape", map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "landscape"}, pdf.Size{Width: a4.Height, Height: a4.Width}, true},
		{"reverse landscape", map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "reverse_landscape"}, pdf.Size{Width: a4.Height, Height: a4.Width}, true},
		{"empty", map[string]any{}, pdf.Size{}, false},
		{"nil", nil, pdf.Size{}, false},
		{"strings", map[string]any{"Width": "210", "Height": "297"}, pdf.Size{}, false},
		{"NaN", map[string]any{"Width": math.NaN(), "Height": 297.0}, pdf.Size{}, false},
		{"Inf", map[string]any{"Width": 210.0, "Height": math.Inf(1)}, pdf.Size{}, false},
		{"negative", map[string]any{"Width": -210.0, "Height": 297.0}, pdf.Size{}, false},
		{"tiny", map[string]any{"Width": 1.0, "Height": 297.0}, pdf.Size{}, false},
		{"huge", map[string]any{"Width": 210.0, "Height": 1e7}, pdf.Size{}, false},
	} {
		got, ok := (&Setup{PageSetup: c.page}).PageSize()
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
