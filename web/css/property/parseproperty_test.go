package property

import (
	"errors"
	"testing"
)

// TestParseProperty: the error-returning form of NewProperty
// (api-review/radlib.md: NewProperty panics on a bad definition).
func TestParseProperty(t *testing.T) {
	p, err := ParseProperty("X-Gap", "<length> | normal", "normal", false)
	if err != nil || p.Name != "x-gap" || p.Syntax() == nil || p.Initial != "normal" {
		t.Fatalf("%+v, %v", p, err)
	}
	if p, err := ParseProperty("x-bad", "<length> |", "0", false); !errors.Is(err, ErrSyntaxDefinition) || p != nil {
		t.Fatalf("bad definition: %v, %v", p, err)
	}
	r := NewRegistry(Standard())
	sh, err := ParseProperty("x-pair", "<length>{2}", "0 0", true, "x-a", "x-b")
	if err != nil || !sh.IsShorthand() || !sh.Inherited {
		t.Fatalf("%+v, %v", sh, err)
	}
	r.Add(sh)
}
