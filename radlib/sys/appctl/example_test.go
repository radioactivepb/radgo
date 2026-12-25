package appctl_test

import (
	"context"
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/proc"
)

func ExampleAskQuit() {
	ctx := context.Background()
	pid := 1234 // the old copy of the program, found with proc.List
	switch err := appctl.AskQuit(ctx, pid); {
	case errors.Is(err, appctl.ErrRefused):
		fmt.Println("close the program first")
	case errors.Is(err, errors.ErrUnsupported):
		// Linux: nothing asks short of the signal that ends it.
		proc.EndTree(ctx, pid, 0)
	case err == nil:
		proc.WaitExit(ctx, pid)
	}
}

func ExampleBringToFront() {
	// A second start hands over to the first instead.
	if err := appctl.BringToFront(context.Background(), os.Getppid()); err != nil {
		fmt.Println(err)
	}
}
