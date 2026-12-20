package service

import (
	"strings"
	"unicode/utf16"
)

// Windows helpers that build on every platform, so they are tested
// everywhere.

// winMarkerValue is the registry value, under the service key and under
// the event log source key, that marks what this package installed.
const winMarkerValue = "RadgoSysService"

// winWorkDirEnv carries Config.WorkingDir to Run, which changes to it:
// the SCM has no working directory setting.
const winWorkDirEnv = "RADLIB_SERVICE_WORKDIR"

// winCommandLine is the service's image path: the program always quoted
// (an unquoted path with a space is the unquoted-service-path hole),
// then the arguments quoted as syscall.EscapeArg quotes them.
func winCommandLine(words []string) string {
	var b strings.Builder
	b.WriteString(`"` + words[0] + `"`)
	for _, a := range words[1:] {
		b.WriteByte(' ')
		b.WriteString(escapeArg(a))
	}
	return b.String()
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
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(c)
	}
	if needQuote {
		b.WriteString(strings.Repeat(`\`, slashes))
		b.WriteByte('"')
	}
	return b.String()
}

// encodeMultiSZ encodes a REG_MULTI_SZ value: each string and a NUL, then
// a final NUL.
func encodeMultiSZ(ss []string) []uint16 {
	var out []uint16
	for _, s := range ss {
		out = append(out, utf16.Encode([]rune(s))...)
		out = append(out, 0)
	}
	return append(out, 0)
}

// winEnv is the service's Environment value: Config.Env, plus the working
// folder for Run.
func winEnv(c *Config) []string {
	env := append([]string(nil), c.Env...)
	if c.WorkingDir != "" {
		env = append(env, winWorkDirEnv+"="+c.WorkingDir)
	}
	return env
}

// winPathUnder reports whether p lies inside one of the folders roots
// (compared without case, as Windows does). p must be a plain drive
// path: no "..", ".", "\\?\" or UNC prefix, no ':' past the drive (an
// alternate data stream), and no '~' (an 8.3 short name could hide a
// longer one).
func winPathUnder(p string, roots []string) bool { return winRootOf(p, roots) != "" }

// winRootOf is winPathUnder that returns the root p lies in, without a
// trailing backslash, or "".
func winRootOf(p string, roots []string) string {
	if len(p) < 4 || p[1] != ':' || p[2] != '\\' || strings.ContainsAny(p[2:], ":/~") {
		return ""
	}
	for _, part := range strings.Split(p[3:], `\`) {
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, ". ") != part {
			return ""
		}
	}
	lp := strings.ToLower(p)
	for _, r := range roots {
		r = strings.TrimRight(r, `\`)
		if len(r) < 3 || r[1] != ':' {
			continue
		}
		if strings.HasPrefix(lp, strings.ToLower(r)+`\`) {
			return p[:len(r)]
		}
	}
	return ""
}
