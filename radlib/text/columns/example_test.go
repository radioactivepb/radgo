package columns_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/text/columns"
)

// A table whose last column is wrapped to fit the terminal.
func Example() {
	w := columns.NewWriter(os.Stdout, &columns.Options{MaxWidth: 40})
	fmt.Fprintln(w, "NAME\tCITY\tNOTE")
	fmt.Fprintln(w, "ann\t東京\tprefers a call in the morning")
	fmt.Fprintln(w, "bartholomew\tOslo\tnone")
	if err := w.Flush(); err != nil {
		fmt.Println(err)
	}
	// Output:
	// NAME         CITY  NOTE
	// ann          東京  prefers a call in the
	//                    morning
	// bartholomew  Oslo  none
}

// Numbers read best aligned right, and a row may be coloured as a whole.
func ExampleOptions() {
	w := columns.NewWriter(os.Stdout, &columns.Options{
		AlignRight: []bool{false, true},
		Plain:      true, // the output is not a terminal: no colours
	})
	fmt.Fprintln(w, "\x1b[1mfile\tbytes\x1b[0m")
	fmt.Fprintln(w, "a.txt\t12")
	fmt.Fprintln(w, "b.png\t48213")
	w.Flush()
	// Output:
	// file   bytes
	// a.txt     12
	// b.png  48213
}
