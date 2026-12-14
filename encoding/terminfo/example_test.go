package terminfo_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/encoding/terminfo"
)

func ExampleParse() {
	b, err := os.ReadFile("testdata/xterm-radterm.compiled")
	if err != nil {
		fmt.Println(err)
		return
	}
	e, err := terminfo.Parse(b)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(e.Names[0], e.Nums[terminfo.NumMaxColors])
	fmt.Printf("%q\n", e.ExtStrings["Ss"])
	// Output:
	// xterm-radterm 256
	// "\x1b[%p1%d q"
}
