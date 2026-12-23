package service

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// listenFDsStart is SD_LISTEN_FDS_START: the first passed descriptor.
const listenFDsStart = 3

// maxListenFDs bounds LISTEN_FDS; systemd itself passes far fewer.
const maxListenFDs = 1024

func inheritSockets() ([]Socket, error) {
	pid := os.Getenv("LISTEN_PID")
	fds := os.Getenv("LISTEN_FDS")
	names := os.Getenv("LISTEN_FDNAMES")
	os.Unsetenv("LISTEN_PID")
	os.Unsetenv("LISTEN_FDS")
	os.Unsetenv("LISTEN_FDNAMES")
	return socketsFrom(pid, fds, names, os.Getpid())
}

// socketsFrom turns the LISTEN_* values into Sockets for process pid.
func socketsFrom(pidVar, fdsVar, namesVar string, pid int) ([]Socket, error) {
	if fdsVar == "" || pidVar != strconv.Itoa(pid) {
		return nil, nil // not for this process
	}
	n, err := strconv.Atoi(fdsVar)
	if err != nil || n < 0 || n > maxListenFDs {
		return nil, fmt.Errorf("service: bad LISTEN_FDS %q", fdsVar)
	}
	if n == 0 {
		return nil, nil
	}
	var nameList []string
	if namesVar != "" {
		nameList = strings.Split(namesVar, ":")
	}
	socks := make([]Socket, 0, n)
	for i := 0; i < n; i++ {
		fd := listenFDsStart + i
		if e := setCloexec(fd); e != 0 {
			// The rest must not leak into child processes either.
			for j := fd + 1; j < listenFDsStart+n; j++ {
				setCloexec(j)
			}
			for _, s := range socks {
				s.File.Close()
			}
			return nil, fmt.Errorf("service: LISTEN_FDS descriptor %d: %w", fd, e)
		}
		name := "unknown"
		if i < len(nameList) && nameList[i] != "" {
			name = nameList[i]
		}
		socks = append(socks, Socket{Name: name, File: os.NewFile(uintptr(fd), name)})
	}
	return socks, nil
}

func setCloexec(fd int) syscall.Errno {
	_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, syscall.FD_CLOEXEC)
	return e
}
