package service

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// journalSocket is where journald reads native protocol datagrams.
const journalSocket = "/run/systemd/journal/socket"

func platformLogHandler(name string, o *LogOptions) slog.Handler {
	if !journalWanted() {
		return nil
	}
	if _, err := os.Stat(journalSocket); err != nil {
		return nil
	}
	j := &journalConn{addr: &net.UnixAddr{Name: journalSocket, Net: "unixgram"}}
	return newJournalHandler(name, o.Level, j.send)
}

// journalWanted reports whether the process runs under systemd: stderr is
// the journal stream systemd set up (JOURNAL_STREAM names its device and
// inode), or systemd started it.
func journalWanted() bool {
	if js := os.Getenv("JOURNAL_STREAM"); js != "" {
		var st syscall.Stat_t
		if syscall.Fstat(2, &st) == nil && js == strconv.FormatUint(uint64(st.Dev), 10)+":"+strconv.FormatUint(uint64(st.Ino), 10) {
			return true
		}
	}
	return underSystemd()
}

// journalConn sends entries to journald, one datagram each, and passes
// entries too big for a datagram in a sealed memfd.
type journalConn struct {
	addr *net.UnixAddr
	// memfdOver, when not zero, sends entries longer than it through a
	// memfd without trying a datagram first (tests).
	memfdOver int

	mu   sync.Mutex
	conn *net.UnixConn
}

func (j *journalConn) dial() (*net.UnixConn, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.conn == nil {
		c, err := net.DialUnix("unixgram", nil, j.addr)
		if err != nil {
			return nil, err
		}
		j.conn = c
	}
	return j.conn, nil
}

// drop forgets c after a failed write, so the next entry dials again
// (journald may have restarted).
func (j *journalConn) drop(c *net.UnixConn) {
	j.mu.Lock()
	if j.conn == c {
		j.conn = nil
		c.Close()
	}
	j.mu.Unlock()
}

func (j *journalConn) send(b []byte) error {
	c, err := j.dial()
	if err != nil {
		return fmt.Errorf("service: journald: %w", err)
	}
	if j.memfdOver == 0 || len(b) <= j.memfdOver {
		_, err = c.Write(b)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EMSGSIZE) && !errors.Is(err, syscall.ENOBUFS) {
			j.drop(c)
			return fmt.Errorf("service: journald: %w", err)
		}
	}
	if err := j.sendMemfd(c, b); err != nil {
		return fmt.Errorf("service: journald: %w", err)
	}
	return nil
}

// Seals journald wants on a passed memfd.
const (
	fAddSeals   = 1033 // F_ADD_SEALS
	fSealSeal   = 0x1
	fSealShrink = 0x2
	fSealGrow   = 0x4
	fSealWrite  = 0x8

	mfdNoexecSeal = 0x8 // MFD_NOEXEC_SEAL, Linux 6.3
)

func (j *journalConn) sendMemfd(c *net.UnixConn, b []byte) error {
	// MFD_NOEXEC_SEAL first: kernels with vm.memfd_noexec=2 refuse a
	// memfd that could be made executable. Older kernels do not know the
	// flag and return EINVAL.
	fd, err := memfd.Open("journal-entry", memfd.Cloexec|memfd.AllowSealing|mfdNoexecSeal)
	if errors.Is(err, syscall.EINVAL) {
		fd, err = memfd.Open("journal-entry", memfd.Cloexec|memfd.AllowSealing)
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "journal-entry")
	defer f.Close()
	if _, err := f.Write(b); err != nil {
		return err
	}
	seals := fSealSeal | fSealShrink | fSealGrow | fSealWrite
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fAddSeals, uintptr(seals)); e != 0 {
		return e
	}
	// UnixConn.WriteMsgUnix refuses a connected datagram socket, so the
	// empty datagram carrying the descriptor is sent on the raw socket.
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	rights := syscall.UnixRights(int(f.Fd()))
	var serr error
	err = rc.Write(func(s uintptr) bool {
		serr = syscall.Sendmsg(int(s), nil, rights, nil, 0)
		return serr != syscall.EAGAIN
	})
	if err == nil {
		err = serr
	}
	if err != nil {
		j.drop(c)
	}
	return err
}
