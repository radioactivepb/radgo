package plural_test

import (
	"reflect"
	"testing"

	"git.radon.win/radon/radlib-go/v2/intl/plural"
)

// Rules are shared through the package cache, so they expose nothing a
// caller could change: no exported fields, samples through Sample.
func TestRulesReadOnly(t *testing.T) {
	typ := reflect.TypeOf(plural.Rules{})
	for i := 0; i < typ.NumField(); i++ {
		if f := typ.Field(i); f.IsExported() {
			t.Errorf("Rules has exported field %s; shared rules must be read-only", f.Name)
		}
	}
}

func TestSample(t *testing.T) {
	en := plural.Cardinal("en")
	if got := en.Sample(plural.One); got != "@integer 1" {
		t.Errorf("en one: got %q", got)
	}
	if got := en.Sample(plural.Few); got != "" {
		t.Errorf("en few: got %q, want empty", got)
	}
	var zero plural.Rules
	if got := zero.Sample(plural.Other); got != "" {
		t.Errorf("zero Rules: got %q", got)
	}
}
