package trash_test

import (
	"context"
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/trash"
)

func ExampleMove() {
	err := trash.Move(context.Background(), "old-report.pdf")
	if errors.Is(err, trash.ErrNoTrash) {
		// The drive has no trash. Ask the user before deleting for good.
		fmt.Println("delete old-report.pdf for good?")
		return
	}
	if err != nil {
		fmt.Println(err)
	}
}
