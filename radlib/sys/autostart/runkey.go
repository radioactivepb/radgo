package autostart

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// The Windows Run-key backend (run_windows.go) keeps the helpers that do
// not call Windows here, so they build and are tested everywhere.

// maxRunCommand is the longest command line a Run value may hold, in
// UTF-16 units (Microsoft's documented limit for Run and RunOnce).
const maxRunCommand = 260

// runCommandLine joins a command for the Run key. The program is quoted
// when it holds a space or tab (CreateProcess reads it up to the first
// space otherwise, and takes backslashes literally); the arguments are
// quoted as syscall.EscapeArg quotes them, which is how the C runtime and
// os.Args read them back.
func runCommandLine(cmd []string) (string, error) {
	if len(cmd) == 0 || cmd[0] == "" {
		return "", errors.New("autostart: empty command")
	}
	for _, a := range cmd {
		if strings.ContainsRune(a, 0) {
			return "", errors.New("autostart: command holds a NUL")
		}
	}
	prog := cmd[0]
	if strings.Contains(prog, `"`) {
		return "", fmt.Errorf("autostart: program path %q holds a quote", prog)
	}
	var b strings.Builder
	if strings.ContainsAny(prog, " \t") {
		b.WriteString(`"` + prog + `"`)
	} else {
		b.WriteString(prog)
	}
	for _, a := range cmd[1:] {
		b.WriteByte(' ')
		b.WriteString(escapeArg(a))
	}
	line := b.String()
	if n := len(utf16.Encode([]rune(line))); n > maxRunCommand {
		return "", fmt.Errorf("autostart: command line is %d characters; Windows runs at most %d at login", n, maxRunCommand)
	}
	return line, nil
}

// escapeArg is syscall.EscapeArg, which only builds on Windows: s quoted
// so that CommandLineToArgvW and the C runtime read it back unchanged.
func escapeArg(s string) string {
	if s == "" {
		return `""`
	}
	needQuote := strings.ContainsAny(s, " \t")
	if !needQuote && !strings.ContainsAny(s, `"\`) {
		return s
	}
	var b strings.Builder
	if needQuote {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			slashes++
		case '"':
			// Double the backslashes before a quote, then escape it.
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(c)
	}
	if needQuote {
		// Backslashes before the closing quote are doubled too.
		b.WriteString(strings.Repeat(`\`, slashes))
		b.WriteByte('"')
	}
	return b.String()
}

// approvedDisabled reports whether a StartupApproved\Run value says the
// user turned the entry off in Task Manager or Settings: its first byte
// is odd (2 and 6 are on, 3 and 7 off). An empty value is on.
func approvedDisabled(data []byte) bool {
	return len(data) > 0 && data[0]&1 == 1
}
