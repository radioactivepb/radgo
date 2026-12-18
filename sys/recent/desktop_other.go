//go:build !unix && !windows

package recent

import (
	"context"
	"io/fs"
)

func addDesktop(context.Context, string, fs.FileInfo, *Options) error { return ErrUnsupported }

func listDesktop(context.Context) ([]Item, error) { return nil, ErrUnsupported }
