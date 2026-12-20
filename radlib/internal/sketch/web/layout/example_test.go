package layout_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/web/layout"
)

// Lengths are CSS px stored as Units, 64 per px; arithmetic saturates.
func Example_units() {
	w := layout.Px(10.5)
	fmt.Println(int32(w), w.Float())
	fmt.Println(layout.Px(100).MulDiv(1, 3).Float()) // 33.33px rounded to 1/64
	fmt.Println(layout.Px(2.5).Round().Float())
	fmt.Println(layout.MaxUnit.Add(1) == layout.MaxUnit)
	// Output:
	// 672 10.5
	// 33.328125
	// 3
	// true
}
