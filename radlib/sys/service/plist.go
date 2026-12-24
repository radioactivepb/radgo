package service

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path"
	"reflect"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// plistMarker is the XML comment that marks a launchd plist this package
// wrote. Install and Uninstall change only files that carry it.
const plistMarker = "<!-- Written by radgo sys/service (git.radon.win/radon/radgo/radlib/sys/service). Install replaces this file. -->"

// plistReloadMarker is the XML comment that notes Config.Reload in a
// plist: launchd has no key for it, and Reload must not send SIGHUP to a
// program that would end.
const plistReloadMarker = "<!-- Reload sends SIGHUP to this service. -->"

// hasPlistReload reports whether a plist this package wrote carries
// plistReloadMarker.
func hasPlistReload(b []byte) bool {
	i := bytes.Index(b, []byte("<plist"))
	return i >= 0 && hasPlistMarker(b) && bytes.Contains(b[:i], []byte(plistReloadMarker))
}

// hasPlistMarker reports whether a plist carries plistMarker before its
// <plist> element.
func hasPlistMarker(b []byte) bool {
	i := bytes.Index(b, []byte("<plist"))
	if i < 0 {
		return false
	}
	return bytes.Contains(b[:i], []byte(plistMarker))
}

// launchdJob returns the job dictionary for c. home is the user's home
// folder, for the default User log path.
func launchdJob(c *Config, home string) (map[string]any, error) {
	job := make(map[string]any, 12+len(c.Launchd))
	for k, v := range c.Launchd {
		if err := checkPlistValue("Launchd["+k+"]", reflect.ValueOf(v), 0); err != nil {
			return nil, err
		}
		job[k] = v
	}
	job["Label"] = c.Name
	job["ProgramArguments"] = append(append([]string(nil), c.Exec...), c.Args...)
	job["RunAtLoad"] = c.Start == StartAuto
	// launchd has no restart-on-failure that does not also start the
	// job at load (KeepAlive implies RunAtLoad), so a StartManual job
	// is not restarted.
	if c.Start == StartAuto {
		switch c.Restart {
		case RestartAlways:
			job["KeepAlive"] = true
		case RestartOnFailure:
			job["KeepAlive"] = map[string]any{"SuccessfulExit": false}
		}
	}
	job["ThrottleInterval"] = int64(math.Ceil(c.RestartDelay.Seconds()))
	env := make(map[string]any, len(c.Env)+1)
	for _, e := range c.Env {
		k, v, _ := strings.Cut(e, "=")
		env[k] = v
	}
	if len(c.Listen) > 0 {
		sockets, names := launchdSockets(c)
		job["Sockets"] = sockets
		env[launchdSocketsEnv] = strings.Join(names, ":")
	}
	if len(env) > 0 {
		job["EnvironmentVariables"] = env
	}
	if c.WorkingDir != "" {
		job["WorkingDirectory"] = c.WorkingDir
	}
	if c.Scope == System && c.Account != "" {
		job["UserName"] = c.Account
	}
	log := c.LogPath
	if log == "" {
		switch {
		case c.Scope == User:
			log = path.Join(home, "Library", "Logs", c.Name+".log")
		case c.Account == "":
			log = "/Library/Logs/" + c.Name + ".log"
		}
		// A daemon with an Account opens its log as that user, who
		// cannot write /Library/Logs: without a LogPath its output is
		// dropped.
	}
	if log != "" {
		job["StandardOutPath"] = log
		job["StandardErrorPath"] = log
	}
	if id := bundleIDFor(c.Exec[0]); id != "" {
		job["AssociatedBundleIdentifiers"] = []string{id}
	}
	return job, nil
}

// launchdSocketsEnv names the job's sockets to InheritedSockets: launchd
// hands a socket out by name only.
const launchdSocketsEnv = "RADGO_LAUNCHD_SOCKETS"

// maxDarwinSocketPath is the longest Unix socket path on macOS
// (sun_path less its NUL).
const maxDarwinSocketPath = 103

// loadsAtInstall says Install loads the job, so that its sockets listen
// from then on: one that starts on demand. launchd starts a job with a
// Unix socket as soon as it loads it ("setup unix domain socket", seen on
// macOS 27), so such a job waits for Start: Install does not start the
// program.
func loadsAtInstall(c *Config) bool {
	if c.Start != StartManual || len(c.Listen) == 0 {
		return false
	}
	for _, l := range c.Listen {
		if l.Network == "unix" || l.Network == "unixgram" {
			return false
		}
	}
	return true
}

// launchdSockets returns the Sockets dictionary for c.Listen and its
// keys, in the order they first appear.
func launchdSockets(c *Config) (map[string]any, []string) {
	lists := make(map[string][]any, 1)
	var names []string
	for _, l := range c.Listen {
		name := l.Name
		if name == "" {
			name = c.Name
		}
		if lists[name] == nil {
			names = append(names, name)
		}
		lists[name] = append(lists[name], launchdSocket(l))
	}
	sockets := make(map[string]any, len(lists))
	for name, l := range lists {
		sockets[name] = l
	}
	return sockets, names
}

// launchdSocket is one entry of a Sockets list. l has passed checkListen.
func launchdSocket(l Listen) map[string]any {
	s := map[string]any{"SockType": "stream"}
	if listenNetworks[l.Network] == "ListenDatagram" {
		s["SockType"] = "dgram"
	}
	if l.Network == "unix" || l.Network == "unixgram" {
		s["SockFamily"] = "Unix"
		s["SockPathName"] = l.Address
		// Everyone may connect, as with a systemd socket unit's default;
		// the folder's permissions say who reaches the path.
		s["SockPathMode"] = int64(0o666)
		return s
	}
	host, port, _ := net.SplitHostPort(l.Address)
	s["SockServiceName"] = port
	family := ""
	if host != "" {
		s["SockNodeName"] = host
		family = "IPv6"
		if net.ParseIP(host).To4() != nil {
			family = "IPv4"
		}
	}
	switch {
	case strings.HasSuffix(l.Network, "4"):
		family = "IPv4"
	case strings.HasSuffix(l.Network, "6"):
		family = "IPv6"
	}
	if family != "" {
		s["SockFamily"] = family // without it, launchd opens both
	}
	return s
}

// marshalJob writes the job as an XML plist with the marker comment.
func marshalJob(c *Config, home string) ([]byte, error) {
	job, err := launchdJob(c, home)
	if err != nil {
		return nil, err
	}
	b, err := plist.Marshal(job, plist.XML)
	if err != nil {
		return nil, fmt.Errorf("service: launchd job: %w", err)
	}
	i := bytes.Index(b, []byte("<plist"))
	if i < 0 {
		return nil, errors.New("service: launchd job: no <plist> element")
	}
	out := make([]byte, 0, len(b)+len(plistMarker)+len(plistReloadMarker)+2)
	out = append(out, b[:i]...)
	out = append(out, plistMarker+"\n"...)
	if c.Reload {
		out = append(out, plistReloadMarker+"\n"...)
	}
	return append(out, b[i:]...), nil
}

// checkPlistValue checks the strings in a Config.Launchd value, as
// validate checks the other fields.
func checkPlistValue(field string, v reflect.Value, depth int) error {
	if depth > 32 {
		return cfgErr(field, "nested too deep")
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return checkPlistValue(field, v.Elem(), depth+1)
	case reflect.String:
		return checkText(field, v.String(), maxWord)
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return nil // data
		}
		for i := 0; i < v.Len(); i++ {
			if err := checkPlistValue(field, v.Index(i), depth+1); err != nil {
				return err
			}
		}
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if err := checkPlistValue(field, it.Key(), depth+1); err != nil {
				return err
			}
			if err := checkPlistValue(field, it.Value(), depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// bundleIDFor returns the CFBundleIdentifier of the .app bundle that
// holds the program at p (".../X.app/Contents/MacOS/prog"), or "".
func bundleIDFor(p string) string {
	const inner = ".app/Contents/MacOS/"
	i := strings.Index(p, inner)
	if i < 0 {
		return ""
	}
	info := p[:i+len(".app")] + "/Contents/Info.plist"
	fi, err := os.Stat(info)
	if err != nil || fi.Size() > 1<<20 {
		return ""
	}
	b, err := os.ReadFile(info)
	if err != nil {
		return ""
	}
	var v struct {
		CFBundleIdentifier string `plist:"CFBundleIdentifier"`
	}
	if _, err := plist.Unmarshal(b, &v); err != nil {
		return ""
	}
	if checkText("CFBundleIdentifier", v.CFBundleIdentifier, maxName) != nil {
		return ""
	}
	return v.CFBundleIdentifier
}

// launchdExit decodes LastExitStatus, a wait status: the exit code, or
// 128 plus the signal number for a job a signal ended.
func launchdExit(status int) int {
	if sig := status & 0x7f; sig != 0 {
		return 128 + sig
	}
	return (status >> 8) & 0xff
}
