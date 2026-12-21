//go:build unix && !darwin

package main

import (
	"context"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

func init() {
	pickColor = func(ctx context.Context) (r, g, b float64, err error) {
		p, err := portal.OpenContext(ctx)
		if err != nil {
			return 0, 0, 0, err
		}
		defer p.Close()
		return p.PickColor(ctx, "")
	}
}
