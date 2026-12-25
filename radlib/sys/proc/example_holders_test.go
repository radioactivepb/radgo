package proc_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// Before moving a folder, say what is still using it.
func ExampleHolders() {
	holders, complete, err := proc.Holders(context.Background(), "projects/site")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, h := range holders {
		fmt.Printf("%s (PID %d) is using %s\n", h.Name, h.PID, h.Paths[0])
	}
	if !complete {
		fmt.Println("Some of your programs could not be checked.")
	}
}
