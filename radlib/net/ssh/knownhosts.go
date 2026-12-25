package ssh

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// KnownHosts holds parsed OpenSSH known_hosts files. Host names match
// case-insensitively, in plain and hashed (|1|) entries alike, as in OpenSSH.
type KnownHosts struct {
	entries []khEntry
}

type khEntry struct {
	patterns []string
	marker   string
	key      PublicKey
	file     string
	line     int
}

// KeyUnknownError means no key is recorded for the host.
type KeyUnknownError struct{ Host string }

// Error returns the error message.
func (e *KeyUnknownError) Error() string {
	return fmt.Sprintf("ssh: no host key for %s in known_hosts", e.Host)
}

// KeyMismatchError means keys are recorded for the host, but not the one it
// presented. That includes a key of a type not recorded for it. File and
// Line name a recorded key, one of the presented type if there is any.
type KeyMismatchError struct {
	Host string
	File string
	Line int
}

// Error returns the error message.
func (e *KeyMismatchError) Error() string {
	return fmt.Sprintf("ssh: host key for %s does not match the one in %s:%d", e.Host, e.File, e.Line)
}

// ErrKeyRevoked means the host key is marked @revoked.
var ErrKeyRevoked = errors.New("ssh: host key is revoked in known_hosts")

// LoadKnownHosts reads known_hosts files; missing files are skipped. A read
// error or a line over 1 MiB is an error.
func LoadKnownHosts(files ...string) (*KnownHosts, error) {
	k := &KnownHosts{}
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		n := 0
		for sc.Scan() {
			n++
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] == '#' {
				continue
			}
			f := strings.Fields(line)
			e := khEntry{file: fh.Name(), line: n}
			if strings.HasPrefix(f[0], "@") {
				e.marker = f[0]
				f = f[1:]
			}
			if len(f) < 3 {
				continue
			}
			key, err := ParseAuthorizedKey(f[1] + " " + f[2])
			if err != nil {
				continue // unsupported key types are ignored, as OpenSSH does
			}
			e.patterns = strings.Split(f[0], ",")
			e.key = key
			k.entries = append(k.entries, e)
		}
		err = sc.Err()
		fh.Close()
		if err != nil {
			// Fail closed: entries after the bad line (@revoked ones
			// too) would otherwise be dropped silently (#317).
			return nil, fmt.Errorf("ssh: %s: line %d: %w", f, n+1, err)
		}
	}
	return k, nil
}

func hostString(host string, port int) string {
	if port == 22 || port == 0 {
		return host
	}
	return "[" + host + "]:" + strconv.Itoa(port)
}

func matchHashed(p, host string) bool {
	parts := strings.Split(p, "|")
	if len(parts) != 4 || parts[1] != "1" {
		return false
	}
	salt, err1 := base64.StdEncoding.DecodeString(parts[2])
	want, err2 := base64.StdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	m := hmac.New(sha1.New, salt)
	m.Write([]byte(host))
	return hmac.Equal(m.Sum(nil), want)
}

// matches reports whether host (as built by hostString) matches e. Host names
// are case-insensitive: like OpenSSH, the name is lowercased before it is
// compared with a plain pattern or hashed for a |1| pattern.
func (e *khEntry) matches(host string) bool {
	host = strings.ToLower(host)
	ok := false
	for _, p := range e.patterns {
		neg := strings.HasPrefix(p, "!")
		p = strings.TrimPrefix(p, "!")
		var m bool
		if strings.HasPrefix(p, "|1|") {
			m = matchHashed(p, host)
		} else {
			m = wildMatch(strings.ToLower(p), host)
		}
		if m && neg {
			return false
		}
		ok = ok || m
	}
	return ok
}

// Keys returns the keys recorded for host:port.
func (k *KnownHosts) Keys(host string, port int) []PublicKey {
	hs := hostString(host, port)
	var out []PublicKey
	for i := range k.entries {
		e := &k.entries[i]
		if e.marker == "" && e.matches(hs) {
			out = append(out, e.key)
		}
	}
	return out
}

// Algorithms returns host key algorithms to prefer for host:port so that
// the server picks a key type that is recorded, or nil if none is. Set
// ClientConfig.HostKeyAlgorithms to it: a server that has several key types
// may otherwise present one that is not recorded, which Check refuses.
func (k *KnownHosts) Algorithms(host string, port int) []string {
	var algs []string
	add := func(a ...string) {
		for _, x := range a {
			if !contains(algs, x) {
				algs = append(algs, x)
			}
		}
	}
	for _, key := range k.Keys(host, port) {
		if key.Type() == "ssh-rsa" {
			add("rsa-sha2-512", "rsa-sha2-256")
		} else {
			add(key.Type())
		}
	}
	if len(algs) == 0 {
		return nil
	}
	add(DefaultHostKeyAlgorithms()...)
	return algs
}

// Check verifies key for host:port. It returns nil if the key is recorded,
// ErrKeyRevoked if it is marked @revoked, a *KeyMismatchError if only other
// keys are recorded for the host, whatever their type, and a
// *KeyUnknownError if none is.
func (k *KnownHosts) Check(host string, port int, key PublicKey) error {
	hs := hostString(host, port)
	blob := string(key.Marshal())
	var mismatch *khEntry
	found := false
	for i := range k.entries {
		e := &k.entries[i]
		if !e.matches(hs) {
			continue
		}
		same := string(e.key.Marshal()) == blob
		switch e.marker {
		case "@revoked":
			if same {
				return ErrKeyRevoked
			}
		case "":
			if same {
				found = true
			} else if mismatch == nil || mismatch.key.Type() != key.Type() && e.key.Type() == key.Type() {
				mismatch = e
			}
		}
	}
	if found {
		return nil
	}
	if mismatch != nil {
		return &KeyMismatchError{Host: hs, File: mismatch.file, Line: mismatch.line}
	}
	return &KeyUnknownError{Host: hs}
}

// KnownHostsLine renders a known_hosts line for host:port.
func KnownHostsLine(host string, port int, key PublicKey) string {
	return hostString(host, port) + " " + MarshalAuthorizedKey(key)
}

// wildMatch matches OpenSSH host patterns, where only * and ? are special.
func wildMatch(p, s string) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for i := len(s); i >= 0; i-- {
				if wildMatch(p[1:], s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
		default:
			if len(s) == 0 || s[0] != p[0] {
				return false
			}
		}
		p, s = p[1:], s[1:]
	}
	return len(s) == 0
}

// HostKeyCallback returns a ClientConfig.HostKeyCallback that checks the
// server's key with Check. The hostname it receives is NewClient's addr:
// "host:port", or a bare host for port 22. Set
// ClientConfig.HostKeyAlgorithms too, see Algorithms.
func (k *KnownHosts) HostKeyCallback() func(hostname string, remote net.Addr, key PublicKey) error {
	return func(hostname string, _ net.Addr, key PublicKey) error {
		host, port := hostname, 22
		if h, p, err := net.SplitHostPort(hostname); err == nil {
			host = h
			if n, err := strconv.Atoi(p); err == nil {
				port = n
			}
		}
		return k.Check(host, port, key)
	}
}
