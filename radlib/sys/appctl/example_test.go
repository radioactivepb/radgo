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
	old, err := proc.Find(1234) // the old copy of the program; or from proc.List
	if err != nil {
		return
	}
	switch err := appctl.AskQuit(ctx, old); {
	case errors.Is(err, appctl.ErrRefused):
		fmt.Println("close the program first")
	case errors.Is(err, errors.ErrUnsupported):
		// Linux: nothing asks short of the signal that ends it.
		proc.EndTree(ctx, old.PID, 0)
	case err == nil:
		proc.WaitExit(ctx, old.PID)
	}
}

func ExampleBringToFront() {
	// A second start hands over to the first instead.
	first, err := proc.Find(os.Getppid())
	if err == nil {
		err = appctl.BringToFront(context.Background(), first)
	}
	if err != nil {
		fmt.Println(err)
	}
}
