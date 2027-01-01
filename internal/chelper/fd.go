//go:build linux && (amd64 || arm64)

package chelper

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const maxFDs = 64

// FD is a file descriptor on its way from the helper to the app.
type FD struct {
	fd   int
	err  error
	word *int32
	sent Result
}

// These are C's, cmsg with one descriptor.
type (
	cmsg struct {
		length      uint64
		level, kind int32
		fd, _       int32
	}
	iovec  struct{ base, length uint64 }
	msghdr struct {
		name             uint64
		nameLen, _       uint32
		iov, iovLen      uint64
		control, ctrlLen uint64
		flags, _         int32
	}
)

// SendFD adds the calls that pass the descriptor in the C int at p on to
// the app and close it in the helper. The 8 bytes at p must be in the
// batch's memory. Use Check on the call that fills the int, or set it to
// -1 before: zero is a descriptor too.
func (b *Batch) SendFD(p Ptr) *FD {
	if len(b.fds) == maxFDs { // the app takes them after the batch, so they must fit into the socket
		b.fail(errors.New("chelper: too many descriptors in one batch"))
		return &FD{fd: -1, err: b.err}
	}
	c := &b.p.libc
	cp, cm := New[cmsg](b)
	*cm = cmsg{length: 20, level: syscall.SOL_SOCKET, kind: syscall.SCM_RIGHTS}
	ip, iv := New[iovec](b)
	*iv = iovec{uint64(b.String("d")), 1}
	mp, m := New[msghdr](b)
	*m = msghdr{iov: uint64(ip), iovLen: 1, control: uint64(cp), ctrlLen: uint64(unsafe.Sizeof(cmsg{}))}
	b.Call(c.memcpy, uint64(cp)+uint64(unsafe.Offsetof(cm.fd)), uint64(p), 4)
	const noSignal = 0x4000
	f := &FD{fd: -1, err: errors.New("chelper: the batch hasn't run"), word: &cm.fd}
	f.sent = b.Call(c.sendmsg, 4, uint64(mp), noSignal)
	b.Call(c.close, 0).Load(0, p)
	b.fds = append(b.fds, f)
	return f
}

// Take returns the descriptor after Run and leaves it to the caller to
// close. It is -1 without an error if the C int was -1.
func (f *FD) Take() (int, error) {
	fd, err := f.fd, f.err
	f.fd, f.err = -1, errors.New("chelper: the descriptor was taken")
	return fd, err
}

func (f *FD) discard() {
	if f.fd >= 0 {
		syscall.Close(f.fd)
	}
	f.fd = -1
}

// receive picks up what the calls of a batch sent, in their order. The
// answer to the batch has come, so everything is here.
func (p *Process) receive(fds []*FD) {
	for _, f := range fds {
		if f.sent.v == nil {
			continue // from an earlier run
		}
		switch n := int64(f.sent.Uint64()); {
		case n == 1:
			f.fd, f.err = receiveFD(p.fdSock)
		case *f.word == -1:
			f.err = nil
		default:
			f.err = errors.New("chelper: the descriptor wasn't sent")
		}
		f.sent.v = nil
	}
}

func receiveFD(sock int) (int, error) {
	var data [1]byte
	oob := make([]byte, 64)
	_, n, flags, _, err := syscall.Recvmsg(sock, data[:], oob, syscall.MSG_CMSG_CLOEXEC|syscall.MSG_DONTWAIT)
	if err != nil {
		return -1, os.NewSyscallError("recvmsg", err)
	}
	var got []int
	if msgs, err := syscall.ParseSocketControlMessage(oob[:n]); err == nil {
		for i := range msgs {
			if r, err := syscall.ParseUnixRights(&msgs[i]); err == nil {
				got = append(got, r...)
			}
		}
	}
	if len(got) != 1 || flags&syscall.MSG_CTRUNC != 0 {
		for _, fd := range got {
			syscall.Close(fd)
		}
		return -1, fmt.Errorf("chelper: %d descriptors came instead of one", len(got))
	}
	return got[0], nil
}

// GiveFD passes a copy of the app's descriptor fd to the helper and returns its
// number there. The helper keeps it until a call takes it over or CloseFD.
func (p *Process) GiveFD(fd int) (uint64, error) {
	p.giving.Lock() // or two could get each other's
	defer p.giving.Unlock()
	b := p.NewBatch()
	defer b.Free()
	cp, cm := New[cmsg](b)
	cm.fd = -1
	dp, _ := New[uint64](b)
	ip, iv := New[iovec](b)
	*iv = iovec{uint64(dp), 1}
	mp, m := New[msghdr](b)
	*m = msghdr{iov: uint64(ip), iovLen: 1, control: uint64(cp), ctrlLen: uint64(unsafe.Sizeof(cmsg{}))}
	const cloexec, dontWait = 0x40000000, 0x40
	r := b.Call(p.libc.recvmsg, 4, uint64(mp), cloexec|dontWait)
	if err := p.sendFD(fd); err != nil {
		return 0, err
	}
	if err := b.Run(); err != nil {
		return 0, err
	}
	if int64(r.Uint64()) != 1 || cm.kind != syscall.SCM_RIGHTS || cm.fd < 0 {
		return 0, errors.New("chelper: the helper didn't get the descriptor")
	}
	return uint64(cm.fd), nil
}

func (p *Process) sendFD(fd int) error {
	p.runMu.Lock() // the socket stays open
	defer p.runMu.Unlock()
	if err := p.Err(); err != nil {
		return err
	}
	const noSignal = 0x4000
	_, err := syscall.SendmsgN(p.fdSock, []byte("d"), syscall.UnixRights(fd), nil, noSignal|syscall.MSG_DONTWAIT)
	return os.NewSyscallError("sendmsg", err)
}

// CloseFD adds the call that closes a descriptor of the helper's.
func (b *Batch) CloseFD(fd uint64) { b.Call(b.p.libc.close, fd) }
