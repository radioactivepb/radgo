package fswatch_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/fswatch"
)

// Op is a set of flags; Has reports whether all the given flags are set.
func ExampleOp_Has() {
	op := fswatch.Create | fswatch.Write
	fmt.Println(op.Has(fswatch.Write), op.Has(fswatch.Remove))
	fmt.Println(op.Has(fswatch.Create | fswatch.Write))
	// Output:
	// true false
	// true
}
