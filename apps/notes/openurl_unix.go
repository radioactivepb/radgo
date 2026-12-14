//go:build unix

package main

import (
	"context"
	"os/exec"
	"runtime"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/portal"
)

// openURL shows a link in the desktop's browser: the XDG portal on
// Linux, open(1) on macOS.
func openURL(u string) {
	go func() {
		if runtime.GOOS == "darwin" {
			exec.Command("open", u).Run()
			return
		}
		if p, err := portal.Open(); err == nil {
			defer p.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if p.OpenURI(ctx, "", u, false) == nil {
				return
			}
		}
		exec.Command("xdg-open", u).Run()
	}()
}
