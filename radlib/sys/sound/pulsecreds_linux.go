package sound

import (
	"net"
	"os"
	"syscall"
)

// writeWithCreds writes p with the program's user ID attached, which is
// how PulseAudio knows its own user (PipeWire asks the kernel itself).
// Where that is not possible p goes out plain, and the cookie decides.
func writeWithCreds(c net.Conn, p []byte) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return c.Write(p)
	}
	oob := syscall.UnixCredentials(&syscall.Ucred{Pid: int32(os.Getpid()), Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())})
	n, _, err := uc.WriteMsgUnix(p, oob, nil)
	if err != nil && n <= 0 {
		return c.Write(p)
	}
	if err == nil && n < len(p) {
		var m int
		m, err = c.Write(p[n:])
		n += m
	}
	return n, err
}
