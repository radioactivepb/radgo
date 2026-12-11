package message

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// New takes an Options struct, like the other intl packages' New.
func TestNewOptions(t *testing.T) {
	strict, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strict.Format("a {x} b", nil); err == nil {
		t.Error("strict: missing argument accepted")
	}
	lenient, err := New("en", Options{Lenient: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := lenient.Format("a {x} b", nil); got != "a {x} b" || err != nil {
		t.Errorf("lenient: %q, %v", got, err)
	}
}

var testTime = time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC)

func TestUnsupportedStyle(t *testing.T) {
	f, _ := New("en", Options{})
	for _, p := range []string{
		"{n, number, fancy}",
		"{n, number, ::bogus-token}",
		"{n, number, currency}",
		"{d, date, ::QQQQQ}",
		"{d, date, sometimes}",
	} {
		var arg any = 3
		if strings.Contains(p, "date") {
			arg = testTime
		}
		_, err := f.Format(p, Args{"n": arg, "d": arg})
		var fe *FormatError
		if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) || !errors.As(err, &fe) {
			t.Errorf("%s: got %v, want a *FormatError wrapping ErrUnsupported", p, err)
		}
	}
}

func TestCatalogErrorPrefix(t *testing.T) {
	c, err := NewCatalog("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		c.AddJSON("fr", []byte("{")),
		c.AddJSON("fr", []byte(`{"a": 1}`)),
		c.Add("fr", map[string]string{"a": "{x"}),
	} {
		if err == nil || !strings.HasPrefix(err.Error(), "message: ") {
			t.Errorf("got %v, want an error starting with \"message: \"", err)
		}
	}
}

// The per-Formatter caches of number and date formatters stay bounded
// however many distinct styles a long-lived Formatter is given.
func TestFormatterCacheBound(t *testing.T) {
	f, _ := New("en", Options{})
	for i := 0; i < 3*maxCached; i++ {
		p := fmt.Sprintf("{n, number, ::%s}", strings.Repeat("group-off ", i+1))
		if _, err := f.Format(p, Args{"n": 2}); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.nums) > maxCached {
		t.Errorf("number cache holds %d formatters, want at most %d", len(f.nums), maxCached)
	}
}
