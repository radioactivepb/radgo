package serial

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Parity is the parity bit sent after each character's data bits.
type Parity int

// The parity settings. The zero value is None.
const (
	None  Parity = iota // no parity bit
	Odd                 // odd parity
	Even                // even parity
	Mark                // parity bit always 1 (not supported on macOS)
	Space               // parity bit always 0 (not supported on macOS)
)

// String returns the setting's name, such as "even".
func (p Parity) String() string {
	switch p {
	case None:
		return "none"
	case Odd:
		return "odd"
	case Even:
		return "even"
	case Mark:
		return "mark"
	case Space:
		return "space"
	}
	return fmt.Sprintf("Parity(%d)", int(p))
}

// StopBits is the number of stop bits after each character. The zero value
// is OneStopBit.
type StopBits int

// The stop bit settings.
const (
	OneStopBit           StopBits = iota // 1 stop bit
	OnePointFiveStopBits                 // 1.5 stop bits (Windows only; 5 data bits)
	TwoStopBits                          // 2 stop bits
)

// Line is the state an output line (DTR or RTS) is put in when the port
// opens. The zero value is LineOn, as most drivers and programs do.
type Line int

// The output line states.
const (
	LineOn  Line = iota // asserted
	LineOff             // cleared
)

// DefaultBaudRate is the baud rate used when Options.BaudRate is zero.
const DefaultBaudRate = 9600

// Options are a port's line settings. The zero value is 9600 baud, 8 data
// bits, no parity, one stop bit, no flow control, DTR and RTS on, and no
// read timeout.
type Options struct {
	// BaudRate in bits per second. Zero means DefaultBaudRate. Linux
	// takes only the rates it has constants for (50 to 4000000, 115200
	// among them) and gives ErrUnsupported for others; on macOS and
	// Windows the driver decides.
	BaudRate int
	// DataBits per character, 5 to 8. Zero means 8.
	DataBits int
	// Parity is None, the zero value, if not set.
	Parity Parity
	// StopBits is OneStopBit, the zero value, if not set.
	StopBits StopBits
	// HardwareFlowControl turns on RTS/CTS handshaking. RTS is then driven
	// by the driver and SetRTS returns an error on Windows.
	HardwareFlowControl bool
	// RS485 makes RTS the transmit enable of an RS-485 adapter: the
	// driver asserts it while it sends and clears it afterwards, so the
	// program need not time it. The driver does the switching
	// (TIOCSRS485 on Linux, RTS_CONTROL_TOGGLE on Windows); where it has
	// no such mode, as on macOS and with many USB adapters, Open and
	// SetOptions return an error matching ErrUnsupported. The RTS field
	// is then ignored, SetRTS returns an error, and HardwareFlowControl
	// cannot be on. Turning it off again leaves RTS in no particular
	// state: set it with SetRTS. On Linux the mode stays on the device
	// after Close, until a program or a restart turns it off.
	//
	// Experimental: tried against a pseudo-terminal, which has no such
	// mode, and a stand-in for the driver; not with RS-485 hardware.
	RS485 bool
	// DTR and RTS are the output line states set when the port opens.
	DTR, RTS Line
	// ReadTimeout is how long Read waits for the first byte; zero or less
	// means no limit. SetReadTimeout changes it later.
	ReadTimeout time.Duration
}

// ModemStatus is the state of a port's input lines.
type ModemStatus struct {
	CTS bool // clear to send
	DSR bool // data set ready
	RI  bool // ring indicator
	DCD bool // data carrier detect
}

// Errors returned by this package. Errors from the operating system are
// wrapped with the port name.
var (
	// ErrTimeout is returned by Read when no byte arrived within the read
	// timeout. It matches os.ErrDeadlineExceeded too.
	ErrTimeout = fmt.Errorf("serial: read timeout: %w", os.ErrDeadlineExceeded)
	// ErrUnsupported is returned on systems without a backend, for
	// settings the system cannot make (such as mark parity on macOS), and
	// by Open on Unix for a device the runtime's poller cannot wait on.
	ErrUnsupported = errs.Unsupported("serial: not supported: unsupported operation")
	// ErrInvalidOptions is returned for settings outside the ranges above.
	ErrInvalidOptions = errors.New("serial: invalid options")
	// ErrPortLost is returned (wrapped, with the system's own error) by
	// every method of an open Port that talks to the system, once the
	// device has gone, as when a USB adapter is unplugged. The port is not
	// usable again, even if the device comes back: Close it and Open it
	// anew. Read's error matches io.EOF as well on Linux and macOS.
	//
	// Open does not return it. An operation ended by Close gives
	// os.ErrClosed instead, and a Write cut short by ResetOutputBuffer
	// gives neither. A request that the device refuses while it is still
	// there gives the system's error alone. Just as the device goes, a
	// method can still give the system's error alone, or succeed; the
	// calls after it report the lost port. On macOS this has been
	// run on pseudo-terminals only, not with an adapter.
	ErrPortLost = errors.New("serial: port lost")
	// ErrDrainStalled is returned by Drain on Windows when the driver's
	// output queue has not shrunk for about a second, for example with
	// hardware flow control and CTS held off, or a driver that never
	// reports the queue empty. The bytes may still go out later; Drain
	// can be called again.
	//
	// Experimental: Drain has no context, gives up after a second on Windows and
	// never on Linux and macOS, where it also holds up Close.
	ErrDrainStalled = errors.New("serial: drain stalled")
)

// Port is an open serial port. Use Open; the zero value is not usable.
// A Port is safe for concurrent use.
type Port struct {
	name string

	mu      sync.Mutex // guards opt and timeout
	opt     Options
	timeout time.Duration

	rmu sync.Mutex // serialises Reads
	sys sysPort
}

// Open opens the named port with the given settings; nil means the zero
// Options. The name is one that Ports returns, or any device path or COM
// name the system accepts ("COM12" and `\\.\COM12` both work on Windows).
// Open copies opt.
//
// Errors match ErrInvalidOptions, ErrUnsupported, or the operating
// system's error (such as fs.ErrNotExist or fs.ErrPermission, or a busy
// port) wrapped with the port name.
func Open(name string, opt *Options) (*Port, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o, err := normalize(o)
	if err != nil {
		return nil, err
	}
	p := &Port{name: name, opt: o, timeout: o.ReadTimeout}
	if err := p.sys.open(name, o); err != nil {
		return nil, fmt.Errorf("serial: %s: %w", name, err)
	}
	return p, nil
}

func normalize(o Options) (Options, error) {
	if o.BaudRate == 0 {
		o.BaudRate = DefaultBaudRate
	}
	if o.DataBits == 0 {
		o.DataBits = 8
	}
	switch {
	case o.BaudRate < 0:
		return o, fmt.Errorf("%w: baud rate %d", ErrInvalidOptions, o.BaudRate)
	case o.DataBits < 5 || o.DataBits > 8:
		return o, fmt.Errorf("%w: %d data bits", ErrInvalidOptions, o.DataBits)
	case o.Parity < None || o.Parity > Space:
		return o, fmt.Errorf("%w: %v", ErrInvalidOptions, o.Parity)
	case o.StopBits < OneStopBit || o.StopBits > TwoStopBits:
		return o, fmt.Errorf("%w: stop bits %d", ErrInvalidOptions, int(o.StopBits))
	case o.DTR < LineOn || o.DTR > LineOff || o.RTS < LineOn || o.RTS > LineOff:
		return o, fmt.Errorf("%w: line state", ErrInvalidOptions)
	case o.RS485 && o.HardwareFlowControl:
		return o, fmt.Errorf("%w: RS485 and HardwareFlowControl both drive RTS", ErrInvalidOptions)
	}
	return o, nil
}

// Name returns the name the port was opened with.
func (p *Port) Name() string { return p.name }

// Options returns the port's current settings. DTR and RTS are the states
// given to Open: SetDTR and SetRTS do not change them.
func (p *Port) Options() Options {
	p.mu.Lock()
	defer p.mu.Unlock()
	o := p.opt
	o.ReadTimeout = p.timeout
	return o
}

// SetOptions changes the line settings of an open port (baud rate, framing,
// flow control). The DTR and RTS fields are ignored: use SetDTR and SetRTS.
// ReadTimeout is applied as SetReadTimeout would. Nil means the zero
// Options. After the device goes away the error matches ErrPortLost.
func (p *Port) SetOptions(opt *Options) error {
	var o Options
	if opt != nil {
		o = *opt
	}
	o, err := normalize(o)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.sys.configure(o, false); err != nil {
		return p.wrap(err)
	}
	o.DTR, o.RTS = p.opt.DTR, p.opt.RTS
	p.opt, p.timeout = o, o.ReadTimeout
	return nil
}

// SetReadTimeout sets how long Read waits for the first byte before it
// returns ErrTimeout. Zero or less means Read waits until data arrives or
// the port is closed. Once a byte has arrived, Read returns what is
// buffered without waiting for more. A Read in progress keeps the timeout
// it started with. The error is always nil.
func (p *Port) SetReadTimeout(d time.Duration) error {
	p.mu.Lock()
	p.timeout = d
	p.mu.Unlock()
	return nil
}

// Read reads up to len(b) bytes. It waits for the first byte for at most
// the read timeout, returning 0 and ErrTimeout if none came, and returns
// an error matching os.ErrClosed after Close.
//
// When the device goes away (a USB adapter unplugged), Read returns 0 and an
// error matching ErrPortLost. It is never a bare io.EOF: a serial line has
// no end, and io.ReadAll or io.Copy would take a cable pulled out for a
// complete transfer. On Linux and macOS, where the system reports it as an
// end of file, the error matches io.EOF too, with errors.Is; on macOS this
// has been run on pseudo-terminals only, not with an adapter. Close the port
// and Open it again.
func (p *Port) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	d := p.timeout
	p.mu.Unlock()
	p.rmu.Lock()
	defer p.rmu.Unlock()
	n, err := p.sys.read(b, d)
	if err != nil && err != ErrTimeout {
		err = p.wrap(err)
	}
	return n, err
}

// Write writes b to the port. It returns once the driver has accepted all
// of b; use Drain to wait until the bytes have been sent.
//
// After the device goes away the error matches ErrPortLost, and on Linux
// syscall.EIO too (the tty has hung up). Close the port and Open it again.
func (p *Port) Write(b []byte) (int, error) {
	n, err := p.sys.write(b)
	if err != nil {
		err = p.wrap(err)
	}
	return n, err
}

// Drain waits until everything written has been transmitted. Some USB
// adapters report this as soon as the bytes reach the adapter.
//
// On Windows Drain gives up with an error matching ErrDrainStalled when
// the output queue has not shrunk for about a second, and Close ends a
// Drain in progress within a few milliseconds. On Linux and macOS Drain
// is tcdrain, which has no limit, and Close waits for it: with hardware
// flow control and CTS held off that can be forever. A signal does not
// end it early: Drain retries the call when it is interrupted (EINTR).
// After the device goes away the error matches ErrPortLost, as Write's
// does.
//
// Experimental: Drain has no context, gives up after a second on Windows and
// never on Linux and macOS, where it also holds up Close.
func (p *Port) Drain() error { return p.wrap(p.sys.drain()) }

// ResetInputBuffer discards bytes received but not yet read. After the
// device goes away the error matches ErrPortLost.
func (p *Port) ResetInputBuffer() error { return p.wrap(p.sys.flush(true, false)) }

// ResetOutputBuffer discards bytes written but not yet transmitted. On
// Windows a Write in progress on another goroutine then returns early with
// the count it sent and an error that is neither ErrPortLost nor
// os.ErrClosed: the port stays usable. After the device goes away the
// error matches ErrPortLost.
func (p *Port) ResetOutputBuffer() error { return p.wrap(p.sys.flush(false, true)) }

// SetDTR asserts (true) or clears (false) the DTR line. After the device
// goes away the error matches ErrPortLost.
func (p *Port) SetDTR(on bool) error { return p.wrap(p.sys.setLine(lineDTR, on)) }

// SetRTS asserts (true) or clears (false) the RTS line. After the device
// goes away the error matches ErrPortLost. With Options.RS485 the line is
// the driver's and SetRTS returns an error matching ErrInvalidOptions.
func (p *Port) SetRTS(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opt.RS485 {
		return p.wrap(fmt.Errorf("%w: RTS is driven by RS485", ErrInvalidOptions))
	}
	return p.wrap(p.sys.setLine(lineRTS, on))
}

// ModemStatus reads the input lines. After the device goes away the error
// matches ErrPortLost.
func (p *Port) ModemStatus() (ModemStatus, error) {
	s, err := p.sys.status()
	return s, p.wrap(err)
}

// Break holds the line in the break state for d, then releases it. After
// the device goes away the error matches ErrPortLost.
func (p *Port) Break(d time.Duration) error {
	if err := p.sys.setBreak(true); err != nil {
		return p.wrap(err)
	}
	time.Sleep(d)
	return p.wrap(p.sys.setBreak(false))
}

// Close closes the port. A Read blocked on another goroutine returns an
// error matching os.ErrClosed, and so does every method called after
// Close, a second Close included.
func (p *Port) Close() error { return p.wrap(p.sys.close()) }

// wrap adds the port's name to an error of the open port, and ErrPortLost
// if the device has gone. Every method's error comes through here; only
// Read's ErrTimeout does not.
func (p *Port) wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("serial: %s: %w", p.name, p.sys.lost(err))
}

type line int

const (
	lineDTR line = iota
	lineRTS
)
