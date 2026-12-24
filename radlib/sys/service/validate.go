package service

import (
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/appimage"
)

const (
	maxName        = 128
	maxDisplayName = 256
	maxDescription = 2048
	maxWord        = 4096 // one Exec, Args, Env or Systemd entry
	maxWords       = 256  // Exec plus Args
)

func cfgErr(field, reason string) error { return &ConfigError{Field: field, Reason: reason} }

// checkName checks a service or socket name: 1 to 128 bytes of ASCII
// letters, digits, '.', '-', '_', starting with a letter or digit.
func checkName(field, s string) error {
	if s == "" {
		return cfgErr(field, "empty")
	}
	if len(s) > maxName {
		return cfgErr(field, "longer than 128 bytes")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case (c == '.' || c == '-' || c == '_') && i > 0:
		default:
			return cfgErr(field, "must be ASCII letters, digits, '.', '-' or '_', starting with a letter or digit")
		}
	}
	return nil
}

// checkText checks a string that is written into a definition: valid
// UTF-8, no NUL, no control characters, no Unicode line or paragraph
// separators and no noncharacters.
func checkText(field, s string, max int) error {
	if len(s) > max {
		return cfgErr(field, "longer than "+strconv.Itoa(max)+" bytes")
	}
	if !utf8.ValidString(s) {
		return cfgErr(field, "not valid UTF-8")
	}
	for _, r := range s {
		if isControl(r) {
			return cfgErr(field, "holds a control character or line break")
		}
		// U+FDD0 to U+FDEF and the last two of each plane: systemd
		// refuses them, and XML some of them.
		if r&0xFFFE == 0xFFFE || r >= 0xFDD0 && r <= 0xFDEF {
			return cfgErr(field, "holds a Unicode noncharacter")
		}
	}
	return nil
}

// isControl reports C0 and C1 controls, DEL, and the Unicode line and
// paragraph separators.
func isControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029
}

// isAbs reports an absolute path for goos: "/..." on Unix; a drive letter
// path ("C:\...") or a UNC path on Windows.
func isAbs(goos, p string) bool {
	if goos != "windows" {
		return strings.HasPrefix(p, "/")
	}
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return strings.HasPrefix(p, `\\`)
}

func checkScope(s Scope) error {
	if s != User && s != System {
		return cfgErr("Scope", "unknown value "+strconv.Itoa(int(s)))
	}
	return nil
}

// validate checks c for goos and reports the first invalid field as a
// *ConfigError. It does not fill defaults and does not touch the system.
// c.Exec must already be filled.
func validate(c *Config, goos string) error {
	if err := checkName("Name", c.Name); err != nil {
		return err
	}
	if err := checkText("DisplayName", c.DisplayName, maxDisplayName); err != nil {
		return err
	}
	if err := checkText("Description", c.Description, maxDescription); err != nil {
		return err
	}
	if len(c.Exec) == 0 {
		return cfgErr("Exec", "empty")
	}
	if len(c.Exec)+len(c.Args) > maxWords {
		return cfgErr("Args", "more than 256 words with Exec")
	}
	for i, w := range c.Exec {
		if err := checkText("Exec["+strconv.Itoa(i)+"]", w, maxWord); err != nil {
			return err
		}
	}
	if !isAbs(goos, c.Exec[0]) {
		return cfgErr("Exec[0]", "not an absolute path")
	}
	if goos == "windows" && strings.ContainsRune(c.Exec[0], '"') {
		return cfgErr("Exec[0]", `holds a '"'`)
	}
	for i, w := range c.Args {
		if err := checkText("Args["+strconv.Itoa(i)+"]", w, maxWord); err != nil {
			return err
		}
	}
	if goos == "windows" {
		// The SCM expands %VAR% in the image path, with no escape.
		for i, w := range append(append([]string(nil), c.Exec...), c.Args...) {
			if strings.ContainsRune(w, '%') {
				f := "Exec[" + strconv.Itoa(i) + "]"
				if i >= len(c.Exec) {
					f = "Args[" + strconv.Itoa(i-len(c.Exec)) + "]"
				}
				return cfgErr(f, "holds a '%', which the SCM would expand")
			}
		}
	}
	if err := checkScope(c.Scope); err != nil {
		return err
	}
	if c.Start != StartAuto && c.Start != StartManual {
		return cfgErr("Start", "unknown value "+strconv.Itoa(int(c.Start)))
	}
	if c.Restart < RestartOnFailure || c.Restart > RestartNever {
		return cfgErr("Restart", "unknown value "+strconv.Itoa(int(c.Restart)))
	}
	if c.RestartDelay < 0 || c.RestartDelay > MaxRestartDelay {
		return cfgErr("RestartDelay", "negative or longer than MaxRestartDelay")
	}
	seen := make(map[string]bool, len(c.Env))
	for i, e := range c.Env {
		f := "Env[" + strconv.Itoa(i) + "]"
		if err := checkText(f, e, maxWord); err != nil {
			return err
		}
		k, _, ok := strings.Cut(e, "=")
		if !ok {
			return cfgErr(f, "not KEY=value")
		}
		if !isEnvKey(k) {
			return cfgErr(f, "key must be ASCII letters, digits and '_', not starting with a digit")
		}
		ku := k
		if goos == "windows" {
			ku = strings.ToUpper(k) // Windows keys ignore case
		}
		if seen[ku] {
			return cfgErr(f, "key "+k+" given twice")
		}
		seen[ku] = true
	}
	if c.WorkingDir != "" {
		if err := checkText("WorkingDir", c.WorkingDir, maxWord); err != nil {
			return err
		}
		if !isAbs(goos, c.WorkingDir) {
			return cfgErr("WorkingDir", "not an absolute path")
		}
	}
	if err := checkAccount(c, goos); err != nil {
		return err
	}
	for i, l := range c.Listen {
		if err := checkListen("Listen["+strconv.Itoa(i)+"]", l); err != nil {
			return err
		}
	}
	if c.LogPath != "" {
		if err := checkText("LogPath", c.LogPath, maxWord); err != nil {
			return err
		}
		if !strings.HasPrefix(c.LogPath, "/") {
			return cfgErr("LogPath", "not an absolute path")
		}
	}
	for i, l := range c.Systemd {
		if err := checkSystemdLine("Systemd["+strconv.Itoa(i)+"]", l); err != nil {
			return err
		}
	}
	if goos == "darwin" && len(c.Listen) > 0 {
		if err := checkLaunchdListen(c); err != nil {
			return err
		}
	}
	for k := range c.Launchd {
		if err := checkText("Launchd["+strconv.Quote(k)+"]", k, maxName); err != nil {
			return err
		}
		if k == "" || launchdReserved[k] {
			return cfgErr("Launchd["+strconv.Quote(k)+"]", "key is set by the package")
		}
	}
	return nil
}

// checkLaunchdListen checks what launchd adds to the rules for Listen.
func checkLaunchdListen(c *Config) error {
	for i, l := range c.Listen {
		if l.Network != "unix" && l.Network != "unixgram" {
			continue
		}
		f := "Listen[" + strconv.Itoa(i) + "].Address"
		if strings.HasPrefix(l.Address, "@") {
			return cfgErr(f, "macOS has no abstract sockets")
		}
		if len(l.Address) > maxDarwinSocketPath {
			return cfgErr(f, "longer than 103 bytes, the macOS limit for a socket path")
		}
	}
	for i, e := range c.Env {
		if k, _, _ := strings.Cut(e, "="); k == launchdSocketsEnv {
			return cfgErr("Env["+strconv.Itoa(i)+"]", "key is set by the package for Listen")
		}
	}
	if _, ok := c.Launchd["Sockets"]; ok {
		return cfgErr(`Launchd["Sockets"]`, "key is set by the package for Listen")
	}
	return nil
}

func isEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// checkAccount checks Config.Account for the scope and goos.
func checkAccount(c *Config, goos string) error {
	a := c.Account
	if a == "" {
		return nil
	}
	if c.Scope != System {
		return cfgErr("Account", "only for System scope")
	}
	if goos == "windows" {
		if _, ok := windowsAccount(a, c.Name); !ok {
			return cfgErr("Account", `must be LocalSystem, NT AUTHORITY\LocalService, NT AUTHORITY\NetworkService or NT SERVICE\`+c.Name)
		}
		return nil
	}
	// A portable Unix user name: letters, digits, '.', '_', '-', not
	// starting with '-', at most 32 bytes.
	if len(a) > 32 {
		return cfgErr("Account", "user name longer than 32 bytes")
	}
	for i := 0; i < len(a); i++ {
		ch := a[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch == '_':
		case (ch >= '0' && ch <= '9') || ch == '.' || ch == '-':
			if i == 0 && ch == '-' {
				return cfgErr("Account", "not a user name")
			}
		default:
			return cfgErr("Account", "not a user name")
		}
	}
	return nil
}

// windowsAccount returns the SCM account name for a, and whether a is one
// of the accounts that need no password. Case is ignored, as Windows does.
func windowsAccount(a, name string) (string, bool) {
	switch strings.ToLower(a) {
	case "", "localsystem", `.\localsystem`:
		return "LocalSystem", true
	case `nt authority\localservice`:
		return `NT AUTHORITY\LocalService`, true
	case `nt authority\networkservice`:
		return `NT AUTHORITY\NetworkService`, true
	case strings.ToLower(`NT SERVICE\` + name):
		return `NT SERVICE\` + name, true
	}
	return "", false
}

var listenNetworks = map[string]string{
	"tcp": "ListenStream", "tcp4": "ListenStream", "tcp6": "ListenStream",
	"udp": "ListenDatagram", "udp4": "ListenDatagram", "udp6": "ListenDatagram",
	"unix": "ListenStream", "unixgram": "ListenDatagram",
}

func checkListen(f string, l Listen) error {
	if l.Name != "" {
		if err := checkName(f+".Name", l.Name); err != nil {
			return err
		}
	}
	if _, ok := listenNetworks[l.Network]; !ok {
		return cfgErr(f+".Network", "unknown network "+strconv.Quote(l.Network))
	}
	a := l.Address
	if err := checkText(f+".Address", a, 108); err != nil {
		return err
	}
	if strings.ContainsAny(a, " \t\\\"'%$") {
		return cfgErr(f+".Address", "holds a space, quote, backslash, '%' or '$'")
	}
	switch l.Network {
	case "unix", "unixgram":
		if strings.HasPrefix(a, "@") && len(a) > 1 {
			return nil
		}
		if !strings.HasPrefix(a, "/") || path.Clean(a) != a {
			return cfgErr(f+".Address", "not a clean absolute path or @name")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return cfgErr(f+".Address", "not host:port")
	}
	ip := net.ParseIP(host)
	if host != "" && ip == nil {
		return cfgErr(f+".Address", "host must be an IP address or empty")
	}
	if ip != nil {
		v4 := ip.To4() != nil
		if (v4 && strings.HasSuffix(l.Network, "6")) || (!v4 && strings.HasSuffix(l.Network, "4")) {
			return cfgErr(f+".Address", "address family does not match "+l.Network)
		}
	}
	if strings.Contains(host, "%") {
		return cfgErr(f+".Address", "zoned addresses are not supported")
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port {
		return cfgErr(f+".Address", "port must be 1 to 65535")
	}
	return nil
}

// systemdReserved are [Service] keys the unit writer sets itself, or that
// would change which program runs or what it starts with: another root,
// images or paths mounted over the program, an environment file, input
// from a file (keys starting with "Exec" are refused as well). Lines are
// trusted configuration otherwise; this list is not a sandbox.
var systemdReserved = map[string]bool{
	"Type": true, "Restart": true, "RestartSec": true, "User": true,
	"Group": true, "WorkingDirectory": true, "Environment": true,
	"EnvironmentFile": true, "PassEnvironment": true, "UnsetEnvironment": true,
	"NotifyAccess": true, "Sockets": true,
	"ReloadSignal":  true, // Run listens for SIGHUP, the default
	"RootDirectory": true, "RootImage": true, "RootImageOptions": true,
	"RootHash": true, "RootHashSignature": true, "RootVerity": true,
	"MountImages": true, "ExtensionImages": true, "ExtensionDirectories": true,
	"BindPaths": true, "BindReadOnlyPaths": true, "MountAPIVFS": true,
	"StandardInput": true, "StandardInputText": true, "StandardInputData": true,
}

// systemdFileValue lists keys whose "file:", "append:" and "truncate:"
// values name a file the manager opens as root.
var systemdFileValue = map[string]bool{"StandardOutput": true, "StandardError": true}

func checkSystemdLine(f, l string) error {
	if err := checkText(f, l, maxWord); err != nil {
		return err
	}
	if strings.HasSuffix(l, `\`) {
		return cfgErr(f, "ends in a backslash (a line continuation)")
	}
	k, _, ok := strings.Cut(l, "=")
	if !ok {
		return cfgErr(f, "not Key=value")
	}
	if k == "" {
		return cfgErr(f, "empty key")
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return cfgErr(f, "key must be ASCII letters and digits")
		}
	}
	if systemdReserved[k] || strings.HasPrefix(k, "Exec") {
		return cfgErr(f, "key "+k+" is set by the package or not allowed")
	}
	if v := l[len(k)+1:]; systemdFileValue[k] && strings.Contains(v, ":") && !strings.HasPrefix(v, "journal") {
		return cfgErr(f, "file and socket outputs are not allowed")
	}
	return nil
}

// launchdReserved are plist keys the job writer sets itself, or that
// would name another program.
var launchdReserved = map[string]bool{
	"Label": true, "Program": true, "ProgramArguments": true, "BundleProgram": true,
	"RunAtLoad": true, "KeepAlive": true, "ThrottleInterval": true,
	"EnvironmentVariables": true, "WorkingDirectory": true, "UserName": true,
	"GroupName": true, "StandardOutPath": true, "StandardErrorPath": true,
	"StandardInPath": true, "AssociatedBundleIdentifiers": true,
	"Disabled": true, "inetdCompatibility": true,
	"RootDirectory": true, // launchd would run another file than Exec[0]
}

// prepare copies c, fills Exec with this executable when it is empty, and
// validates the result for goos.
func prepare(c Config, goos string) (Config, error) {
	c.Exec = append([]string(nil), c.Exec...)
	c.Args = append([]string(nil), c.Args...)
	c.Env = append([]string(nil), c.Env...)
	c.Listen = append([]Listen(nil), c.Listen...)
	c.Systemd = append([]string(nil), c.Systemd...)
	if c.Launchd != nil {
		m := make(map[string]any, len(c.Launchd))
		for k, v := range c.Launchd {
			m[k] = v
		}
		c.Launchd = m
	}
	if len(c.Exec) == 0 {
		exe, err := selfExecutable(c.Scope)
		if err != nil {
			return c, cfgErr("Exec", "empty, and this executable is not known: "+err.Error())
		}
		c.Exec = []string{exe}
	}
	if c.RestartDelay == 0 {
		c.RestartDelay = DefaultRestartDelay
	}
	return c, validate(&c, goos)
}

// selfExecutable returns this program's path: for User scope the
// AppImage it runs from, if any, else os.Executable. A System install
// never uses APPIMAGE, which whoever started the elevated installer may
// have set.
func selfExecutable(scope Scope) (string, error) {
	if scope == User {
		return appimage.Executable()
	}
	return os.Executable()
}
