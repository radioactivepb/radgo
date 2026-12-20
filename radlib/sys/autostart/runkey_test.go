package autostart

import (
	"strings"
	"testing"
)

func TestRunCommandLine(t *testing.T) {
	for _, tc := range []struct {
		cmd  []string
		want string
	}{
		{[]string{`C:\Apps\x.exe`}, `C:\Apps\x.exe`},
		{[]string{`C:\Program Files\X\x.exe`}, `"C:\Program Files\X\x.exe"`},
		{[]string{`C:\Program Files\X\x.exe`, "--minimized"}, `"C:\Program Files\X\x.exe" --minimized`},
		{[]string{`C:\x.exe`, ""}, `C:\x.exe ""`},
		{[]string{`C:\x.exe`, "a b"}, `C:\x.exe "a b"`},
		{[]string{`C:\x.exe`, `say "hi"`}, `C:\x.exe "say \"hi\""`},
		{[]string{`C:\x.exe`, `C:\dir with space\`}, `C:\x.exe "C:\dir with space\\"`},
		{[]string{`C:\x.exe`, `a\"b`}, `C:\x.exe a\\\"b`},
		{[]string{`C:\x.exe`, `C:\dir\`}, `C:\x.exe C:\dir\`},
	} {
		got, err := runCommandLine(tc.cmd)
		if err != nil || got != tc.want {
			t.Errorf("runCommandLine(%q) = %q, %v; want %q", tc.cmd, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{
		nil,
		{""},
		{`C:\"x".exe`},
		{`C:\x.exe`, "a\x00b"},
		{`C:\x.exe`, strings.Repeat("a", 260)},
	} {
		if got, err := runCommandLine(bad); err == nil {
			t.Errorf("runCommandLine(%q) = %q, want an error", bad, got)
		}
	}
	// 260 characters exactly is allowed.
	exe := `C:\` + strings.Repeat("a", 253) + ".exe"
	if _, err := runCommandLine([]string{exe}); err != nil || len(exe) != 260 {
		t.Errorf("260 characters: %v (len %d)", err, len(exe))
	}
}

// TestEscapeArgRoundTrip parses escapeArg's output back with the rules of
// CommandLineToArgvW (2008 and later C runtime) and expects the input.
func TestEscapeArgRoundTrip(t *testing.T) {
	for _, s := range []string{"", "a", "a b", `a"b`, `a\b`, `a\\"b`, `a b\`, `a b\\`, `"`, `\`, `\"`, "tab\there", `  `, `x\\\"y z`} {
		line := "prog " + escapeArg(s)
		args := parseArgv(line)
		if len(args) != 2 || args[1] != s {
			t.Errorf("escapeArg(%q) = %q reads back as %q", s, escapeArg(s), args)
		}
	}
}

// parseArgv splits a command line as CommandLineToArgvW does for the
// arguments after the program (msvcrt 2008 rules).
func parseArgv(line string) []string {
	var args []string
	i := 0
	for {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			return args
		}
		var b strings.Builder
		inQuote := false
		for i < len(line) {
			c := line[i]
			if (c == ' ' || c == '\t') && !inQuote {
				break
			}
			if c == '\\' {
				n := 0
				for i < len(line) && line[i] == '\\' {
					n++
					i++
				}
				if i < len(line) && line[i] == '"' {
					b.WriteString(strings.Repeat(`\`, n/2))
					if n%2 == 1 {
						b.WriteByte('"')
						i++
					}
				} else {
					b.WriteString(strings.Repeat(`\`, n))
				}
				continue
			}
			if c == '"' {
				if inQuote && i+1 < len(line) && line[i+1] == '"' {
					b.WriteByte('"')
					i += 2
					continue
				}
				inQuote = !inQuote
				i++
				continue
			}
			b.WriteByte(c)
			i++
		}
		args = append(args, b.String())
	}
}

func TestApprovedDisabled(t *testing.T) {
	for _, tc := range []struct {
		data []byte
		want bool
	}{
		{nil, false},
		{[]byte{2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false},
		{[]byte{6, 0, 0, 0}, false},
		{[]byte{3, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}, true},
		{[]byte{7}, true},
	} {
		if got := approvedDisabled(tc.data); got != tc.want {
			t.Errorf("approvedDisabled(% x) = %v, want %v", tc.data, got, tc.want)
		}
	}
}
