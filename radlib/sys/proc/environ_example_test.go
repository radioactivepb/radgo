package proc_test

import (
	"context"
	"fmt"
	"os/exec"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// A tray program shipped as an AppImage opens a web page without handing
// the browser its own APPIMAGE and APPDIR.
func ExampleCleanEnviron() {
	cmd := exec.Command("xdg-open", "https://example.org/")
	cmd.Env = proc.CleanEnviron(cmd.Env)
	if err := proc.StartDetached(context.Background(), cmd, nil); err != nil {
		fmt.Println(err)
	}
}
