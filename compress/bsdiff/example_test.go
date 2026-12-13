package bsdiff_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/compress/bsdiff"
)

func Example() {
	old := bytes.Repeat([]byte("version 1.0 of a large file\n"), 1000)
	new := bytes.Replace(old, []byte("1.0"), []byte("1.1"), 3)

	patch, err := bsdiff.Diff(old, new)
	if err != nil {
		panic(err)
	}
	got, err := bsdiff.Patch(old, patch)
	if err != nil {
		panic(err)
	}
	fmt.Println(bytes.Equal(got, new), len(patch) < len(new)/20)
	// Output: true true
}
