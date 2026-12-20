package terminfo_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/encoding/terminfo"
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
	fmt.Println(e.Names[0], e.Nums[terminfo.NumMaxColors], e.ExtBools["RGB"])
	fmt.Printf("%q\n", e.ExtStrings["Ss"])
	// Output:
	// xterm-radterm 256 true
	// "\x1b[%p1%d q"
}

// A terminal emulator installs its own entry and points its programs at
// it with TERMINFO.
func ExampleInstall() {
	compiled, err := os.ReadFile("testdata/xterm-radterm.compiled")
	if err != nil {
		fmt.Println(err)
		return
	}
	dir, err := os.MkdirTemp("", "terminfo-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	if err := terminfo.Install(dir, "xterm-radterm", compiled); err != nil {
		fmt.Println(err)
		return
	}
	for _, p := range []string{"x/xterm-radterm", "78/xterm-radterm"} {
		_, err := os.Stat(filepath.Join(dir, p))
		fmt.Println(p, err == nil)
	}
	// The child gets TERM=xterm-radterm and TERMINFO=dir.
	// Output:
	// x/xterm-radterm true
	// 78/xterm-radterm true
}
