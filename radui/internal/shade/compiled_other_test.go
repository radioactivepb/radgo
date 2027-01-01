//go:build !windows && !(darwin && arm64)

package shade

import "testing"

// compiled gives an output to the system's own compiler, where there is one.
func compiled(t testing.TB, hlsl, metal, src string) {}
