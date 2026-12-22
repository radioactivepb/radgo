package install_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

var app = install.App{
	ID: "org.example.Pad", Name: "Pad", Version: "1.2.0", Publisher: "Example",
	Summary: "Edits text", Categories: []string{"Utility", "TextEditor"},
	Types: assoc.Types{Files: []assoc.FileType{{
		MIME: "application/x-pad", Patterns: []string{"*.pad"}, Description: "Pad note",
	}}},
}

// askUser stands for the program's own dialog.
func askUser(question string) bool { return false }

// The start of main: an uninstall started from Windows' "Installed apps"
// first, then an offer to install a downloaded copy.
func Example() {
	ctx := context.Background()
	if install.IsUninstall(os.Args) {
		err := install.Uninstall(ctx, app.ID, &install.UninstallOptions{
			OnUninstall: func(ctx context.Context) error {
				return nil // remove autostart entries, notify.Unregister, ...
			},
		})
		var left *install.LeftoverError
		if errors.As(err, &left) {
			fmt.Println("left in place:", left.Paths)
		} else if err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}
	inst, err := install.Find(app.ID)
	if err != nil {
		log.Print(err) // a record Uninstall would refuse, or running elevated
		return
	}
	if inst == nil && askUser("Install Pad for this user?") {
		inst, err := install.Install(ctx, &install.Options{App: app, DesktopShortcut: true})
		if errors.Is(err, install.ErrManaged) {
			return // a package manager installed it; leave it alone
		}
		if err != nil {
			log.Fatal(err)
		}
		if err := install.Relaunch(inst); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}
	// From here on, set update.Updater.Target to inst.Target when inst is
	// not nil, so updates replace the installed copy.
}
