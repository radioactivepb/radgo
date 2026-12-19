package ssh

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Config is a parsed OpenSSH client configuration file (ssh_config(5),
// usually ~/.ssh/config). Look a host up with Lookup, or connect to it
// with DialHost.
//
// Only Host blocks and the keywords HostName, User, Port, IdentityFile,
// ProxyJump and Include are used; other keywords are skipped, and so are
// Match blocks (as if they never match). As in OpenSSH, the first value
// found for a keyword wins, except IdentityFile, which adds up. An
// Include inside a Host block applies only to that block's hosts, and the
// lines after it go on in that block.
type Config struct {
	blocks []configBlock
}

type configBlock struct {
	hostCond
	// outer are the conditions of the blocks that Include this block's
	// file, outermost first; the block applies only when they all do.
	outer []hostCond
	opts  []configOpt
}

// hostCond is the condition a Host or Match line sets.
type hostCond struct {
	patterns []string // lower-cased; "!" negates; nil for the lines before any Host
	match    bool     // a Match block: never applies
}

func (hc hostCond) applies(host string) bool {
	return !hc.match && (hc.patterns == nil || hostMatches(hc.patterns, host))
}

func (b *configBlock) applies(host string) bool {
	for _, o := range b.outer {
		if !o.applies(host) {
			return false
		}
	}
	return b.hostCond.applies(host)
}

type configOpt struct {
	key  string // lower-cased
	args []string
}

// Bounds for configuration input.
const (
	maxConfigSize  = 1 << 20 // bytes per file
	maxConfigDepth = 16      // nested Include
	maxConfigFiles = 256
)

// ParseConfig reads a configuration from r. Include lines are skipped,
// since there is no file to resolve them against; LoadConfig follows
// them.
func ParseConfig(r io.Reader) (*Config, error) {
	c := &Config{blocks: []configBlock{{}}}
	if err := c.parse(r, "", nil, nil); err != nil {
		return nil, err
	}
	return c, nil
}

// LoadConfig reads the configuration file at path and the files its
// Include lines name. Relative Include paths are taken from the folder
// of path (OpenSSH takes them from ~/.ssh for the user's file), and "~"
// is the home folder. A missing included file is skipped, as in OpenSSH.
func LoadConfig(path string) (*Config, error) {
	c := &Config{blocks: []configBlock{{}}}
	st := &includeState{dir: filepath.Dir(path)}
	if err := c.load(path, st, 0, nil); err != nil {
		return nil, err
	}
	return c, nil
}

type includeState struct {
	dir   string
	files int
}

// load reads path; outer are the conditions under which its lines apply
// (those of the blocks holding the Include lines that led here).
func (c *Config) load(path string, st *includeState, depth int, outer []hostCond) error {
	st.files++
	if st.files > maxConfigFiles {
		return fmt.Errorf("ssh: config: more than %d included files", maxConfigFiles)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return c.parse(f, path, outer, func(pattern string, outer []hostCond) error {
		if depth+1 > maxConfigDepth {
			return fmt.Errorf("ssh: config: Include nested deeper than %d", maxConfigDepth)
		}
		pattern = expandTilde(pattern)
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(st.dir, pattern)
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return fmt.Errorf("ssh: config: Include %q: %w", pattern, err)
		}
		for _, m := range matches {
			if err := c.load(m, st, depth+1, outer); err != nil {
				return err
			}
		}
		return nil
	})
}

// parse reads one file. As in OpenSSH, an Include is conditional on the
// block it sits in: every block of the included file also needs that
// block's condition (and the conditions outer to it), and after the
// Include the enclosing block continues, so lines after it apply under
// the enclosing condition, not under the included file's last Host.
func (c *Config) parse(r io.Reader, name string, outer []hostCond, include func(string, []hostCond) error) error {
	if name == "" {
		name = "config"
	}
	if len(outer) > 0 {
		// Lines before the included file's first Host apply under the
		// enclosing condition alone.
		c.blocks = append(c.blocks, configBlock{outer: outer})
	}
	sc := bufio.NewScanner(io.LimitReader(r, maxConfigSize+1))
	sc.Buffer(make([]byte, 0, 4096), maxConfigSize+1)
	size := 0
	for n := 1; sc.Scan(); n++ {
		size += len(sc.Bytes()) + 1
		if size > maxConfigSize {
			return fmt.Errorf("ssh: %s: larger than %d bytes", name, maxConfigSize)
		}
		key, args, err := splitConfigLine(sc.Text())
		if err != nil {
			return fmt.Errorf("ssh: %s:%d: %w", name, n, err)
		}
		if key == "" {
			continue
		}
		switch key {
		case "host":
			if len(args) == 0 {
				return fmt.Errorf("ssh: %s:%d: Host without a pattern", name, n)
			}
			for i := range args {
				args[i] = strings.ToLower(args[i])
			}
			c.blocks = append(c.blocks, configBlock{hostCond: hostCond{patterns: args}, outer: outer})
		case "match":
			c.blocks = append(c.blocks, configBlock{hostCond: hostCond{match: true}, outer: outer})
		case "include":
			if include == nil {
				continue
			}
			cur := c.blocks[len(c.blocks)-1]
			inner := outer
			if cur.match || cur.patterns != nil {
				inner = append(slices.Clip(outer), cur.hostCond)
			}
			for _, a := range args {
				if err := include(a, inner); err != nil {
					return err
				}
			}
			// The enclosing block goes on after the Include.
			c.blocks = append(c.blocks, configBlock{hostCond: cur.hostCond, outer: cur.outer})
		case "hostname", "user", "port", "identityfile", "proxyjump":
			if len(args) != 1 {
				return fmt.Errorf("ssh: %s:%d: %s takes one argument", name, n, key)
			}
			if key == "port" {
				if p, err := strconv.Atoi(args[0]); err != nil || p < 1 || p > 65535 {
					return fmt.Errorf("ssh: %s:%d: bad port %q", name, n, args[0])
				}
			}
			b := &c.blocks[len(c.blocks)-1]
			b.opts = append(b.opts, configOpt{key, args})
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("ssh: %s: %w", name, err)
	}
	return nil
}

// splitConfigLine splits "Keyword args", "Keyword=args" or
// "Keyword = args" into the lower-cased keyword and its arguments, which
// may be double-quoted. A blank or comment line gives "".
func splitConfigLine(line string) (string, []string, error) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil, nil
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return strings.ToLower(line), nil, nil
	}
	key := strings.ToLower(line[:i])
	rest := strings.TrimLeft(line[i:], " \t")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t")
	}
	var args []string
	for rest != "" {
		if rest[0] == '"' {
			j := strings.IndexByte(rest[1:], '"')
			if j < 0 {
				return "", nil, errors.New("unterminated quote")
			}
			args = append(args, rest[1:1+j])
			rest = rest[2+j:]
		} else {
			j := strings.IndexAny(rest, " \t")
			if j < 0 {
				j = len(rest)
			}
			args = append(args, rest[:j])
			rest = rest[j:]
		}
		rest = strings.TrimLeft(rest, " \t")
	}
	return key, args, nil
}

// HostConfig is the configuration for one host, as Lookup resolves it.
type HostConfig struct {
	Host     string // the name looked up
	HostName string // the real host name; Host when not set
	User     string // "" when not set: the caller picks (usually the local user)
	Port     int    // 22 when not set

	// IdentityFiles are the private key files to try, in order, with "~"
	// and the %d, %h, %p, %r, %u and %% tokens expanded.
	IdentityFiles []string

	// ProxyJump is the comma-separated list of jump hosts
	// ("[user@]host[:port]"), or "" for a direct connection.
	ProxyJump string
}

// Addr returns HostName and Port as "host:port".
func (h HostConfig) Addr() string {
	return net.JoinHostPort(h.HostName, strconv.Itoa(h.Port))
}

// Lookup returns the configuration for host, the name as typed after
// "ssh". Host patterns are matched case-insensitively, with * and ? and
// "!" negation. A nil Config gives the defaults.
func (c *Config) Lookup(host string) HostConfig {
	h := HostConfig{Host: host}
	var set [5]bool // hostname, user, port, proxyjump, identity files present
	var ids []string
	lhost := strings.ToLower(host)
	if c != nil {
		for _, b := range c.blocks {
			if !b.applies(lhost) {
				continue
			}
			for _, o := range b.opts {
				v := o.args[0]
				switch o.key {
				case "hostname":
					if !set[0] {
						h.HostName, set[0] = v, true
					}
				case "user":
					if !set[1] {
						h.User, set[1] = v, true
					}
				case "port":
					if !set[2] {
						h.Port, _ = strconv.Atoi(v)
						set[2] = true
					}
				case "proxyjump":
					if !set[3] {
						if strings.EqualFold(v, "none") {
							v = ""
						}
						h.ProxyJump, set[3] = v, true
					}
				case "identityfile":
					ids = append(ids, v)
				}
			}
		}
	}
	if h.HostName == "" {
		h.HostName = host
	} else {
		h.HostName = expandTokens(h.HostName, h, false)
	}
	if h.Port == 0 {
		h.Port = 22
	}
	for _, id := range ids {
		h.IdentityFiles = append(h.IdentityFiles, expandTokens(expandTilde(id), h, true))
	}
	return h
}

// hostMatches applies a Host line's patterns: a negated match rules the
// block out, else any positive match selects it.
func hostMatches(patterns []string, host string) bool {
	ok := false
	for _, p := range patterns {
		if neg, found := strings.CutPrefix(p, "!"); found {
			if wildMatch(neg, host) {
				return false
			}
		} else if wildMatch(p, host) {
			ok = true
		}
	}
	return ok
}

func expandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

// expandTokens expands ssh_config(5) tokens: %h, %% always, and with
// full also %d (home), %p, %r (remote user) and %u (local user). Unknown
// tokens are left as they are.
func expandTokens(s string, h HostConfig, full bool) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 == len(s) {
			sb.WriteByte(s[i])
			continue
		}
		i++
		switch c := s[i]; {
		case c == '%':
			sb.WriteByte('%')
		case c == 'h':
			if full {
				sb.WriteString(h.HostName)
			} else {
				sb.WriteString(h.Host)
			}
		case full && c == 'd':
			home, _ := os.UserHomeDir()
			sb.WriteString(home)
		case full && c == 'p':
			sb.WriteString(strconv.Itoa(h.Port))
		case full && c == 'r':
			sb.WriteString(h.User)
		case full && c == 'u':
			if u, err := user.Current(); err == nil {
				sb.WriteString(u.Username)
			}
		default:
			sb.WriteByte('%')
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// maxJumps bounds the jump hosts DialHost goes through, ProxyJump lines
// of jump hosts included, so a loop in the configuration ends.
const maxJumps = 8

// DialHost connects to host as "ssh host" would with conf: it looks up
// HostName, Port, User and ProxyJump in conf, and goes through the jump
// hosts first, each looked up in conf as well (the first jump host's own
// ProxyJump is followed too, up to 8 hops). clientConfig is called for
// each hop with its HostConfig and returns the ClientConfig to use: the
// user (HostConfig.User, or the local user when ""), the keys from
// IdentityFiles and the host key check. ctx bounds the whole dial.
// Closing the returned Client also closes the jump-host connections.
func DialHost(ctx context.Context, conf *Config, host string, clientConfig func(HostConfig) (*ClientConfig, error)) (*Client, error) {
	if clientConfig == nil {
		return nil, errors.New("ssh: DialHost needs a clientConfig function")
	}
	hops := 0
	return dialHop(ctx, conf, conf.Lookup(host), clientConfig, &hops)
}

func dialHop(ctx context.Context, conf *Config, h HostConfig, clientConfig func(HostConfig) (*ClientConfig, error), hops *int) (*Client, error) {
	cfg, err := clientConfig(h)
	if err != nil {
		return nil, err
	}
	if h.ProxyJump == "" {
		return Dial(ctx, "tcp", h.Addr(), cfg)
	}
	var prev *Client
	for i, spec := range strings.Split(h.ProxyJump, ",") {
		*hops++
		if *hops > maxJumps {
			if prev != nil {
				prev.Close()
			}
			return nil, fmt.Errorf("ssh: more than %d jump hosts", maxJumps)
		}
		jh, err := lookupJump(conf, strings.TrimSpace(spec))
		if err != nil {
			if prev != nil {
				prev.Close()
			}
			return nil, err
		}
		var next *Client
		if i == 0 {
			next, err = dialHop(ctx, conf, jh, clientConfig, hops)
		} else {
			jh.ProxyJump = ""
			next, err = dialThrough(ctx, prev, jh, clientConfig, nil)
		}
		if err != nil {
			if prev != nil {
				prev.Close()
			}
			return nil, err
		}
		prev = next
	}
	return dialThrough(ctx, prev, h, clientConfig, cfg)
}

// dialThrough connects to h through prev with cfg (nil: ask
// clientConfig); the new Client owns prev. On error prev is closed.
func dialThrough(ctx context.Context, prev *Client, h HostConfig, clientConfig func(HostConfig) (*ClientConfig, error), cfg *ClientConfig) (*Client, error) {
	if cfg == nil {
		var err error
		if cfg, err = clientConfig(h); err != nil {
			prev.Close()
			return nil, err
		}
	}
	next, err := prev.DialClient(ctx, h.Addr(), cfg)
	if err != nil {
		prev.Close()
		return nil, err
	}
	next.closers = append(next.closers, prev)
	return next, nil
}

// lookupJump resolves one ProxyJump entry, "[user@]host[:port]" or
// "ssh://[user@]host[:port]", against conf; the user and port given in
// the entry win over conf.
func lookupJump(conf *Config, spec string) (HostConfig, error) {
	s := strings.TrimPrefix(spec, "ssh://")
	userName := ""
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		userName, s = s[:i], s[i+1:]
	}
	host, port := s, 0
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return HostConfig{}, fmt.Errorf("ssh: bad ProxyJump entry %q", spec)
		}
		host, port = h, n
	} else if len(s) > 2 && s[0] == '[' && s[len(s)-1] == ']' {
		host = s[1 : len(s)-1] // "[::1]" with no port
	}
	if host == "" || strings.ContainsAny(host, "[]") {
		return HostConfig{}, fmt.Errorf("ssh: bad ProxyJump entry %q", spec)
	}
	h := conf.Lookup(host)
	if userName != "" {
		h.User = userName
	}
	if port != 0 {
		h.Port = port
	}
	return h, nil
}
