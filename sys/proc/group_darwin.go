//go:build darwin

package proc

import "syscall"

// waitHead waits until the child pid has exited, without reaping it
// (kqueue EVFILT_PROC, NOTE_EXIT), and reports whether it could. The
// zombie then still holds its PID and process group ID until cmd.Wait
// reaps it.
func waitHead(pid int) bool {
	kq, err := syscall.Kqueue()
	if err != nil {
		return false
	}
	defer syscall.Close(kq)
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, pid, syscall.EVFILT_PROC, syscall.EV_ADD|syscall.EV_ONESHOT|syscall.EV_RECEIPT)
	ev.Fflags = syscall.NOTE_EXIT
	out := make([]syscall.Kevent_t, 1)
	var n int
	for {
		n, err = syscall.Kevent(kq, []syscall.Kevent_t{ev}, out, nil)
		if err != syscall.EINTR {
			break // otherwise register again: EV_ADD is idempotent
		}
	}
	if err != nil || n != 1 || out[0].Flags&syscall.EV_ERROR == 0 {
		return false
	}
	switch syscall.Errno(out[0].Data) {
	case 0: // registered
	case syscall.ESRCH:
		// The child has already exited: it is a zombie, since only
		// cmd.Wait reaps it, and that has not run yet.
		return true
	default:
		return false
	}
	for {
		n, err := syscall.Kevent(kq, nil, out, nil)
		if err == syscall.EINTR {
			continue
		}
		return err == nil && n == 1 && out[0].Filter == syscall.EVFILT_PROC
	}
}
