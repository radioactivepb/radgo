//go:build linux

package volume

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Paths read on Linux, changed by tests.
var (
	mountinfoPath = "/proc/self/mountinfo"
	labelDir      = "/dev/disk/by-label"
	sysBlockDir   = "/sys/dev/block"
)

// maxLabels bounds the entries read from /dev/disk/by-label.
const maxLabels = 4096

func list() ([]Volume, error) {
	f, err := os.Open(mountinfoPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	es, err := parseMountinfo(f, DefaultMaxTableSize, DefaultMaxMounts)
	if err != nil {
		return nil, err
	}
	var labels map[string]string // device path → label, read on first use
	label := func(source string) string {
		if labels == nil {
			labels = readLabels(labelDir)
		}
		if l, ok := labels[source]; ok {
			return l
		}
		if real, err := filepath.EvalSymlinks(source); err == nil {
			return labels[real]
		}
		return ""
	}
	return volumesFromMountinfo(es, label, removable), nil
}

// readLabels maps device paths (with symbolic links resolved) to the
// labels udev lists in dir.
func readLabels(dir string) map[string]string {
	m := map[string]string{}
	d, err := os.Open(dir)
	if err != nil {
		return m
	}
	defer d.Close()
	names, _ := d.Readdirnames(maxLabels)
	for _, n := range names {
		real, err := filepath.EvalSymlinks(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		m[real] = unescapeUdev(n)
	}
	return m
}

// removable reports whether the block device "major:minor" is on a
// drive the user can take away: one the kernel marks removable, or one
// attached over USB (USB hard disks are not marked removable).
func removable(dev string) bool {
	if dev == "" || strings.ContainsAny(dev, "/.") {
		return false
	}
	p, err := filepath.EvalSymlinks(filepath.Join(sysBlockDir, dev))
	if err != nil {
		return false
	}
	if strings.Contains(p, "/usb") {
		return true
	}
	// A partition's removable flag is its disk's, one folder up.
	if _, err := os.Stat(filepath.Join(p, "partition")); err == nil {
		p = filepath.Dir(p)
	}
	b, err := os.ReadFile(filepath.Join(p, "removable"))
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

func spaceOf(path string) (Space, error) {
	var st syscall.Statfs_t
	if err := statfs(path, &st); err != nil {
		return Space{}, &os.PathError{Op: "statfs", Path: path, Err: err}
	}
	unit := uint64(st.Frsize)
	if st.Frsize <= 0 {
		unit = uint64(st.Bsize)
	}
	return Space{
		Total:     uint64(st.Blocks) * unit,
		Free:      uint64(st.Bfree) * unit,
		Available: uint64(st.Bavail) * unit,
	}, nil
}

func statfs(path string, st *syscall.Statfs_t) error {
	for {
		err := syscall.Statfs(path, st)
		if err != syscall.EINTR {
			return err
		}
	}
}

// changes returns a channel that fires when the mount table changes,
// as the kernel announces with a priority event on mountinfo; if that
// cannot be set up it fires every interval.
func changes(ctx context.Context, interval time.Duration) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	ep, err := newMountPoller(mountinfoPath)
	if err != nil {
		return tick(ctx, interval)
	}
	go ep.run(ch)
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-stopped:
		}
		ep.wake()
		syscall.Close(ep.pw)
	}()
	return ch, func() { close(stopped) }
}

// mountPoller waits for priority events on a mountinfo file, with a
// pipe to wake it when it should stop.
type mountPoller struct {
	fd     int // the mountinfo file
	epfd   int
	pr, pw int
}

func newMountPoller(path string) (*mountPoller, error) {
	// Opened with syscall.Open, not os.Open: os.File would add the
	// descriptor to the runtime's own epoll, whose polls of the file use
	// up the kernel's change notice before this poller sees it.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	p := &mountPoller{fd: fd, epfd: -1, pr: -1, pw: -1}
	fail := func(err error) (*mountPoller, error) {
		p.close()
		if p.pw >= 0 {
			syscall.Close(p.pw)
		}
		return nil, err
	}
	if p.epfd, err = syscall.EpollCreate1(syscall.EPOLL_CLOEXEC); err != nil {
		return fail(err)
	}
	var fds [2]int
	if err := syscall.Pipe2(fds[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK); err != nil {
		return fail(err)
	}
	p.pr, p.pw = fds[0], fds[1]
	ev := syscall.EpollEvent{Events: syscall.EPOLLPRI | syscall.EPOLLERR, Fd: int32(fd)}
	if err := syscall.EpollCtl(p.epfd, syscall.EPOLL_CTL_ADD, fd, &ev); err != nil {
		return fail(err)
	}
	ev = syscall.EpollEvent{Events: syscall.EPOLLIN, Fd: int32(p.pr)}
	if err := syscall.EpollCtl(p.epfd, syscall.EPOLL_CTL_ADD, p.pr, &ev); err != nil {
		return fail(err)
	}
	return p, nil
}

// run waits for events until woken, and then closes everything but the
// pipe's write end, which the goroutine that wakes it closes.
func (p *mountPoller) run(ch chan<- struct{}) {
	defer close(ch)
	defer p.close()
	var evs [2]syscall.EpollEvent
	for {
		n, err := syscall.EpollWait(p.epfd, evs[:], -1)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return
		}
		changed := false
		for _, e := range evs[:n] {
			if int(e.Fd) == p.pr {
				return
			}
			changed = true
		}
		if changed {
			select {
			case ch <- struct{}{}:
			default: // a reading is already due
			}
		}
	}
}

func (p *mountPoller) wake() {
	var b [1]byte
	syscall.Write(p.pw, b[:])
}

func (p *mountPoller) close() {
	if p.epfd >= 0 {
		syscall.Close(p.epfd)
	}
	if p.pr >= 0 {
		syscall.Close(p.pr)
	}
	syscall.Close(p.fd)
}
