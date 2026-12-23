//go:build !linux && !darwin && !windows

package service

import "context"

func install(ctx context.Context, c *Config) error                  { return ErrUnsupported }
func uninstall(ctx context.Context, scope Scope, name string) error { return ErrUnsupported }
func start(ctx context.Context, scope Scope, name string) error     { return ErrUnsupported }
func stop(ctx context.Context, scope Scope, name string) error      { return ErrUnsupported }
func reload(ctx context.Context, scope Scope, name string) error    { return ErrUnsupported }
func query(ctx context.Context, scope Scope, name string) (Info, error) {
	return Info{}, ErrUnsupported
}
