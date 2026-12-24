package service

import (
	"bufio"
	"bytes"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

// unitMarker is the comment line that marks a unit file this package
// wrote. Install and Uninstall change only files that carry it.
const unitMarker = "# Written by radgo sys/service (git.radon.win/radon/radgo/radlib/sys/service). Install replaces this file."

// hasUnitMarker reports whether a unit file carries unitMarker on a line
// of its own before its first section.
func hasUnitMarker(b []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == unitMarker {
			return true
		}
		if strings.HasPrefix(l, "[") {
			return false
		}
	}
	return false
}

// listenName is the FileDescriptorName of the sockets in c.Listen.
func listenName(c *Config) string {
	for _, l := range c.Listen {
		if l.Name != "" {
			return l.Name
		}
	}
	return c.Name
}

// checkUnitConfig checks what only the unit writer cares about.
func checkUnitConfig(c *Config) error {
	for i, w := range append(append([]string(nil), c.Exec...), c.Args...) {
		if w == ";" {
			f := "Exec[" + strconv.Itoa(i) + "]"
			if i >= len(c.Exec) {
				f = "Args[" + strconv.Itoa(i-len(c.Exec)) + "]"
			}
			return cfgErr(f, "a lone ';' is a command separator for systemd")
		}
	}
	// systemd refuses the whole unit for these.
	if p := c.Exec[0]; strings.ContainsAny(p, `'"\`) {
		return cfgErr("Exec[0]", `systemd takes no program path with ', " or \`)
	} else if strings.HasSuffix(p, "/") {
		return cfgErr("Exec[0]", "ends in '/'")
	}
	if slices.Contains(strings.Split(c.WorkingDir, "/"), "..") {
		return cfgErr("WorkingDir", `systemd takes no ".."`)
	}
	name := listenName(c)
	anyHost6, anyHostBoth := false, false
	for i, l := range c.Listen {
		f := "Listen[" + strconv.Itoa(i) + "]"
		if l.Name != "" && l.Name != name {
			return cfgErr(f+".Name", "all Listen entries must have the same Name")
		}
		switch listenFamily(l) {
		case "any6":
			anyHost6 = true
		case "any":
			anyHostBoth = true
		}
		if anyHost6 && anyHostBoth {
			return cfgErr(f+".Network", "an IPv6-only bare port and a both-families bare port cannot share a socket unit")
		}
	}
	return nil
}

// listenFamily sorts an IP Listen with no host or the any address:
// "any4" (tcp4, udp4), "any6" (tcp6, udp6: IPv6 only, as Go binds them)
// or "any" (tcp, udp: both families). Other entries give "".
func listenFamily(l Listen) string {
	host := ""
	switch l.Network {
	case "unix", "unixgram":
		return ""
	}
	if i := strings.LastIndexByte(l.Address, ':'); i >= 0 {
		host = strings.Trim(l.Address[:i], "[]")
	}
	any6 := false
	if ip := net.ParseIP(host); ip != nil {
		any6 = ip.IsUnspecified() && ip.To4() == nil
	}
	switch {
	case host == "" && strings.HasSuffix(l.Network, "4"):
		return "any4"
	case (host == "" || any6) && strings.HasSuffix(l.Network, "6"):
		return "any6"
	case host == "" || any6:
		return "any"
	}
	return ""
}

// notifyReloadVersion is the first systemd with Type=notify-reload.
const notifyReloadVersion = 253

// systemdVersion reads the number at the start of systemd's version
// ("255.4-1ubuntu8"), or returns 0.
func systemdVersion(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0
	}
	return n
}

// serviceUnit returns the text of <Name>.service for c, for a manager of
// the given systemd version (0 if not known). Later versions run units
// written for earlier ones.
func serviceUnit(c *Config, version int) string {
	var b strings.Builder
	line := func(k, v string) { b.WriteString(k + "=" + v + "\n") }
	b.WriteString(unitMarker + "\n[Unit]\n")
	desc := c.Description
	if desc == "" {
		desc = c.Name
	}
	line("Description", unitText(desc))
	if len(c.Listen) > 0 {
		line("Requires", c.Name+".socket")
		line("After", c.Name+".socket")
	}
	b.WriteString("\n[Service]\n")
	notifyReload := c.Notify && c.Reload && version >= notifyReloadVersion
	switch {
	case notifyReload:
		line("Type", "notify-reload") // sends SIGHUP, and waits for READY=1
	case c.Notify:
		line("Type", "notify")
	default:
		line("Type", "exec")
	}
	words := append(append([]string(nil), c.Exec...), c.Args...)
	q := make([]string, len(words))
	for i, w := range words {
		// systemd expands no variables in the program's path, so a '$'
		// there is not doubled.
		q[i] = quoteUnitString(w, i > 0)
	}
	line("ExecStart", strings.Join(q, " "))
	if c.Reload && !notifyReload {
		// The shell's own kill: not every system has /bin/kill.
		line("ExecReload", `/bin/sh -c "kill -HUP $MAINPID"`)
	}
	switch c.Restart {
	case RestartAlways:
		line("Restart", "always")
	case RestartNever:
		line("Restart", "no")
	default:
		line("Restart", "on-failure")
	}
	line("RestartSec", durationMillis(c.RestartDelay))
	if c.Scope == System && c.Account != "" {
		line("User", c.Account)
	}
	if c.WorkingDir != "" {
		line("WorkingDirectory", unitText(c.WorkingDir))
	}
	for _, e := range c.Env {
		line("Environment", quoteUnitString(e, false))
	}
	for _, l := range c.Systemd {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n[Install]\n")
	if c.Scope == System {
		line("WantedBy", "multi-user.target")
	} else {
		line("WantedBy", "default.target")
	}
	return b.String()
}

// socketMustReopen reports whether a socket unit with the text old, whose
// service runs, has to be opened again for the new text: its addresses
// changed, now or in an earlier Install that may still wait for it.
func socketMustReopen(old, new string) bool {
	_, a, _ := strings.Cut(old, "\n[Socket]\n")
	_, b, _ := strings.Cut(new, "\n[Socket]\n")
	return a != b || strings.Contains(old, "\nPartOf=")
}

// socketUnit returns the text of <Name>.socket for c, which has Listen
// entries. With reopen, stopping or restarting the service does the same
// to the socket, so that a restart opens a changed address. Other units go
// without: a socket that stays open through a restart, or a crash, keeps
// the clients that connect meanwhile.
func socketUnit(c *Config, reopen bool) string {
	var b strings.Builder
	line := func(k, v string) { b.WriteString(k + "=" + v + "\n") }
	b.WriteString(unitMarker + "\n[Unit]\n")
	desc := c.Description
	if desc == "" {
		desc = c.Name
	}
	line("Description", unitText(desc+" (sockets)"))
	if reopen {
		line("PartOf", c.Name+".service")
	}
	b.WriteString("\n[Socket]\n")
	v6only := false
	for _, l := range c.Listen {
		addr := l.Address
		switch listenFamily(l) {
		case "any4":
			addr = "0.0.0.0" + addr
		case "any6":
			if strings.HasPrefix(addr, ":") {
				addr = "[::]" + addr
			}
			v6only = true
		case "any":
			addr = addr[strings.LastIndexByte(addr, ':')+1:] // a bare port: both families
		}
		line(listenNetworks[l.Network], addr)
	}
	if v6only {
		line("BindIPv6Only", "ipv6-only")
	}
	line("FileDescriptorName", listenName(c))
	line("Service", c.Name+".service")
	b.WriteString("\n[Install]\nWantedBy=sockets.target\n")
	return b.String()
}

// durationMillis writes d for systemd, in whole milliseconds rounded up.
func durationMillis(d time.Duration) string {
	ms := (d + time.Millisecond - 1) / time.Millisecond
	return strconv.FormatInt(int64(ms), 10) + "ms"
}

// unitText escapes a free-text value: '%' starts a specifier, and an odd
// run of backslashes at the end would join the next line.
func unitText(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	t := strings.TrimRight(s, " \t")
	n := len(t) - len(strings.TrimRight(t, `\`))
	if n%2 == 1 {
		s = t + `\`
	}
	return s
}

// quoteUnitString double-quotes s with '\' and '"' escaped for systemd's C
// unescaping and '%' doubled so no specifier expands; dollars doubles '$'
// too, so no variable expands (ExecStart expands $VAR in arguments,
// Environment does not).
func quoteUnitString(s string, dollars bool) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '%':
			b.WriteString("%%")
		case '$':
			if dollars {
				b.WriteString("$$")
			} else {
				b.WriteByte('$')
			}
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
