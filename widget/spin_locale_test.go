package widget

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/intl/locale"
	"git.radon.win/radon/radui-go/v2/window"
)

func TestSpinBoxLocaleFormat(t *testing.T) {
	for _, c := range []struct {
		loc  string
		v    float64
		dec  int
		want string
	}{
		{"en", 1234567.5, 2, "1,234,567.50"},
		{"de", 1234.5, 2, "1.234,50"},
		{"fr", 1234.5, 1, "1 234,5"},
		{"de", -3, 0, "-3"},
		{"ar-EG", 12.5, 1, "١٢٫٥"},
	} {
		sb := NewSpinBox(-1e9, 1e9, c.v, 1, nil)
		sb.Decimals, sb.Locale, sb.LocaleFormat = c.dec, c.loc, true
		sb.SetValue(c.v)
		if got := sb.Field().Text(); got != c.want {
			t.Errorf("%s %v: text %q, want %q", c.loc, c.v, got, c.want)
		}
	}
}

func TestSpinBoxLocaleRoundTrip(t *testing.T) {
	for _, loc := range []string{"en", "de", "fr", "ar", "ar-EG", "he", "hi", "fa", "de-CH", "sv"} {
		for _, v := range []float64{0, 5, -5, 1234.5, -1234567.25, 0.75} {
			sb := NewSpinBox(-1e9, 1e9, 0, 1, nil)
			sb.Decimals, sb.Locale, sb.LocaleFormat = 2, loc, true
			sb.SetValue(v)
			txt := sb.Field().Text()
			got, ok := sb.localeFmt().parse(txt)
			if !ok || got != v {
				t.Errorf("%s: %v -> %q -> %v (ok %v)", loc, v, txt, got, ok)
			}
		}
	}
}

func TestSpinBoxLocaleParse(t *testing.T) {
	for _, c := range []struct {
		loc, in string
		want    float64
		ok      bool
	}{
		{"de", "1.234,5", 1234.5, true},
		{"de", "7.5", 0, false}, // not a group: commit falls back to ASCII
		{"de", "3.14", 0, false},
		{"de", "0.50", 0, false},
		{"de", "1.2345", 0, false},
		{"de", "12.345", 12345, true},
		{"en", "1,23", 0, false},
		{"en-IN", "12,34,567", 1234567, true},
		{"fr", "1 234,5", 1234.5, true}, // plain space for a narrow no-break one
		{"en", "1,234.5", 1234.5, true},
		{"en", "-3", -3, true},
		{"en", "−3", -3, true},
		{"en", "3-", -3, true},
		{"en", "+4", 4, true},
		{"en", ".5", 0.5, true},
		{"en", "1,2", 0, false},
		{"en", "1,,234", 0, false},
		{"en", "abc", 0, false},
		{"en", "", 0, false},
		{"ar-EG", "‏-١٢", -12, true},
		{"ar-EG", "١٢٫٥", 12.5, true},
		{"ar-EG", "12.5", 0, false},
	} {
		sb := NewSpinBox(0, 1, 0, 1, nil)
		sb.Locale, sb.LocaleFormat = c.loc, true
		v, ok := sb.localeFmt().parse(c.in)
		if ok != c.ok || (ok && v != c.want) {
			t.Errorf("%s %q: %v %v, want %v %v", c.loc, c.in, v, ok, c.want, c.ok)
		}
	}
}

func TestSpinBoxLocaleTyping(t *testing.T) {
	sb := NewSpinBox(-1000, 100000, 0, 1, nil)
	sb.Decimals, sb.LocaleFormat = 1, true // the Root's locale
	r, _ := newTestRoot(t, 300, 100, Column(sb, NewButton("other", nil)))
	de, _ := locale.Parse("de")
	r.SetLocale(de)
	r.Frame()
	sb.SetValue(0)
	if sb.Field().Text() != "0,0" {
		t.Fatalf("text %q", sb.Field().Text())
	}
	for _, c := range []struct {
		in   string
		want float64
		text string
	}{
		{"1.234,5", 1234.5, "1.234,5"},
		{"7.5", 7.5, "7,5"},     // plain ASCII
		{"3.14", 3.1, "3,1"},    // not read as 314
		{"-2,25", -2.3, "-2,3"}, // rounds to one decimal
		{"abc", -2.3, "-2,3"},
	} {
		sb.Field().Focus()
		sb.Field().Select(0, len(sb.Field().Text()))
		typeText(r, c.in)
		press(r, window.KeyEnter, 0)
		if sb.Value() != c.want || sb.Field().Text() != c.text {
			t.Errorf("%q: value %v text %q, want %v %q", c.in, sb.Value(), sb.Field().Text(), c.want, c.text)
		}
	}
	press(r, window.KeyUp, 0)
	if sb.Value() != -1.3 || sb.Field().Text() != "-1,3" {
		t.Errorf("step: %v %q", sb.Value(), sb.Field().Text())
	}
	// A new Root locale reformats the text.
	en, _ := locale.Parse("en")
	r.SetLocale(en)
	r.Frame()
	if sb.Field().Text() != "-1.3" {
		t.Errorf("after SetLocale: %q", sb.Field().Text())
	}
}

func TestSpinBoxLocaleOffKeepsASCII(t *testing.T) {
	sb := NewSpinBox(0, 1e6, 1234.5, 1, nil)
	sb.Decimals = 1
	sb.SetValue(1234.5)
	sb.Locale = "de"
	if sb.Field().Text() != "1234.5" {
		t.Errorf("text %q", sb.Field().Text())
	}
}

// A detached SpinBox reads LC_NUMERIC, not LC_TIME.
func TestSpinBoxDetachedUsesLCNumeric(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_TIME", "en_US.UTF-8")
	t.Setenv("LC_NUMERIC", "de_DE.UTF-8")
	sb := NewSpinBox(0, 100000, 0, 1, nil)
	sb.Decimals, sb.LocaleFormat = 1, true
	if f := sb.localeFmt(); f == nil || f.format(1234.5) != "1.234,5" {
		t.Fatalf("detached format = %v, want de notation", f)
	}
}

// Swiss grouping typed with the ASCII apostrophe parses.
func TestSpinBoxSwissApostrophe(t *testing.T) {
	sf := newSpinFmt("de-CH", 0)
	for _, in := range []string{"1’234", "1'234", "1‘234"} {
		if v, ok := sf.parse(in); !ok || v != 1234 {
			t.Errorf("parse(%q) = %v %v, want 1234", in, v, ok)
		}
	}
}
