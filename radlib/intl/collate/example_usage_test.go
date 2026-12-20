package collate_test

import (
	"fmt"
	"sort"

	"git.radon.win/radon/radlib-go/v2/intl/collate"
)

// With Numeric set, runs of digits compare by value, so "report9" sorts
// before "report10" as file managers show it.
func ExampleCollator_Compare() {
	c, err := collate.New([]string{"en"}, collate.Options{Numeric: collate.Bool(true)})
	if err != nil {
		panic(err)
	}
	files := []string{"report10.txt", "report9.txt", "report1.txt"}
	sort.Slice(files, func(i, j int) bool { return c.Compare(files[i], files[j]) < 0 })
	fmt.Println(files)
	// Output:
	// [report1.txt report9.txt report10.txt]
}
