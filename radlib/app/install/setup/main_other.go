//go:build !windows

package setup

import (
	"fmt"
	"os"
)

// Main runs the setup program and exits. It works on Windows only.
//
// Experimental: new in 0.4.
func Main() {
	fmt.Fprintln(os.Stderr, "setup: this setup program is for Windows")
	os.Exit(exitFailed)
}

// MainAllUsers is Main for a setup program for all users. payload is what
// it installs, as app/build packs it, which the program embeds.
//
// Experimental: new in 1.3.
func MainAllUsers(payload string) { Main() }

// MainAllUsersUninstall is the uninstall.exe of a program that
// MainAllUsers installed. id and name are that program's App.ID and
// App.Name.
//
// Experimental: new in 1.3.
func MainAllUsersUninstall(id, name string) { Main() }
