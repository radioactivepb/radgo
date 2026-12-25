package msix_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/msix"
)

func ExampleAppDataRedirected() {
	// A setting written here would be seen only inside the package.
	if redirected, err := msix.AppDataRedirected(); err == nil && redirected {
		fmt.Println("start this program from the Start menu, not from another app")
	}
}

func ExampleFindPackage() {
	p, found, err := msix.FindPackage("Microsoft.WindowsTerminal_8wekyb3d8bbwe")
	switch {
	case err != nil || !found:
		fmt.Println("Windows Terminal is not installed")
	case len(p.Aliases) == 0:
		fmt.Println("it has no alias turned on")
	default:
		fmt.Println("start it with", p.Aliases[0])
	}
}
