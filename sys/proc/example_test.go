package proc_test

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/proc"
)

// An IDE's Run and Stop buttons: run the program in its own group, and
// on Stop end it with everything it started.
func ExampleStart() {
	cmd := exec.Command("go", "run", ".")
	g, err := proc.Start(cmd)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer g.Close()

	stop := make(chan struct{}) // closed by the Stop button
	select {
	case <-g.Done():
		fmt.Println("exited:", g.Wait(context.Background()))
	case <-stop:
		// SIGTERM (WM_CLOSE on Windows), two seconds, then force.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := g.Stop(ctx, 2*time.Second); err != nil {
			fmt.Println(err)
		}
	}
}

// A terminal emulator asks, before closing a tab, whether anything still
// runs under its shell, and opens a new tab in the shell's folder.
func ExampleDescendants() {
	shell := 4200 // the shell's PID, from exec.Cmd.Process.Pid
	list := []proc.Process{
		{PID: 4200, PPID: 4100, Name: "bash"},
		{PID: 4310, PPID: 4200, Name: "vim"},
		{PID: 4311, PPID: 4310, Name: "gopls"},
		{PID: 4400, PPID: 4100, Name: "bash"},
	}
	// In a real program: list, _ := proc.List(ctx)
	for _, p := range proc.Descendants(list, shell) {
		fmt.Println(p.PID, p.Name)
	}
	// And for the new tab: dir, err := proc.Cwd(shell)

	// Output:
	// 4310 vim
	// 4311 gopls
}

// A system monitor's table, and its "End process tree" menu item.
func ExampleList() {
	ctx := context.Background()
	list, err := proc.List(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, p := range list {
		fmt.Printf("%6d %-16s %-10s %8v %6d KiB\n", p.PID, p.Name, p.User, p.CPU.Round(time.Second), p.RSS>>10)
	}
	pid := 12345 // the selected row
	if err := proc.EndTree(ctx, pid, 3*time.Second); err != nil {
		fmt.Println(err)
	}
}
