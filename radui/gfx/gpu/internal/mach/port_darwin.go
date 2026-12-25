package mach

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

var (
	// ErrEnded is the error of Send when the other process has ended.
	ErrEnded = errors.New("mach: the other process has ended")
	// ErrTime means that nothing came, or could be sent, in time.
	ErrTime = errors.New("mach: it took too long")
	// ErrSandbox means that macOS doesn't let the app open a door, as in
	// Apple's App Sandbox.
	ErrSandbox = errors.New("mach: the app runs in a sandbox")
)

// Values from the headers in mach/.
const (
	rightReceive = 1 // MACH_PORT_RIGHT_RECEIVE
	limitsInfo   = 1 // MACH_PORT_LIMITS_INFO
	longQueue    = 1024

	complexMessage = 1 << 31
	copySend       = 19
	makeSend       = 20

	optionSend        = 1
	optionReceive     = 2
	optionSendTimeout = 0x10
	optionTimeout     = 0x100
	optionAudit       = 3 << 24 // the trailer says which process sent it

	notPrivileged   = 1100 // BOOTSTRAP_NOT_PRIVILEGED
	noDestination   = 0x10000003
	sendTimedOut    = 0x10000004
	receiveTimedOut = 0x10004003

	helloID = 0x72616467
	rightID = helloID + 1
)

// message is a mach_msg_header_t and, in one with a right, what follows it.
type message struct {
	bits, size, remote, local, voucher uint32
	id                                 int32

	descriptors uint32
	name, _     uint32
	kind        uint32 // two bytes of padding, the disposition, the type (0)
	number      [2]uint32

	trailer [17]uint32 // in received ones, right after the message
}

const (
	helloSize = uint32(unsafe.Offsetof(message{}.descriptors))
	rightSize = uint32(unsafe.Offsetof(message{}.trailer))
)

// call calls a function that returns a kern_return_t or a
// mach_msg_return_t.
//
//go:uintptrescapes
func call(name string, args ...uintptr) error {
	fn := objc.Func(name)
	if fn == 0 {
		return errors.New("mach: macOS has no " + name)
	}
	return result(name, uint32(ffi.Call(fn, args...)))
}

func result(name string, r uint32) error {
	switch r {
	case 0:
		return nil
	case notPrivileged:
		return ErrSandbox
	case noDestination:
		return ErrEnded
	case sendTimedOut, receiveTimedOut:
		return ErrTime
	}
	return fmt.Errorf("mach: %s: %#x", name, r)
}

// global returns the value of a mach_port_t variable of the system's.
func global(name string) uintptr {
	p := objc.Func(name)
	if p == 0 {
		return 0
	}
	return uintptr(uint32(ffi.Deref(p)))
}

func self() uintptr { return global("mach_task_self_") }

// Right is the right to send to a port that stands for something. It belongs
// to this process until Drop.
type Right uint32

// Drop gives the right back.
func (r Right) Drop() {
	if r != 0 {
		_ = call("mach_port_deallocate", self(), uintptr(r))
	}
}

// closeReceiver ends a port that this process receives from.
func closeReceiver(port uint32) {
	if port != 0 {
		_ = call("mach_port_mod_refs", self(), uintptr(port), rightReceive, ^uintptr(0)) // -1
	}
}

func (m *message) send(to uint32, size uint32) error {
	m.bits |= copySend
	m.size, m.remote = size, to
	return call("mach_msg", uintptr(unsafe.Pointer(m)), optionSend|optionSendTimeout, uintptr(size), 0, 0, 0, 0) // it never waits
}

func (m *message) receive(from uint32, limit time.Duration) error {
	*m = message{}
	return call("mach_msg", uintptr(unsafe.Pointer(m)), optionReceive|optionTimeout|optionAudit, 0, unsafe.Sizeof(*m), uintptr(from), milliseconds(limit), 0)
}

func milliseconds(d time.Duration) uintptr {
	return uintptr(max(d+time.Millisecond-1, 0) / time.Millisecond)
}

// sender returns the process that sent a message received. The kernel wrote
// it down, so it is true.
func (m *message) sender() int {
	const token, pid = 5, 5 // the audit token's place in the trailer, in words, and the pid's in it
	at := (*[18]uint32)(unsafe.Pointer(m))
	return int(at[m.size/4+token+pid])
}

// right returns what a message received brought along.
func (m *message) right() Right {
	if m.bits&complexMessage != 0 && m.descriptors == 1 {
		return Right(m.name)
	}
	return Right(m.remote)
}

// Door is a name under which the app can be found by the process that it
// starts.
type Door struct {
	name string
	port uint32
}

// Open opens a door. Its name can't be guessed. An error means that this app
// can't have one at all.
func Open() (*Door, error) {
	if err := objc.Load(); err != nil {
		return nil, err
	}
	d := &Door{name: "win.radon.radgo." + rand.Text()}
	name := ffi.CString(d.name)
	if err := call("bootstrap_check_in", global("bootstrap_port"), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&d.port))); err != nil {
		return nil, err
	}
	return d, nil
}

// Name is what the other process passes to [Knock].
func (d *Door) Name() string { return d.name }

// Close takes the name away.
func (d *Door) Close() {
	closeReceiver(d.port)
	d.port = 0
}

// Accept waits until the process pid has knocked, and returns the way to
// it. Others are turned away.
func (d *Door) Accept(pid int, limit time.Duration) (*Port, error) {
	for end := time.Now().Add(limit); ; {
		var m message
		if err := m.receive(d.port, time.Until(end)); err != nil {
			return nil, err
		}
		if m.id == helloID && m.size == helloSize && m.sender() == pid {
			return &Port{to: m.right()}, nil
		}
		m.right().Drop()
	}
}

// Knock tells the app that has opened the door with this name that this
// process is there, and returns what the app will send to.
func Knock(name string) (*Inbox, error) {
	if err := objc.Load(); err != nil {
		return nil, err
	}
	var app uint32
	s := ffi.CString(name)
	if err := call("bootstrap_look_up", global("bootstrap_port"), uintptr(unsafe.Pointer(&s[0])), uintptr(unsafe.Pointer(&app))); err != nil {
		return nil, err
	}
	defer Right(app).Drop()
	b := &Inbox{}
	if err := call("mach_port_allocate", self(), rightReceive, uintptr(unsafe.Pointer(&b.port))); err != nil {
		return nil, err
	}
	// Without this only five messages can wait, and the app with them.
	queue := uint32(longQueue)
	if err := call("mach_port_set_attributes", self(), uintptr(b.port), limitsInfo, uintptr(unsafe.Pointer(&queue)), 1); err != nil {
		b.Close()
		return nil, err
	}
	hello := message{bits: makeSend << 8, local: b.port, id: helloID}
	if err := hello.send(app, helloSize); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

// Port is where the app sends rights to. It is for one goroutine at a time.
type Port struct {
	to   Right
	last uint64
}

// Send gives the other process a right, too: r stays the caller's. The
// number is what the other process asks its Inbox for. Send never waits: if
// a thousand rights lie there already, the error is [ErrTime].
func (p *Port) Send(r Right) (number uint64, err error) {
	if p.to == 0 {
		return 0, ErrEnded
	}
	n := p.last + 1
	m := message{
		bits: complexMessage, id: rightID, descriptors: 1, name: uint32(r), kind: copySend << 16,
		number: [2]uint32{uint32(n), uint32(n >> 32)},
	}
	if err := m.send(uint32(p.to), rightSize); err != nil {
		if errors.Is(err, ErrTime) {
			// The message came back, with rights of its own.
			Right(m.remote).Drop()
			Right(m.name).Drop()
		}
		return 0, err
	}
	p.last = n
	return n, nil
}

// Close gives the port back.
func (p *Port) Close() {
	p.to.Drop()
	p.to = 0
}

// Inbox is where the other process gets the rights from. It is for one
// goroutine at a time.
type Inbox struct {
	port uint32
	last uint64
}

// Take returns the right with the number, and drops those with a lower one.
// The caller drops it when it isn't needed any more.
func (b *Inbox) Take(number uint64, limit time.Duration) (Right, error) {
	for end := time.Now().Add(limit); b.last < number; {
		var m message
		if err := m.receive(b.port, time.Until(end)); err != nil {
			return 0, err
		}
		r := m.right()
		if m.id != rightID || m.size != rightSize || m.descriptors != 1 {
			r.Drop()
			continue
		}
		b.last = uint64(m.number[0]) | uint64(m.number[1])<<32
		if b.last == number {
			if r == 0 {
				return 0, errors.New("mach: what the app sent is gone")
			}
			return r, nil
		}
		r.Drop()
	}
	return 0, fmt.Errorf("mach: right %d was taken or dropped before", number)
}

// Close ends the inbox. The app finds out when it sends.
func (b *Inbox) Close() {
	closeReceiver(b.port)
	b.port = 0
}
