//go:build darwin

package objc_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Build a URL and ask for its parts.
func ExampleURL() {
	if err := objc.Load(); err != nil {
		log.Print(err)
		return
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)

	u := objc.URL("https://example.com/a/b")
	fmt.Println(u.Send("host").GoString(), u.Send("path").GoString())
}

// Load another framework before using its classes.
func ExampleFramework() {
	if err := objc.Load(); err != nil {
		log.Print(err)
		return
	}
	if err := objc.Framework("AppKit"); err != nil {
		log.Print(err)
		return
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	name := objc.Class("NSProcessInfo").Send("processInfo").Send("hostName")
	fmt.Println(name.GoString())
}
