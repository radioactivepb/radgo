//go:build unix && !darwin

package recent

import (
	"context"
	"io/fs"
)

func addDesktop(ctx context.Context, abs string, fi fs.FileInfo, o *Options) error {
	return (&XBEL{}).add(ctx, abs, fi, o)
}

func listDesktop(ctx context.Context) ([]Item, error) {
	return (&XBEL{}).List(ctx)
}
