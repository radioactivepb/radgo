package duration_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/intl/duration"
)

// A duration in the default (short) style.
func Example() {
	f, _ := duration.New("en", duration.Options{})
	s, _ := f.Format(duration.Duration{Hours: 1, Minutes: 30, Seconds: 5})
	fmt.Println(s)
	// Output: 1 hr, 30 min, 5 sec
}

// The digital style is a clock: 1:02:03.456.
func ExampleOptions_digital() {
	f, _ := duration.New("en", duration.Options{Style: "digital", FractionalDigits: duration.Int(3)})
	s, _ := f.Format(duration.Duration{Hours: 1, Minutes: 2, Seconds: 3, Milliseconds: 456})
	fmt.Println(s)
	// Output: 1:02:03.456
}

// Each unit takes its own style and display options.
func ExampleUnit() {
	f, _ := duration.New("de", duration.Options{
		Style: "long",
		Days:  duration.Unit{Style: "narrow"},
		Hours: duration.Unit{Display: "always"},
	})
	s, _ := f.Format(duration.Duration{Days: 2})
	fmt.Println(s)
	// Output: 2 T, 0 Stunden
}

// FormatToParts labels every piece, for styling or screen readers.
func ExampleFormatter_FormatToParts() {
	f, _ := duration.New("en", duration.Options{Style: "narrow"})
	parts, _ := f.FormatToParts(duration.Duration{Minutes: 3, Seconds: 10})
	for _, p := range parts {
		fmt.Printf("%s %q %q\n", p.Type, p.Value, p.Unit)
	}
	// Output:
	// integer "3" "minute"
	// unit "m" "minute"
	// literal " " ""
	// integer "10" "second"
	// unit "s" "second"
}

// Invalid durations (mixed signs, fractions) are reported as errors.
func ExampleFormatter_Format_invalid() {
	f, _ := duration.New("en", duration.Options{})
	_, err := f.Format(duration.Duration{Hours: 1, Minutes: -1})
	fmt.Println(err)
	// Output: duration: invalid duration: mixed signs
}
