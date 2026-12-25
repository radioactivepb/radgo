//go:build darwin

package a11y

import (
	"maps"
	"slices"
)

// Windows returns the windows whose views the adapter sends messages to.
func (a *Adapter) Windows() []uint32 { return slices.Sorted(maps.Keys(a.windows)) }
