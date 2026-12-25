package atomicfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file that is open (Go does not share it for deleting), and a folder
// with such a file in it, are busy.
func TestRenameNoReplaceBusy(t *testing.T) {
	for _, what := range []string{"file", "folder"} {
		dir := t.TempDir()
		src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
		open := src
		if what == "folder" {
			mkdir(t, src)
			open = filepath.Join(src, "held")
		}
		put(t, open, "data")
		f, err := os.Open(open)
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err = RenameNoReplace(ctx, src, dst)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) ||
			!errors.Is(err, errorAccessDenied) && !errors.Is(err, errorSharingViolation) {
			t.Errorf("%s held: %v", what, err)
		}
		wantOnly(t, dir, "src")

		// Let go while RenameNoReplace is trying.
		closed := make(chan struct{})
		time.AfterFunc(100*time.Millisecond, func() {
			f.Close()
			close(closed)
		})
		if err := noReplace(t, src, dst); err != nil {
			t.Errorf("%s let go: %v", what, err)
		}
		<-closed
		wantOnly(t, dir, "dst")
	}
}
