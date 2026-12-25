package fetch_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/fetch"
)

func ExampleIsBadPort() {
	for _, port := range []int{80, 443, 6000} {
		fmt.Println(port, fetch.IsBadPort(port))
	}
	// Output:
	// 80 false
	// 443 false
	// 6000 true
}
