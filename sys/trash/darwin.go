//go:build darwin

package trash

import (
	"context"
	"fmt"
	"os"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/objc"
)

// nsFeatureUnsupportedError is the NSCocoaErrorDomain code
// trashItemAtURL gives for a volume without a Trash.
const nsFeatureUnsupportedError = 3328

func move(ctx context.Context, abs string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	// objc.String would turn invalid UTF-8 into U+FFFD and so name a
	// different item; refuse instead.
	if !utf8.ValidString(abs) {
		return fmt.Errorf("trash: %q: path is not valid UTF-8", abs)
	}
	if err := objc.Load(); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	// fileURLWithPath: alone asks the file system whether the path is a
	// folder, following a symbolic link, and a link to a folder would get
	// a trailing slash that names the folder it points to. Say it
	// ourselves from Lstat, so a link is always trashed as the link.
	fi, err := os.Lstat(abs)
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	fm := objc.Class("NSFileManager").Send("defaultManager")
	var nserr objc.ID // receives an autoreleased NSError
	url := objc.Class("NSURL").Send("fileURLWithPath:isDirectory:", objc.String(abs), fi.IsDir())
	ok := fm.SendBool("trashItemAtURL:resultingItemURL:error:",
		url, objc.ID(0), unsafe.Pointer(&nserr))
	if ok {
		return nil
	}
	if nserr == 0 {
		return fmt.Errorf("trash: %s: the Finder could not move it to the Trash", abs)
	}
	msg := nserr.Send("localizedDescription").GoString()
	domain := nserr.Send("domain").GoString()
	if code := int64(nserr.SendUint("code")); domain == "NSCocoaErrorDomain" && code == nsFeatureUnsupportedError {
		return fmt.Errorf("trash: %s: %w (%s)", abs, ErrNoTrash, msg)
	}
	return fmt.Errorf("trash: %s: %s", abs, msg)
}
