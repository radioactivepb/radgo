package datetime_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/datetime"
)

// A range collapses what the two dates share.
func ExampleFormatter_FormatRange() {
	f, _ := datetime.New("en-US", datetime.Options{Year: "numeric", Month: "short", Day: "numeric", TimeZone: "UTC"})
	a := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	b := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	fmt.Printf("%q\n", f.FormatRange(a, b)) // thin spaces around the dash
	// Output: "Dec 8\u2009–\u200912, 2026"
}

func ExampleFormatter_FormatRangeToParts() {
	f, _ := datetime.New("en-US", datetime.Options{Month: "short", Day: "numeric", TimeZone: "UTC"})
	a := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	b := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for _, p := range f.FormatRangeToParts(a, b) {
		fmt.Printf("%s %q %s\n", p.Type, p.Value, p.Source)
	}
	// Output:
	// month "Dec" shared
	// literal " " shared
	// day "8" startRange
	// literal "\u2009–\u2009" shared
	// day "12" endRange
}
