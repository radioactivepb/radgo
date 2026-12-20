package icc_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/icc"
)

func ExampleParse() {
	b, err := os.ReadFile("testdata/sRGB-v4.icc")
	if err != nil {
		panic(err)
	}
	p, err := icc.Parse(b)
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Description, p.IsMatrixShaper())

	// A truncated or non-ICC buffer is rejected with an error.
	_, err = icc.Parse([]byte("not a profile"))
	fmt.Println("rejected:", err != nil)
	// Output:
	// sRGB true
	// rejected: true
}
