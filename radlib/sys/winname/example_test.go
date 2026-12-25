package winname_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/winname"
)

func ExamplePath() {
	fmt.Println(winname.Path("data/readme.txt"))
	fmt.Println(winname.Path("data/NUL.txt"))
	// Output:
	// <nil>
	// winname: file name "data/NUL.txt": is a Windows device name
}

func ExampleSet() {
	var set winname.Set
	fmt.Println(set.Add("Notes.txt", false))
	fmt.Println(set.Add("notes.txt", false))
	// Output:
	// <nil>
	// winname: file name "notes.txt": "Notes.txt" and "notes.txt" differ only in case
}
