package proc_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// Which programs a process was started from, nearest first: was this
// one started from a terminal?
func ExampleAncestors() {
	list := []proc.Process{
		{PID: 4100, PPID: 1, Name: "terminal"},
		{PID: 4200, PPID: 4100, Name: "bash"},
		{PID: 4310, PPID: 4200, Name: "make"},
	}
	// In a real program: list, _ := proc.List(ctx), and os.Getpid().
	for _, p := range proc.Ancestors(list, 4310) {
		fmt.Println(p.PID, p.Name)
	}

	// Output:
	// 4200 bash
	// 4100 terminal
}

// A tray menu's "Quit" for a helper found earlier: by the time it is
// clicked the helper may have ended and its PID be another program's,
// which End leaves alone.
func ExampleEnd() {
	helper, err := proc.Find(4200) // kept from when the menu was built
	if err != nil {
		fmt.Println(err)
		return
	}
	// ... later, on the click:
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := proc.End(ctx, helper, 3*time.Second); err != nil {
		fmt.Println(err)
	}
}
