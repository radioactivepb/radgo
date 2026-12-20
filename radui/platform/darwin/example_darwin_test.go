package darwin_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/platform/darwin"
)

// Talk to AppKit from pure Go. Apps use package window; this is for
// reaching macOS APIs radui does not wrap.
func Example() {
	if err := darwin.Load(); err != nil {
		panic(err)
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)

	info := darwin.Class("NSProcessInfo").Send("processInfo")
	fmt.Println(info.Send("operatingSystemVersionString").GoString())
}
