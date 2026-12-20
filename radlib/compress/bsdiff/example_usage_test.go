package bsdiff_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/compress/bsdiff"
)

// NewSize reads the size of the new file from a patch without applying
// it, so a caller can check it before allocating memory for the output.
func ExampleNewSize() {
	oldBin := []byte("app v1.0 build 1234")
	newBin := bytes.Replace(oldBin, []byte("v1.0"), []byte("v1.1"), 1)

	patch, err := bsdiff.Diff(oldBin, newBin)
	if err != nil {
		panic(err)
	}
	size, err := bsdiff.NewSize(patch)
	fmt.Println(size == int64(len(newBin)), err)
	// Output: true <nil>
}
