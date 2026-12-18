//go:build darwin

package recent

import (
	"context"
	"fmt"
	"io/fs"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/sys/objc"
)

func addDesktop(ctx context.Context, abs string, fi fs.FileInfo, _ *Options) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	// objc.String would turn invalid UTF-8 into U+FFFD and so name a
	// different file; refuse instead.
	if !utf8.ValidString(abs) {
		return fmt.Errorf("recent: %q: path is not valid UTF-8", abs)
	}
	if err := objc.Framework("AppKit"); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	dc := objc.Class("NSDocumentController").Send("sharedDocumentController")
	if dc == 0 {
		return fmt.Errorf("recent: %w: no NSDocumentController", ErrUnsupported)
	}
	url := objc.Class("NSURL").Send("fileURLWithPath:isDirectory:", objc.String(abs), fi.IsDir())
	// AppKit wants noteNewRecentDocumentURL: on the main thread. From
	// any other thread, queue it there without waiting: the call retains
	// dc and url until it runs, which is when the main run loop next
	// turns (never, in a program that does not run one).
	if objc.Class("NSThread").SendBool("isMainThread") {
		dc.Send("noteNewRecentDocumentURL:", url)
	} else {
		dc.Send("performSelectorOnMainThread:withObject:waitUntilDone:",
			objc.Sel("noteNewRecentDocumentURL:"), url, false)
	}
	return nil
}

func listDesktop(context.Context) ([]Item, error) { return nil, ErrUnsupported }
