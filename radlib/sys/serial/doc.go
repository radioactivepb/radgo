// Package serial opens serial ports (RS-232, USB serial adapters, RS-485
// converters) and lists the ones a machine has.
//
// A Port is an io.ReadWriteCloser with the settings a serial line needs:
// baud rate, data bits, parity and stop bits, hardware flow control, the
// DTR and RTS output lines, the CTS, DSR, RI and DCD input lines, a read
// timeout, break, and flushing and draining the driver's buffers.
//
//	p, err := serial.Open("COM3", &serial.Options{
//		BaudRate: 4800,
//		DataBits: 7,
//		Parity:   serial.Even,
//	})
//	if err != nil {
//		return err
//	}
//	defer p.Close()
//	p.SetReadTimeout(300 * time.Millisecond)
//	p.Write([]byte("hello"))
//	n, err := p.Read(buf) // errors.Is(err, serial.ErrTimeout) when nothing came
//
// Ports lists the port names that Open accepts: "COM3" on Windows,
// "/dev/ttyUSB0" on Linux, "/dev/cu.usbserial-1410" on macOS.
//
// # Platforms
//
// Linux (386, amd64, arm, arm64, riscv64, loong64, s390x) uses termios
// ioctls on the device, read through the runtime's poller so that read
// timeouts and Close need no extra goroutine. macOS does the same with its
// own ioctl numbers; baud rates outside the standard list are set with
// IOSSIOSPEED. Windows uses the Win32 communications API (DCB, COMMTIMEOUTS)
// with overlapped I/O, so Close interrupts a blocked Read. Other systems
// return ErrUnsupported from Open and Ports.
//
// Open asks for exclusive use of the port (TIOCEXCL on Unix; Windows
// ports are always exclusive).
//
// On Linux and macOS the system itself raises DTR and RTS as a port opens,
// before Open can put them in the state Options asks for, so a device sees
// a short pulse on a line that is to be off.
//
// Ports lists /sys/class/tty devices that have a driver (skipping legacy
// 8250 UARTs whose type is unknown, as setserial does) on Linux,
// /dev/cu.* on macOS, and HKLM\HARDWARE\DEVICEMAP\SERIALCOMM on Windows.
//
// # Concurrency
//
// A Port is safe for concurrent use: one goroutine may Read while another
// Writes or changes the modem lines. Close unblocks a pending Read, which
// then returns an error matching os.ErrClosed.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// What it has run on: the Linux backend is tested against pseudo-terminals,
// which accept but do not act on baud rate, parity and modem lines. The
// Windows backend has run against real hardware (a USB RS-232 adapter
// talking to a drive at 4800 baud, 7E1), and with one that was unplugged
// and plugged in again. The macOS backend is written to its platform
// documentation and has run on a Mac against pseudo-terminals only.
package serial
