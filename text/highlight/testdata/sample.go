// Package sample is test input for the highlighter.
package sample

import (
	"fmt"
	"strings"
)

/* A block comment
   over two lines. */
type Point struct {
	X, Y float64 `json:"x"`
}

const answer = 42

var names = map[string][]int{"a": {1, 2}, "b": nil}

func (p *Point) String() string {
	s := fmt.Sprintf("(%g, %g)\n", p.X, p.Y)
	r := `raw
string`
	if strings.HasPrefix(s, "(") && answer > 0x2A-1 {
		return s + r + string('x') + "é😀"
	}
	for i := range 10 {
		_ = i * 3.5e-2
	}
	return ""
}

func generic[T comparable](xs []T, x T) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
