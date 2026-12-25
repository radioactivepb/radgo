package elevate_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"git.radon.win/radon/radgo/radlib/sys/elevate"
)

// spoolDir is a constant: a request never says which folder to clean.
const spoolDir = "/var/spool/pad"

// cleanSpool is the helper's one command. The request carries a bounded
// number; the folder is fixed and opened with os.OpenRoot, so a link in
// it cannot lead the helper somewhere else.
func cleanSpool(ctx context.Context, r *elevate.Request) (any, error) {
	var req struct{ Keep int }
	if err := r.Decode(&req); err != nil {
		return nil, err
	}
	if req.Keep < 0 || req.Keep > 1000 {
		return nil, errors.New("keep must be 0 to 1000")
	}
	root, err := os.OpenRoot(spoolDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, err := fs.Glob(root.FS(), "job-*")
	if err != nil {
		return nil, err
	}
	removed := 0
	for i := 0; i < len(files)-req.Keep; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err // the caller went away
		}
		if err := root.Remove(files[i]); err != nil {
			return nil, err
		}
		removed++
		r.Progress(int64(i+1), int64(len(files)-req.Keep))
	}
	return removed, nil
}

// One program is both the app and its helper. The helper comes first in
// main, before flags, settings and logging.
func Example() {
	if elevate.IsHelper(os.Args) {
		err := elevate.Serve(context.Background(), &elevate.Server{
			Commands: map[string]elevate.Handler{"clean-spool": cleanSpool},
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	ctx := context.Background()
	h, err := elevate.Start(ctx, nil) // the system asks the user
	switch {
	case errors.Is(err, elevate.ErrCancelled):
		return // the user said no: not an error to show
	case errors.Is(err, elevate.ErrDenied):
		// Also a prompt that was cancelled, on KDE Plasma.
		fmt.Println("nothing was done:", err)
		return
	case errors.Is(err, elevate.ErrInsecurePath):
		fmt.Println("install the program for all users first:", err)
		return
	case err != nil:
		fmt.Println(err)
		return
	}
	defer h.Close()
	var removed int
	err = h.Call(ctx, "clean-spool", struct{ Keep int }{10}, &removed, func(done, total int64) {
		fmt.Printf("%d of %d\n", done, total)
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("removed", removed)
}

// A helper that takes arguments says which ones it accepts. Without
// CheckArgs it refuses all of them.
func ExampleServer() {
	s := &elevate.Server{
		Commands: map[string]elevate.Handler{"clean-spool": cleanSpool},
		CheckArgs: func(args []string) error {
			if len(args) != 1 {
				return errors.New("one argument: the log level")
			}
			if n, err := strconv.Atoi(args[0]); err != nil || n < 0 || n > 3 {
				return errors.New("the log level is 0 to 3")
			}
			return nil
		},
	}
	if err := elevate.Serve(context.Background(), s); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
