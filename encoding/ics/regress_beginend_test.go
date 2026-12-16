package ics

import (
	"testing"
)

// A property named BEGIN or END survives Parse, but WriteTo must not write
// it as a component boundary.
func TestRoundTripBeginEndProperty(t *testing.T) {
	in := "BEGIN:VCALENDAR\r\n" +
		"BEGIN:VEVENT\r\n" +
		"SUMMARY:Lunch\r\n" +
		"END;:VEVENT\r\n" +
		"BEGIN;:VEVENT\r\n" +
		"SUMMARY:Injected\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	cals, err := Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	n1 := len(cals[0].Subs("VEVENT"))
	if n1 != 1 {
		t.Fatalf("VEVENTs after Parse: %d, want 1", n1)
	}
	// Writing must refuse rather than emit a component boundary.
	if out, err := cals[0].Bytes(); err == nil {
		t.Errorf("Bytes succeeded; written:\n%s", out)
	}
}

// A hand-built property named BEGIN or END is refused by the encoder.
func TestWriteRejectsBeginEndProperty(t *testing.T) {
	for _, n := range []string{"BEGIN", "end", "End"} {
		c := &Component{Name: "VCALENDAR", Properties: []*Property{{Name: n, Value: "VEVENT"}}}
		if _, err := c.Bytes(); err == nil {
			t.Errorf("%s: no error", n)
		}
	}
}
