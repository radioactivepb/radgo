package darwin_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/platform/darwin"
)

// Make an NSString from a Go string and ask it for its length.
func ExampleString() {
	if err := darwin.Load(); err != nil {
		panic(err)
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)

	s := darwin.String("hello")
	fmt.Println(s.SendUint("length"), s.Text())
}

// Allocate a pixel buffer, write to it with the surface locked, and release it.
func ExampleNewSurface() {
	if err := darwin.Load(); err != nil {
		panic(err)
	}
	s, err := darwin.NewSurface(64, 64)
	if err != nil {
		panic(err)
	}
	defer s.Release()

	pix, err := s.Lock()
	if err != nil {
		panic(err)
	}
	for i := range pix {
		pix[i] = 0xff
	}
	s.Unlock()
}
