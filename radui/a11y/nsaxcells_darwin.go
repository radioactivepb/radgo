//go:build darwin

package a11y

import "git.radon.win/radon/radgo/radui/internal/a11ycells"

func init() {
	a11ycells.Want = func(ad any) (cells, more bool) {
		a, ok := ad.(*Adapter)
		ok = ok && a != nil
		return ok, ok
	}
}
