package dirs_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

func ExampleCompare() {
	top, err := os.MkdirTemp("", "compare")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(top)

	// Neither folder has to exist.
	profiles := filepath.Join(top, "profiles")
	work := filepath.Join(profiles, "work")
	r, err := dirs.Compare(work, profiles)
	fmt.Println(r, err)
	r, err = dirs.Compare(profiles, filepath.Join(top, "other"))
	fmt.Println(r, err)
	// Output:
	// inside <nil>
	// apart <nil>
}
