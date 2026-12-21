//go:build (!unix && !windows) || darwin

package install

import (
	"context"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

func platformRoots(d *dirs.Dirs, id, name string) (*folders, error) {
	return nil, ErrUnsupported
}

func install(ctx context.Context, opt *Options) (*Installation, error) { return nil, ErrUnsupported }

func uninstall(ctx context.Context, d *dirs.Dirs, r *record) error { return ErrUnsupported }

func relaunch(target string, args []string) error { return ErrUnsupported }
