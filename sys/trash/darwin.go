//go:build darwin

package trash

import (
	"fmt"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/objc"
)

// nsFeatureUnsupportedError is the NSCocoaErrorDomain code
// trashItemAtURL gives for a volume without a Trash.
const nsFeatureUnsupportedError = 3328

func move(abs string) error {
	// objc.String would turn invalid UTF-8 into U+FFFD and so name a
	// different item; refuse instead.
	if !utf8.ValidString(abs) {
		return fmt.Errorf("trash: %q: path is not valid UTF-8", abs)
	}
	if err := objc.Load(); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	fm := objc.Class("NSFileManager").Send("defaultManager")
	var nserr objc.ID // receives an autoreleased NSError
	ok := fm.SendBool("trashItemAtURL:resultingItemURL:error:",
		objc.FileURL(abs), objc.ID(0), unsafe.Pointer(&nserr))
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
