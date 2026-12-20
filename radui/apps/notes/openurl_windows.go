//go:build windows

package main

import "os/exec"

// openURL shows a link in the default browser. The link goes to the
// shell's URL handler as one argument, never through cmd.exe, so nothing
// in it is parsed as a command. Callers pass only http, https and mailto
// links (see webLink).
func openURL(u string) {
	go func() {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Run()
	}()
}
