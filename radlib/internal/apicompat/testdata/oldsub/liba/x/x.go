// Package x is a library package.
package x

// Rect is a type the ui module uses in its API.
type Rect struct{ W, H int }

// Area returns the area of r.
func Area(r Rect) int { return r.W * r.H }
