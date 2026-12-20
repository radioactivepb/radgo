//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package netmon

import "context"

func openSource(context.Context) (source, error) { return pollSource{}, nil }

// pollSource reads the interfaces; the monitor polls it.
type pollSource struct{}

func (pollSource) status(context.Context) (Status, error) { return ifaceStatus(), nil }
func (pollSource) watch(func()) (func(), error)           { return func() {}, nil }
func (pollSource) close()                                 {}
