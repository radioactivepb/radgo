package reltime_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/intl/reltime"
)

// New fixes a locale and options like Intl.RelativeTimeFormat. Negative
// values are in the past; Numeric "auto" uses words such as "yesterday"
// where the locale has them.
func Example() {
	always, err := reltime.New("en", reltime.Options{})
	if err != nil {
		panic(err)
	}
	auto, _ := reltime.New("en", reltime.Options{Numeric: "auto"})
	short, _ := reltime.New("en", reltime.Options{Style: "short"})
	de, _ := reltime.New("de", reltime.Options{Numeric: "auto"})
	fr, _ := reltime.New("fr", reltime.Options{})

	for _, c := range []struct {
		f     *reltime.Formatter
		value float64
		unit  string
	}{
		{always, -1, "day"},
		{auto, -1, "day"},
		{auto, 1, "day"},
		{auto, 0, "year"},
		{always, 3, "hours"},
		{always, 1.5, "day"},
		{always, 1234, "minute"},
		{short, -2, "month"},
		{de, -2, "day"},
		{fr, 2, "week"},
	} {
		s, err := c.f.Format(c.value, c.unit)
		if err != nil {
			panic(err)
		}
		fmt.Println(s)
	}
	// Output:
	// 1 day ago
	// yesterday
	// tomorrow
	// this year
	// in 3 hours
	// in 1.5 days
	// in 1,234 minutes
	// 2 mo. ago
	// vorgestern
	// dans 2 semaines
}

// FormatToParts marks the number's parts with the unit they belong to.
func ExampleFormatter_FormatToParts() {
	f, _ := reltime.New("en", reltime.Options{})
	parts, err := f.FormatToParts(1234, "minutes")
	if err != nil {
		panic(err)
	}
	for _, p := range parts {
		if p.Unit == "" {
			fmt.Printf("%-7s %q\n", p.Type, p.Value)
			continue
		}
		fmt.Printf("%-7s %-12q %s\n", p.Type, p.Value, p.Unit)
	}
	// Output:
	// literal "in "
	// integer "1"          minute
	// group   ","          minute
	// integer "234"        minute
	// literal " minutes"
}
