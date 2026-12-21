//go:build unix

package x11test

import "syscall"

// parseFDs returns the file descriptors passed in a control message.
func parseFDs(oob []byte) []int {
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil
	}
	var fds []int
	for _, m := range msgs {
		if fs, err := syscall.ParseUnixRights(&m); err == nil {
			fds = append(fds, fs...)
		}
	}
	return fds
}

func closeFD(fd int) { syscall.Close(fd) }
