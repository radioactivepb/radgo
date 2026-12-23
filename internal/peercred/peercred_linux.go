package peercred

import (
	"fmt"
	"syscall"
)

func uid(rc syscall.RawConn) (uint32, error) {
	var cred *syscall.Ucred
	var serr error
	if err := rc.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, fmt.Errorf("peercred: %w", err)
	}
	if serr != nil {
		return 0, fmt.Errorf("peercred: SO_PEERCRED: %w", serr)
	}
	return cred.Uid, nil
}
