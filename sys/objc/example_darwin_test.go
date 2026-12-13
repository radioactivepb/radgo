package objc_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/objc"
)

// Send Objective-C messages from pure Go.
func Example() {
	if err := objc.Load(); err != nil {
		panic(err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)

	s := objc.String("hello")
	fmt.Println(s.SendUint("length")) // 5
	arr := objc.Class("NSMutableArray").Send("array")
	arr.Send("addObject:", s)
	fmt.Println(arr.Count(), arr.Index(0).GoString()) // 1 hello
}
