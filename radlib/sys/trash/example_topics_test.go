package trash_test

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/trash"
)

// Move a file to the trash instead of deleting it, and fall back to a
// real delete where there is no trash.
func ExampleMove_fallback() {
	path := filepath.Join(os.TempDir(), "old-report.txt")
	err := trash.Move(context.Background(), path)
	if errors.Is(err, trash.ErrNoTrash) {
		err = os.Remove(path)
	}
	if err != nil {
		log.Print(err)
	}
}

// Move a whole folder; the user can restore it from the trash.
func ExampleMove_folder() {
	if err := trash.Move(context.Background(), "/path/to/old-project"); err != nil {
		log.Print(err)
	}
}
