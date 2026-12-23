// Package compose reads X11 Compose tables (the files behind dead keys and
// the Compose key) and runs the key sequences through them.
//
// # When to use it
//
// Apps should not import this package: package window already applies
// compose sequences to the text it delivers (TextEvent) on Wayland. Use it
// when working on that backend, or when a tool turns raw keysyms into text
// itself. Wayland sends no composed text, so this is done in the client. It
// handles plain sequences (<Multi_key> <o> <c> : "©"); lines with modifiers
// or other qualifiers are skipped. It does not choose keyboard layouts or
// input methods (package xkb gives the keysyms).
//
// # Quick start
//
// Load the user's table once, make a State per keyboard, and feed it
// the keysym of every key press that is not a modifier (Example has a
// runnable version):
//
//	t, err := compose.Load()
//	if err != nil {
//		return err // no table: use keys as they are
//	}
//	s := t.NewState()
//	switch r, text := s.Feed(sym); r {
//	case compose.Composed:
//		insert(text)
//	case compose.Composing, compose.Cancelled:
//		// swallow the key
//	case compose.Ignored:
//		// handle the key as usual
//	}
//
// A Table is not changed by Feed and may be shared once loaded; a State is
// for one goroutine at a time.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package compose

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
)

// Table is a compiled set of sequences.
type Table struct {
	root node
}

type node struct {
	next map[uint32]*node
	text string // set on a complete sequence
}

// Result is what a key did to a sequence.
type Result int

const (
	Ignored   Result = iota // not part of any sequence: handle the key as usual
	Composing               // a sequence is under way: swallow the key
	Composed                // a sequence finished: send the text instead
	Cancelled               // the key doesn't continue the sequence: swallow it
)

// State tracks a sequence being typed.
type State struct {
	t   *Table
	cur *node
}

// NewState starts with no sequence under way.
func (t *Table) NewState() *State { return &State{t: t} }

// Feed takes the keysym of a key press (not a modifier) and says what it
// did: Ignored (no sequence under way and the key starts none), Composing
// (inside a sequence: swallow the key), Composed (the sequence ended: the
// returned string is its text) or Cancelled (the key does not continue the
// sequence, which is dropped: swallow the key). The text is empty unless
// Composed. A nil State ignores every key.
func (s *State) Feed(sym uint32) (Result, string) {
	if s == nil || s.t == nil {
		return Ignored, ""
	}
	from := s.cur
	if from == nil {
		from = &s.t.root
	}
	n := from.next[sym]
	if n == nil {
		if s.cur == nil {
			return Ignored, ""
		}
		s.cur = nil
		return Cancelled, ""
	}
	if len(n.next) > 0 {
		s.cur = n
		return Composing, ""
	}
	s.cur = nil
	return Composed, n.text
}

// Active reports whether a sequence is under way.
func (s *State) Active() bool { return s != nil && s.cur != nil }

// Reset abandons any sequence under way, for example when the keyboard
// loses focus.
func (s *State) Reset() {
	if s != nil {
		s.cur = nil
	}
}

const systemDir = "/usr/share/X11/locale"

// Load reads the user's Compose file the way X11 and xkbcommon look for
// it: $XCOMPOSEFILE, ~/.XCompose, $XDG_CONFIG_HOME/XCompose, else the
// system table for the locale. The first existing file is used, with its
// include lines (a missing include is skipped). It returns an error when
// there is no system table for the locale, or when the file cannot be read;
// in the second case the Table holds what was read before the error. Run it
// once at start: it reads files.
func Load() (*Table, error) {
	t := &Table{}
	home, _ := os.UserHomeDir()
	var cands []string
	if f := os.Getenv("XCOMPOSEFILE"); f != "" {
		cands = append(cands, f)
	}
	if home != "" {
		cands = append(cands, filepath.Join(home, ".XCompose"))
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		cands = append(cands, filepath.Join(x, "XCompose"))
	} else if home != "" {
		cands = append(cands, filepath.Join(home, ".config", "XCompose"))
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return t, t.loadFile(c, 0)
		}
	}
	sys := SystemFile(locale())
	if sys == "" {
		return nil, errors.New("compose: no system Compose table for the locale")
	}
	return t, t.loadFile(sys, 0)
}

func locale() string {
	for _, v := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if l := os.Getenv(v); l != "" {
			return l
		}
	}
	return "C"
}

// SystemFile finds the system Compose file for a locale through
// compose.dir, falling back to the UTF-8 English table. It looks in
// /usr/share/X11/locale and uses the locale's UTF-8 table whatever the
// encoding in loc says ("de_DE.ISO-8859-1" finds de_DE.UTF-8). It returns
// "" when no table exists.
func SystemFile(loc string) string {
	tryLocale := func(name string) string {
		f, err := os.Open(filepath.Join(systemDir, "compose.dir"))
		if err != nil {
			return ""
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) == 2 && !strings.HasPrefix(fields[0], "#") && strings.TrimSuffix(fields[1], ":") == name {
				return filepath.Join(systemDir, strings.TrimSuffix(fields[0], ":"))
			}
		}
		return ""
	}
	// Go strings are UTF-8, so use the locale's UTF-8 table even
	// under a Latin-1 or C locale, whose tables would produce other bytes.
	// (compose.dir spells it en_US.UTF-8, while LANG often says en_US.utf8.)
	lang := loc
	if i := strings.IndexAny(lang, ".@"); i >= 0 {
		lang = lang[:i]
	}
	norm := lang + ".UTF-8"
	for _, l := range []string{norm, "en_US.UTF-8"} {
		if p := tryLocale(l); p != "" {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// Parse adds the sequences in r to the table, in the syntax of X11
// Compose files (<key> <key> : "text"). Later lines replace earlier ones
// for the same sequence. Lines it does not understand are skipped, not
// errors. include lines are followed, with %H, %L and %S expanded (a
// relative path is opened relative to the working directory) and a missing
// include ignored. The error is the read error of r, or a line over 1 MiB.
func (t *Table) Parse(r io.Reader) error { return t.parse(r, 0) }

func (t *Table) loadFile(path string, depth int) error {
	if depth > 8 {
		return fmt.Errorf("compose: includes nested too deep at %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return t.parse(f, depth)
}

func (t *Table) parse(r io.Reader, depth int) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "include") {
			arg, err := quoted(strings.TrimSpace(line[len("include"):]))
			if err == nil {
				if p := expand(arg); p != "" {
					// A missing include is not fatal, as in libX11.
					t.loadFile(p, depth+1)
				}
			}
			continue
		}
		lhs, rhs, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		seq, ok := parseSeq(lhs)
		if !ok || len(seq) == 0 {
			continue
		}
		text, ok := parseResult(rhs)
		if !ok {
			continue
		}
		t.add(seq, text)
	}
	return sc.Err()
}

func (t *Table) add(seq []uint32, text string) {
	n := &t.root
	for _, sym := range seq {
		if n.next == nil {
			n.next = map[uint32]*node{}
		}
		c := n.next[sym]
		if c == nil {
			c = &node{}
			n.next[sym] = c
		}
		n = c
	}
	// A later line wins; it also replaces longer sequences through here.
	n.next, n.text = nil, text
}

// parseSeq reads "<Multi_key> <a> <e>". Lines with modifiers or other
// qualifiers are skipped, since nothing common uses them.
func parseSeq(s string) ([]uint32, bool) {
	var seq []uint32
	for _, tok := range strings.Fields(s) {
		if len(tok) < 3 || tok[0] != '<' || tok[len(tok)-1] != '>' {
			return nil, false
		}
		sym := xkb.KeysymFromName(tok[1 : len(tok)-1])
		if sym == 0 {
			return nil, false
		}
		seq = append(seq, sym)
	}
	return seq, true
}

// parseResult reads `"text" keysym` or just `keysym`, keeping the text.
func parseResult(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		text, err := quoted(s)
		return text, err == nil && text != ""
	}
	name := strings.Fields(s)
	if len(name) == 0 {
		return "", false
	}
	r := xkb.Rune(xkb.KeysymFromName(name[0]))
	if r == 0 {
		return "", false
	}
	return string(r), true
}

// quoted decodes the leading C-style string in s.
func quoted(s string) (string, error) {
	if !strings.HasPrefix(s, `"`) {
		return "", errors.New("compose: not a string")
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return b.String(), nil
		case c == '\\' && i+1 < len(s):
			i++
			switch e := s[i]; {
			case e == 'n':
				b.WriteByte('\n')
			case e == 'r':
				b.WriteByte('\r')
			case e == 't':
				b.WriteByte('\t')
			case e == 'x' || e == 'X':
				j := i + 1
				for j < len(s) && j < i+3 && isHex(s[j]) {
					j++
				}
				v, _ := strconv.ParseUint(s[i+1:j], 16, 8)
				b.WriteByte(byte(v))
				i = j - 1
			case e >= '0' && e <= '7':
				j := i
				for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
					j++
				}
				v, _ := strconv.ParseUint(s[i:j], 8, 8)
				b.WriteByte(byte(v))
				i = j - 1
			default:
				b.WriteByte(e)
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", errors.New("compose: unterminated string")
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// expand resolves %H (home), %L (the locale's system table) and %S (the
// system directory) in an include path.
func expand(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '%' || i+1 == len(p) {
			b.WriteByte(p[i])
			continue
		}
		i++
		switch p[i] {
		case 'H':
			home, _ := os.UserHomeDir()
			b.WriteString(home)
		case 'L':
			sys := SystemFile(locale())
			if sys == "" {
				return ""
			}
			b.WriteString(sys)
		case 'S':
			b.WriteString(systemDir)
		case '%':
			b.WriteByte('%')
		default:
			return ""
		}
	}
	return b.String()
}
