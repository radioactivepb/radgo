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

// Parse trims every line, so a blank at the end of the first line of a
// multi-line value must not be written plain (#256).
func TestMarshalMultilineTrailingBlank(t *testing.T) {
	type S struct{ K string }
	for _, o := range []Options{{}, {Quotes: true}} {
		for _, v := range []string{"a \nb", "x\t\ny", "a\nb \nc"} {
			b, err := o.Marshal(S{v})
			if err != nil {
				if o.Quotes {
					t.Errorf("Quotes: %q: %v", v, err)
				}
				continue
			}
			var back S
			if err := o.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			if back.K != v {
				t.Errorf("Quotes=%v: %q written as %q reads back as %q", o.Quotes, v, b, back.K)
			}
		}
	}
}
