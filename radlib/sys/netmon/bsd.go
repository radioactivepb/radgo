//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netmon

import (
	"context"
	"os"
	"syscall"
)

func openSource(context.Context) (source, error) { return ifaceSource{}, nil }

// ifaceSource reads the interfaces and watches a routing socket.
type ifaceSource struct{}

func (ifaceSource) status(context.Context) (Status, error) { return ifaceStatus(), nil }

func (ifaceSource) watch(changed func()) (func(), error) {
	fd, err := syscall.Socket(syscall.AF_ROUTE, syscall.SOCK_RAW, syscall.AF_UNSPEC)
	if err != nil {
		return func() {}, nil
	}
	syscall.CloseOnExec(fd)
	syscall.SetNonblock(fd, true)
	return readEvents(os.NewFile(uintptr(fd), "route"), changed), nil
}

func (ifaceSource) close() {}
