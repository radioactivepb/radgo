//go:build windows

package serial

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetCommState        = kernel32.NewProc("GetCommState")
	procSetCommState        = kernel32.NewProc("SetCommState")
	procSetCommTimeouts     = kernel32.NewProc("SetCommTimeouts")
	procSetupComm           = kernel32.NewProc("SetupComm")
	procEscapeCommFunction  = kernel32.NewProc("EscapeCommFunction")
	procGetCommModemStatus  = kernel32.NewProc("GetCommModemStatus")
	procPurgeComm           = kernel32.NewProc("PurgeComm")
	procSetCommBreak        = kernel32.NewProc("SetCommBreak")
	procClearCommBreak      = kernel32.NewProc("ClearCommBreak")
	procClearCommError      = kernel32.NewProc("ClearCommError")
	procCreateEventW        = kernel32.NewProc("CreateEventW")
	procGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
)

// dcb is the Win32 DCB structure (28 bytes).
type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	wReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   uint8
	Parity     uint8
	StopBits   uint8
	XonChar    int8
	XoffChar   int8
	ErrorChar  int8
	EofChar    int8
	EvtChar    int8
	wReserved1 uint16
}

// DCB flag bits.
const (
	dcbBinary         = 1 << 0
	dcbParity         = 1 << 1
	dcbOutxCtsFlow    = 1 << 2
	dcbOutxDsrFlow    = 1 << 3
	dcbDtrControlMask = 3 << 4
	dcbDtrEnable      = 1 << 4
	dcbDsrSensitivity = 1 << 6
	dcbTXContinueXoff = 1 << 7
	dcbOutX           = 1 << 8
	dcbInX            = 1 << 9
	dcbErrorChar      = 1 << 10
	dcbNull           = 1 << 11
	dcbRtsControlMask = 3 << 12
	dcbRtsEnable      = 1 << 12
	dcbRtsHandshake   = 2 << 12
	dcbRtsToggle      = 3 << 12 // on while there are bytes to send
	dcbAbortOnError   = 1 << 14
)

// comStat is COMSTAT: status bits, then the input and output queue sizes.
type comStat struct {
	Flags    uint32
	CbInQue  uint32
	CbOutQue uint32
}

type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

const (
	maxDWORD = 0xFFFFFFFF

	escSetRTS    = 3
	escClrRTS    = 4
	escSetDTR    = 5
	escClrDTR    = 6
	purgeTxAbort = 0x0001
	purgeRxAbort = 0x0002
	purgeTxClear = 0x0004
	purgeRxClear = 0x0008

	msCTSOn  = 0x0010
	msDSROn  = 0x0020
	msRingOn = 0x0040
	msRLSDOn = 0x0080

	errorIOPending          = syscall.Errno(997)
	errorOperationAborted   = syscall.Errno(995)
	errorBadCommand         = syscall.Errno(22)
	errorGenFailure         = syscall.Errno(31)
	errorDeviceNotConnected = syscall.Errno(1167)
	errorDevNotExist        = syscall.Errno(55)
	errorNoSuchDevice       = syscall.Errno(433)
	errorDeviceRemoved      = syscall.Errno(1617)
	errorIODevice           = syscall.Errno(1117)

	drainPoll  = 5 * time.Millisecond // how often Drain looks at the queue
	drainStall = time.Second          // queue not shrinking this long: ErrDrainStalled
)

type sysPort struct {
	h syscall.Handle

	mu       sync.Mutex
	closed   bool
	purges   uint64     // seqlock count of output purges (odd: one running), guarded by mu
	pmu      sync.Mutex // serialises output purges, so the count's odd/even holds
	ops      sync.WaitGroup
	lmu      sync.Mutex // guards dtr and rts, and keeps their changes in order
	dtr, rts bool       // the lines as Open, SetDTR and SetRTS left them
	tmo      time.Duration
	tmoSet   bool
	rov, wov syscall.Overlapped
	wmu      sync.Mutex // serialises Writes (one overlapped structure)

	// DO NOT REMOVE rbuf and wbuf, though nothing reads them. They exist
	// only so that the buffer given to Read and Write escapes to the
	// heap. Overlapped ReadFile and WriteFile return at once and the
	// driver keeps filling or reading the buffer afterwards. Without these
	// stores, escape analysis reports "b does not escape" for read and
	// write, a caller's stack buffer (var buf [64]byte; p.Read(buf[:]))
	// stays on its goroutine stack, and that stack can be copied (grown,
	// or shrunk by the GC) before GetOverlappedResult: the driver then
	// writes into freed stack memory or sends stale bytes. That is the bug
	// fixed in 21b911f. runtime.KeepAlive after each wait keeps the buffer
	// alive but does not move it to the heap, so it cannot replace these
	// fields. TestEscapeAnchors fails if the stores are removed.
	rbuf, wbuf []byte
}

// call calls a Win32 function that returns a BOOL. Like LazyProc.Call it
// is marked uintptrescapes: arguments converted from pointers keep their
// objects alive, and on the heap, until the call returns. Without it a
// structure on the caller's stack could move between the conversion and
// the system call.
//
//go:uintptrescapes
func call(p *syscall.LazyProc, args ...uintptr) error {
	if err := p.Find(); err != nil {
		return err
	}
	r, _, err := p.Call(args...)
	if r == 0 {
		if err == nil || err == syscall.Errno(0) {
			return syscall.EINVAL
		}
		return err
	}
	return nil
}

func newEvent() (syscall.Handle, error) {
	if err := procCreateEventW.Find(); err != nil {
		return 0, err
	}
	r, _, err := procCreateEventW.Call(0, 1, 0, 0) // manual reset, not signalled
	if r == 0 {
		return 0, err
	}
	return syscall.Handle(r), nil
}

func devicePath(name string) string {
	if strings.HasPrefix(name, `\\`) {
		return name
	}
	return `\\.\` + name
}

func (s *sysPort) open(name string, o Options) error {
	p, err := syscall.UTF16PtrFromString(devicePath(name))
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) {
			return &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
		}
		return &os.PathError{Op: "open", Path: name, Err: err}
	}
	s.h = h
	fail := func(err error) error {
		s.closeHandles()
		return err
	}
	if s.rov.HEvent, err = newEvent(); err != nil {
		return fail(err)
	}
	if s.wov.HEvent, err = newEvent(); err != nil {
		return fail(err)
	}
	_ = call(procSetupComm, uintptr(h), 4096, 4096)
	if err := s.configure(o, true); err != nil {
		return fail(err)
	}
	// Set COMMTIMEOUTS now, so that Writes before the first Read do not
	// run with the timeouts the previous program left on the port.
	if err := s.setTimeout(o.ReadTimeout); err != nil {
		return fail(err)
	}
	_ = call(procPurgeComm, uintptr(h), purgeRxClear|purgeTxClear|purgeRxAbort|purgeTxAbort)
	return nil
}

func (s *sysPort) closeHandles() {
	if s.rov.HEvent != 0 {
		syscall.CloseHandle(s.rov.HEvent)
	}
	if s.wov.HEvent != 0 {
		syscall.CloseHandle(s.wov.HEvent)
	}
	syscall.CloseHandle(s.h)
}

// begin registers an operation on the handle; it fails once Close started.
func (s *sysPort) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return os.ErrClosed
	}
	s.ops.Add(1)
	return nil
}

func (s *sysPort) end() { s.ops.Done() }

func (s *sysPort) configure(o Options, open bool) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	var d dcb
	d.DCBlength = uint32(unsafe.Sizeof(d))
	if err := call(procGetCommState, uintptr(s.h), uintptr(unsafe.Pointer(&d))); err != nil {
		return err
	}
	d.BaudRate = uint32(o.BaudRate)
	// SetCommState fails when XonChar equals XoffChar, which some drivers
	// report; use the standard characters (software flow control is off).
	d.XonChar, d.XoffChar = 0x11, 0x13
	d.ByteSize = uint8(o.DataBits)
	d.Parity = uint8(o.Parity)     // NOPARITY 0, ODD 1, EVEN 2, MARK 3, SPACE 4
	d.StopBits = uint8(o.StopBits) // ONESTOPBIT 0, ONE5STOPBITS 1, TWOSTOPBITS 2
	s.lmu.Lock()
	defer s.lmu.Unlock()
	if open {
		s.dtr, s.rts = o.DTR == LineOn, o.RTS == LineOn
	} else if !o.HardwareFlowControl && d.Flags&dcbRtsControlMask == dcbRtsHandshake {
		s.rts = true // leaving handshake
	}
	d.Flags = lineFlags(d.Flags, o, s.dtr, s.rts)
	if err := call(procSetCommState, uintptr(s.h), uintptr(unsafe.Pointer(&d))); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.Errno(87)) {
			return ErrUnsupported
		}
		return err
	}
	if o.RS485 {
		// Some drivers take the DCB and drop what they do not know.
		if err := call(procGetCommState, uintptr(s.h), uintptr(unsafe.Pointer(&d))); err != nil {
			return err
		}
		if d.Flags&dcbRtsControlMask != dcbRtsToggle {
			return fmt.Errorf("%w: the driver did not take RTS toggling", ErrUnsupported)
		}
	}
	return nil
}

// lineFlags returns the DCB flags f with the settings of o, and with DTR
// and, unless the driver runs it for flow control, RTS as they are to be.
// The DCB of an open port need not follow EscapeCommFunction, so it may
// still have the lines as they were at Open; SetCommState would then undo
// SetDTR and SetRTS.
func lineFlags(f uint32, o Options, dtr, rts bool) uint32 {
	f &^= dcbParity | dcbOutxCtsFlow | dcbOutxDsrFlow | dcbDsrSensitivity |
		dcbOutX | dcbInX | dcbErrorChar | dcbNull | dcbAbortOnError
	f |= dcbBinary | dcbTXContinueXoff
	if o.Parity != None {
		f |= dcbParity
	}
	f &^= dcbDtrControlMask | dcbRtsControlMask
	if dtr {
		f |= dcbDtrEnable
	}
	switch {
	case o.HardwareFlowControl:
		f |= dcbRtsHandshake | dcbOutxCtsFlow
	case o.RS485:
		f |= dcbRtsToggle
	case rts:
		f |= dcbRtsEnable
	}
	return f
}

func (s *sysPort) setTimeout(d time.Duration) error {
	if s.tmoSet && s.tmo == d {
		return nil
	}
	// MAXDWORD interval and multiplier: return at once with what is
	// buffered, else wait up to the constant for the first byte.
	t := commTimeouts{ReadIntervalTimeout: maxDWORD, ReadTotalTimeoutMultiplier: maxDWORD}
	ms := d.Milliseconds()
	switch {
	case d <= 0:
		ms = 500 // read loops; a short wait lets Close be noticed
	case ms < 1:
		ms = 1
	case ms > maxDWORD-1:
		ms = maxDWORD - 1
	}
	t.ReadTotalTimeoutConstant = uint32(ms)
	if err := call(procSetCommTimeouts, uintptr(s.h), uintptr(unsafe.Pointer(&t))); err != nil {
		return err
	}
	s.tmo, s.tmoSet = d, true
	return nil
}

// wait completes an overlapped operation started on ov.
func (s *sysPort) wait(err error, ov *syscall.Overlapped) (uint32, error) {
	if err != nil && err != errorIOPending {
		return 0, s.aborted(err)
	}
	var n uint32
	r, _, e := procGetOverlappedResult.Call(uintptr(s.h), uintptr(unsafe.Pointer(ov)), uintptr(unsafe.Pointer(&n)), 1)
	if r == 0 {
		return n, s.aborted(e)
	}
	return n, nil
}

// deviceGone reports whether code says by itself that the device behind an
// open handle has gone. ERROR_FILE_NOT_FOUND is what older Windows
// versions give for a device that no longer exists.
func deviceGone(code syscall.Errno) bool {
	switch code {
	case errorDeviceNotConnected, errorDevNotExist, errorNoSuchDevice, errorDeviceRemoved, syscall.ERROR_FILE_NOT_FOUND:
		return true
	}
	return false
}

// mayBeGone reports whether code is one that drivers give once the device
// has gone, but that can also mean they refused one request:
// ERROR_GEN_FAILURE, for example, is also what usbser gives when a
// connected device does not take a line setting. ERROR_ACCESS_DENIED does
// not mean missing rights here, since the handle was opened for reading
// and writing; it is what a handle gives whose device is being deleted.
func mayBeGone(code syscall.Errno) bool {
	switch code {
	case errorOperationAborted, errorGenFailure, errorBadCommand, errorIODevice, syscall.ERROR_ACCESS_DENIED:
		return true
	}
	return false
}

// aborted sorts out how a Read, Write or Drain failed. An abort that Close
// caused is os.ErrClosed. An abort with the port still open, and the codes
// drivers give once the device has gone, match ErrPortLost (with the
// system's error wrapped too), since the port is still open but will not
// work again. These operations ask nothing of the device that it could
// refuse, so the codes of mayBeGone count too, except ERROR_IO_DEVICE,
// which can be a passing fault and is left to lost. Open does not come through
// here, so a port that another program holds is not reported as lost.
// Other errors are returned as they are.
func (s *sysPort) aborted(err error) error {
	code, ok := err.(syscall.Errno)
	switch {
	case !ok || code == errorIODevice || !deviceGone(code) && !mayBeGone(code):
		return err
	case code == errorOperationAborted && s.isClosed():
		return os.ErrClosed
	}
	return fmt.Errorf("%w: %w", ErrPortLost, err)
}

// lost sorts out how any other operation on the open port failed, as
// aborted does for Read, Write and Drain. Those ask the device for
// something, and it can refuse while it is still there. So for the codes
// of mayBeGone, lost asks the driver for the port's status, which every
// driver has: only if that fails like a lost port too is the port lost.
func (s *sysPort) lost(err error) error {
	return s.lostErr(err, func() error {
		if err := s.begin(); err != nil {
			return err
		}
		defer s.end()
		var errs uint32
		var st comStat
		return call(procClearCommError, uintptr(s.h), uintptr(unsafe.Pointer(&errs)), uintptr(unsafe.Pointer(&st)))
	})
}

// lostErr is lost with the status request as a parameter, for the tests.
// An err that is not a bare code (what aborted returned, errWritePurged,
// os.ErrClosed, ErrUnsupported) is already sorted out.
func (s *sysPort) lostErr(err error, status func() error) error {
	code, ok := err.(syscall.Errno)
	if !ok || !mayBeGone(code) {
		return s.aborted(err)
	}
	if code == errorOperationAborted && s.isClosed() {
		return os.ErrClosed
	}
	again, ok := status().(syscall.Errno)
	if !ok || !deviceGone(again) && !mayBeGone(again) {
		return err
	}
	if again == errorOperationAborted && s.isClosed() {
		return err // Close cancelled the status request
	}
	return fmt.Errorf("%w: %w", ErrPortLost, err)
}

func (s *sysPort) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *sysPort) read(b []byte, d time.Duration) (int, error) {
	if err := s.begin(); err != nil {
		return 0, err
	}
	defer s.end()
	if err := procGetOverlappedResult.Find(); err != nil {
		return 0, err
	}
	if err := s.setTimeout(d); err != nil {
		return 0, s.aborted(err)
	}
	if len(b) > 1<<30 {
		b = b[:1<<30]
	}
	s.rbuf = b
	defer func() { s.rbuf = nil }()
	for {
		var done uint32
		err := syscall.ReadFile(s.h, b, &done, &s.rov)
		n, err := s.wait(err, &s.rov)
		runtime.KeepAlive(b) // the driver used b until wait returned
		if err != nil {
			return int(n), err
		}
		if n > 0 {
			return int(n), nil
		}
		if s.isClosed() {
			return 0, os.ErrClosed
		}
		if d > 0 {
			return 0, ErrTimeout
		}
	}
}

func (s *sysPort) write(b []byte) (int, error) {
	if err := s.begin(); err != nil {
		return 0, err
	}
	defer s.end()
	if err := procGetOverlappedResult.Find(); err != nil {
		return 0, err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.wbuf = b
	defer func() { s.wbuf = nil }()
	total := 0
	for len(b) > 0 {
		chunk := b
		if len(chunk) > 1<<30 {
			chunk = chunk[:1<<30]
		}
		var done uint32
		purges := s.purgeCount()
		err := syscall.WriteFile(s.h, chunk, &done, &s.wov)
		n, err := s.wait(err, &s.wov)
		runtime.KeepAlive(chunk) // the driver used chunk until wait returned
		total += int(n)
		if err != nil {
			if errors.Is(err, ErrPortLost) && errors.Is(err, errorOperationAborted) && purgedDuring(purges, s.purgeCount()) {
				err = errWritePurged // ResetOutputBuffer, not a lost port
			}
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
		b = b[n:]
	}
	return total, nil
}

// drain waits until the driver's output queue is empty. It polls
// ClearCommError rather than calling FlushFileBuffers: that is a
// synchronous call, which on a handle opened for overlapped I/O has no
// OVERLAPPED of its own to complete into while a Read is pending on the
// same handle, and it could not be woken by Close. pyserial drains the
// same way. It gives up with ErrDrainStalled once the queue has not
// shrunk for drainStall, and sees Close within one drainPoll.
func (s *sysPort) drain() error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	w := drainWatch{stall: drainStall}
	for {
		if s.isClosed() {
			return os.ErrClosed
		}
		var errs uint32
		var st comStat
		if err := call(procClearCommError, uintptr(s.h), uintptr(unsafe.Pointer(&errs)), uintptr(unsafe.Pointer(&st))); err != nil {
			return s.aborted(err)
		}
		if done, err := w.check(st.CbOutQue, time.Now()); done || err != nil {
			return err
		}
		time.Sleep(drainPoll)
	}
}

func (s *sysPort) flush(in, out bool) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	var f uintptr
	if in {
		f |= purgeRxClear
	}
	if out {
		f |= purgeTxClear | purgeTxAbort
		// PURGE_TXABORT ends a Write in progress with
		// ERROR_OPERATION_ABORTED. The count goes up before and after the
		// purge (odd while it runs; see purgedDuring), so write can tell
		// that abort from one by a driver that lost the device, even when
		// the Write began between the first bump and PurgeComm.
		s.pmu.Lock()
		defer s.pmu.Unlock()
		s.bumpPurges()
		defer s.bumpPurges()
	}
	return call(procPurgeComm, uintptr(s.h), f)
}

func (s *sysPort) bumpPurges() {
	s.mu.Lock()
	s.purges++
	s.mu.Unlock()
}

// errWritePurged is what a Write returns when ResetOutputBuffer, on
// another goroutine, discarded what it was sending. The port is fine.
var errWritePurged = fmt.Errorf("serial: write cut short by ResetOutputBuffer: %w", errorOperationAborted)

func (s *sysPort) purgeCount() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.purges
}

func (s *sysPort) setLine(l line, on bool) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	fn := map[line][2]uintptr{lineDTR: {escClrDTR, escSetDTR}, lineRTS: {escClrRTS, escSetRTS}}[l]
	i := 0
	if on {
		i = 1
	}
	s.lmu.Lock()
	defer s.lmu.Unlock()
	if err := call(procEscapeCommFunction, uintptr(s.h), fn[i]); err != nil {
		return err
	}
	if l == lineDTR {
		s.dtr = on
	} else {
		s.rts = on
	}
	return nil
}

func (s *sysPort) status() (ModemStatus, error) {
	if err := s.begin(); err != nil {
		return ModemStatus{}, err
	}
	defer s.end()
	var bits uint32
	if err := call(procGetCommModemStatus, uintptr(s.h), uintptr(unsafe.Pointer(&bits))); err != nil {
		return ModemStatus{}, err
	}
	return ModemStatus{
		CTS: bits&msCTSOn != 0,
		DSR: bits&msDSROn != 0,
		RI:  bits&msRingOn != 0,
		DCD: bits&msRLSDOn != 0,
	}, nil
}

func (s *sysPort) setBreak(on bool) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	if on {
		return call(procSetCommBreak, uintptr(s.h))
	}
	return call(procClearCommBreak, uintptr(s.h))
}

func (s *sysPort) close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return os.ErrClosed
	}
	s.closed = true
	s.mu.Unlock()
	// An operation that passed begin but has not reached the driver yet is
	// missed by one CancelIoEx, and a Read with a long timeout would then
	// hold Close for that long. Cancel again until every operation is out.
	done := make(chan struct{})
	go func() { s.ops.Wait(); close(done) }()
	for waiting := true; waiting; {
		syscall.CancelIoEx(s.h, nil)
		select {
		case <-done:
			waiting = false
		case <-time.After(20 * time.Millisecond):
		}
	}
	s.closeHandles()
	return nil
}
