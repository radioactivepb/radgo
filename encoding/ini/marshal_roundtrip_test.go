package ini

import "testing"

// Invalid UTF-8 cannot be written in any form, so Marshal must refuse it
// even with Quotes, instead of writing a file Parse rejects (#253).
func TestMarshalInvalidUTF8(t *testing.T) {
	type S struct{ A string }
	for _, o := range []Options{{}, {Quotes: true}} {
		if b, err := o.Marshal(S{A: "x\xffy"}); err == nil {
			t.Errorf("Quotes=%v: Marshal wrote %q, want an error", o.Quotes, b)
		}
	}
	// NUL is still written with Quotes, as \0.
	o := Options{Quotes: true}
	b, err := o.Marshal(S{A: "x\x00y"})
	if err != nil {
		t.Fatal(err)
	}
	var back S
	if err := o.Unmarshal(b, &back); err != nil || back.A != "x\x00y" {
		t.Errorf("NUL round trip: %q, %v", back.A, err)
	}
}
