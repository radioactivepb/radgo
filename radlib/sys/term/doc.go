// Package term controls the terminal a command-line program runs in:
// whether a file is a terminal, raw and cbreak modes with restore, the
// terminal's size and its changes, escape-sequence processing in the
// Windows console, how many colours to use, and reading a password
// without echo. It uses only the syscall package: no cgo and no
// golang.org/x/sys.
//
//	if !term.IsTerminal(os.Stdin) {
//		return errors.New("not a terminal")
//	}
//	old, err := term.MakeRaw(os.Stdin)
//	if err != nil {
//		return err
//	}
//	defer term.Restore(os.Stdin, old)
//	term.EnableVT(os.Stdout) // needed on Windows only
//	ws, _ := term.Size(os.Stdout)
//	fmt.Printf("%dx%d\r\n", ws.Col, ws.Row) // raw mode: "\r\n" ends a line
//
// Functions take the terminal as an *os.File, as sys/pty does, and reach
// its descriptor through SyscallConn, so they do not switch it to
// blocking mode as Fd does. On Linux and macOS any descriptor of the
// terminal will do: input, output or the other side of a pty. The
// Windows console has an input and one or more outputs with separate
// modes, so there MakeRaw, MakeCbreak and ReadPassword take the input
// (os.Stdin) and Size, EnableVT and DetectColor an output (os.Stdout or
// os.Stderr). The wrong one gives an error wrapping ErrNotTerminal, and
// DetectColor then goes by the environment alone.
//
// Modes are saved and restored whole: Restore puts back exactly what
// GetState, MakeRaw or MakeCbreak saw, whatever was changed in between.
// A program that changes the mode restores it on every way out,
// including signals it handles; one killed by a signal leaves it
// changed (most shells repair it at their next prompt; "stty sane" does
// otherwise).
//
// Keys in raw and cbreak mode arrive as the bytes the terminal sends,
// escape sequences included; this package does not decode them.
//
// Systems:
//
//   - Linux (386, amd64, arm, arm64, riscv64, loong64, s390x: the
//     architectures that share the generic termios layout): termios
//     through TCGETS and TCSETS, TIOCGWINSZ and SIGWINCH. Tested on
//     ptys.
//   - macOS: termios through TIOCGETA and TIOCSETA, TIOCGWINSZ and
//     SIGWINCH. Tested on ptys, on GitHub's Macs.
//   - Windows: console modes (GetConsoleMode, SetConsoleMode) and
//     GetConsoleScreenBufferInfo, through kernel32 loaded by sys/win32.
//     WatchSize polls the size four times a second. Its console calls
//     have no test on a real console; line editing and progress bars were
//     tried by hand on Windows 11.
//   - Every other system: IsTerminal is false, DetectColor works from
//     the environment, and the other functions return ErrUnsupported.
//
// The functions are safe for concurrent use, though two goroutines
// changing one terminal's mode at once leave whichever wrote last.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// The Linux and macOS code is tested on ptys from sys/pty, never on a real
// terminal by the tests. The Windows console code has
// been tried by hand only, through lineedit and progress (the console
// modes follow Microsoft's documentation and what golang.org/x/term
// does). DetectColor's rules are this package's own reading of NO_COLOR
// (no-color.org), the FORCE_COLOR and CLICOLOR_FORCE conventions,
// COLORTERM and terminfo; no other library's choices were checked against
// them. Linux on the ppc64, mips and sparc families of architectures,
// whose termios layouts differ from the generic one, is not supported:
// there the functions return ErrUnsupported as on other systems.
package term
