package xkb

import (
	"fmt"
	"strconv"
	"strings"
)

// Real modifier indices. Virtual modifiers follow from index 8 in the
// order the keymap declares them.
const (
	ModShift   = 0
	ModLock    = 1
	ModControl = 2
	ModMod1    = 3
	ModMod2    = 4
	ModMod3    = 5
	ModMod4    = 6
	ModMod5    = 7
)

var realModNames = [8]string{"Shift", "Lock", "Control", "Mod1", "Mod2", "Mod3", "Mod4", "Mod5"}

// Keymap is a parsed XKB keymap in the text format compositors send
// (xkb_keymap with xkb_keycodes, xkb_types, xkb_compatibility and
// xkb_symbols). It is immutable once parsed and safe for concurrent use.
type Keymap struct {
	mods    []string // modifier names by index
	mapping []uint32 // real modifier mask each modifier stands for

	types map[string]*keyType
	keys  map[uint32]*key // by XKB keycode

	keycodes   map[string]uint32 // key name to keycode, aliases included
	groupNames []string
	minKey     uint32
	maxKey     uint32
}

type keyType struct {
	name      string
	mods      uint32 // modifier indices
	entries   []typeEntry
	numLevels int
}

type typeEntry struct {
	mods     uint32
	level    int // 0-based
	preserve uint32
}

type key struct {
	name        string
	code        uint32
	groups      []keyGroup
	modmap      uint32 // real modifiers from modifier_map
	vmods       uint32 // explicit virtualMods
	hasVmods    bool
	repeat      int8 // -1 unset, 0 no, 1 yes
	outOfRange  groupPolicy
	redirect    int
	defaultType string
}

type keyGroup struct {
	typeName string
	explicit bool
	typ      *keyType
	levels   [][]Keysym
}

type groupPolicy uint8

const (
	groupWrap groupPolicy = iota
	groupClamp
	groupRedirect
)

// Interpret predicates.
const (
	predNoneOf = iota
	predAnyOfOrNone
	predAnyOf
	predAllOf
	predExactly
)

type interp struct {
	sym      Keysym
	any      bool
	pred     int
	mods     uint32 // real modifiers
	vmod     int    // -1 if none
	levelOne bool
}

// Parse parses keymap text.
func Parse(text string) (*Keymap, error) {
	toks, err := lex(text)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, km: &Keymap{
		types:    make(map[string]*keyType),
		keys:     make(map[uint32]*key),
		keycodes: make(map[string]uint32),
	}}
	p.km.mods = append(p.km.mods, realModNames[:]...)
	if err := p.keymap(); err != nil {
		return nil, err
	}
	if err := p.finish(); err != nil {
		return nil, err
	}
	return p.km, nil
}

type parser struct {
	toks []token
	pos  int
	km   *Keymap

	interps []interp
	pending []*key // keys by name before keycodes are known
	modmaps []modmapEntry
}

type modmapEntry struct {
	mod  int
	key  string // key name, or
	sym  Keysym // a keysym
	line int
}

type parseError struct {
	line int
	msg  string
}

func (e *parseError) Error() string { return fmt.Sprintf("xkb: line %d: %s", e.line, e.msg) }

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != tEOF {
		p.pos++
	}
	return t
}

func (p *parser) fail(format string, args ...any) error {
	return &parseError{p.peek().line, fmt.Sprintf(format, args...)}
}

func (p *parser) is(text string) bool {
	t := p.peek()
	return t.kind == tPunct && t.text == text
}

func (p *parser) accept(text string) bool {
	if p.is(text) {
		p.pos++
		return true
	}
	return false
}

func (p *parser) expect(text string) error {
	if !p.accept(text) {
		return p.fail("expected %q, found %s", text, p.peek())
	}
	return nil
}

func (p *parser) ident() (string, error) {
	t := p.next()
	if t.kind != tIdent {
		return "", &parseError{t.line, fmt.Sprintf("expected a name, found %s", t)}
	}
	return t.text, nil
}

// skipStatement skips to the ';' that ends the current statement.
func (p *parser) skipStatement() error {
	depth := 0
	for {
		t := p.next()
		switch {
		case t.kind == tEOF:
			return &parseError{t.line, "unexpected end of keymap"}
		case t.kind != tPunct:
		case t.text == "{" || t.text == "[" || t.text == "(":
			depth++
		case t.text == "}" || t.text == "]" || t.text == ")":
			depth--
			if depth < 0 {
				p.pos--
				return nil
			}
		case t.text == ";" && depth == 0:
			return nil
		}
	}
}

func (p *parser) keymap() error {
	for p.peek().kind == tIdent && p.peek().text != "xkb_keymap" {
		p.next() // flags such as "default"
	}
	if t := p.next(); t.kind != tIdent || t.text != "xkb_keymap" {
		return &parseError{t.line, "keymap must start with xkb_keymap"}
	}
	if p.peek().kind == tString {
		p.next()
	}
	if err := p.expect("{"); err != nil {
		return err
	}
	for !p.accept("}") {
		if p.peek().kind == tEOF {
			return p.fail("unexpected end of keymap")
		}
		if err := p.section(); err != nil {
			return err
		}
	}
	p.accept(";")
	return nil
}

func (p *parser) section() error {
	for p.peek().kind == tIdent && !strings.HasPrefix(p.peek().text, "xkb_") {
		p.next()
	}
	kind, err := p.ident()
	if err != nil {
		return err
	}
	if p.peek().kind == tString {
		p.next()
	}
	if err := p.expect("{"); err != nil {
		return err
	}
	var stmt func() error
	switch kind {
	case "xkb_keycodes":
		stmt = p.keycodesStmt
	case "xkb_types":
		stmt = p.typesStmt
	case "xkb_compatibility", "xkb_compatibility_map", "xkb_compat", "xkb_compat_map":
		stmt = p.compatStmt
	case "xkb_symbols":
		stmt = p.symbolsStmt
	default:
		stmt = p.skipStatement // xkb_geometry and anything unknown
	}
	for !p.accept("}") {
		if p.peek().kind == tEOF {
			return p.fail("unexpected end of %s", kind)
		}
		if p.accept(";") {
			continue
		}
		if err := stmt(); err != nil {
			return err
		}
	}
	p.accept(";")
	return nil
}

// --- keycodes ---

func (p *parser) keycodesStmt() error {
	t := p.peek()
	switch {
	case t.kind == tKeyName:
		p.next()
		if err := p.expect("="); err != nil {
			return err
		}
		n, err := p.number()
		if err != nil {
			return err
		}
		code := uint32(n)
		p.km.keycodes[t.text] = code
		if p.km.minKey == 0 || code < p.km.minKey {
			p.km.minKey = code
		}
		if code > p.km.maxKey {
			p.km.maxKey = code
		}
		return p.expect(";")
	case t.kind == tIdent && t.text == "alias":
		p.next()
		a := p.next()
		if err := p.expect("="); err != nil {
			return err
		}
		b := p.next()
		if a.kind != tKeyName || b.kind != tKeyName {
			return &parseError{a.line, "bad alias"}
		}
		if code, ok := p.km.keycodes[b.text]; ok {
			if _, dup := p.km.keycodes[a.text]; !dup {
				p.km.keycodes[a.text] = code
			}
		}
		return p.expect(";")
	}
	return p.skipStatement() // minimum, maximum, indicator
}

func (p *parser) number() (int64, error) {
	t := p.next()
	neg := false
	if t.kind == tPunct && t.text == "-" {
		neg = true
		t = p.next()
	}
	if t.kind != tNumber {
		return 0, &parseError{t.line, fmt.Sprintf("expected a number, found %s", t)}
	}
	v, err := strconv.ParseInt(t.text, 0, 64)
	if err != nil {
		return 0, &parseError{t.line, fmt.Sprintf("bad number %s", t.text)}
	}
	if neg {
		v = -v
	}
	return v, nil
}

// --- modifiers ---

func (p *parser) modIndex(name string) int {
	for i, m := range p.km.mods {
		if strings.EqualFold(m, name) {
			return i
		}
	}
	return -1
}

// virtualMods parses "virtual_modifiers A, B = Mod1, C;".
func (p *parser) virtualMods() error {
	for {
		name, err := p.ident()
		if err != nil {
			return err
		}
		idx := p.modIndex(name)
		if idx < 0 {
			if len(p.km.mods) >= 32 {
				return p.fail("too many modifiers")
			}
			p.km.mods = append(p.km.mods, name)
			idx = len(p.km.mods) - 1
		}
		if p.accept("=") {
			m, err := p.modMask()
			if err != nil {
				return err
			}
			for len(p.km.mapping) <= idx {
				p.km.mapping = append(p.km.mapping, 0)
			}
			p.km.mapping[idx] = p.realMask(m) | 1<<31 // flag: explicit
		}
		if !p.accept(",") {
			break
		}
	}
	return p.expect(";")
}

// modMask parses a modifier expression such as "Shift+LevelThree", "none",
// "all" or a number, returning a mask of modifier indices.
func (p *parser) modMask() (uint32, error) {
	var mask uint32
	for {
		t := p.next()
		switch t.kind {
		case tNumber:
			v, err := strconv.ParseUint(t.text, 0, 32)
			if err != nil {
				return 0, &parseError{t.line, "bad modifier mask"}
			}
			mask |= uint32(v)
		case tIdent:
			switch strings.ToLower(t.text) {
			case "none":
			case "all":
				mask = ^uint32(0)
			case "ctrl":
				mask |= 1 << ModControl
			default:
				idx := p.modIndex(t.text)
				if idx < 0 {
					if len(p.km.mods) >= 32 {
						return 0, &parseError{t.line, "too many modifiers"}
					}
					p.km.mods = append(p.km.mods, t.text)
					idx = len(p.km.mods) - 1
				}
				mask |= 1 << idx
			}
		default:
			return 0, &parseError{t.line, fmt.Sprintf("expected modifiers, found %s", t)}
		}
		if !p.accept("+") && !p.accept("|") {
			return mask, nil
		}
	}
}

// realMask keeps only real modifiers; virtual ones are resolved later.
func (p *parser) realMask(m uint32) uint32 { return m & 0xff }

// --- types ---

func (p *parser) typesStmt() error {
	t := p.peek()
	if t.kind == tIdent && t.text == "virtual_modifiers" {
		p.next()
		return p.virtualMods()
	}
	if t.kind != tIdent || t.text != "type" {
		return p.skipStatement()
	}
	p.next()
	nt := p.next()
	if nt.kind != tString {
		return &parseError{nt.line, "expected type name"}
	}
	kt := &keyType{name: nt.text, numLevels: 1}
	if err := p.expect("{"); err != nil {
		return err
	}
	for !p.accept("}") {
		if p.accept(";") {
			continue
		}
		field, err := p.ident()
		if err != nil {
			return err
		}
		var idx uint32
		if p.accept("[") {
			if idx, err = p.modMask(); err != nil {
				// level_name[1] uses a number, which modMask also accepts.
				return err
			}
			if err := p.expect("]"); err != nil {
				return err
			}
		}
		if err := p.expect("="); err != nil {
			return err
		}
		switch strings.ToLower(field) {
		case "modifiers":
			if kt.mods, err = p.modMask(); err != nil {
				return err
			}
		case "map":
			lvl, err := p.level()
			if err != nil {
				return err
			}
			p.setEntry(kt, idx, func(e *typeEntry) { e.level = lvl })
			if lvl+1 > kt.numLevels {
				kt.numLevels = lvl + 1
			}
		case "preserve":
			m, err := p.modMask()
			if err != nil {
				return err
			}
			p.setEntry(kt, idx, func(e *typeEntry) { e.preserve = m })
		default: // level_name and anything else
			if err := p.skipStatement(); err != nil {
				return err
			}
			continue
		}
		if err := p.expect(";"); err != nil {
			return err
		}
	}
	p.accept(";")
	p.km.types[kt.name] = kt
	return nil
}

func (p *parser) setEntry(kt *keyType, mods uint32, f func(*typeEntry)) {
	for i := range kt.entries {
		if kt.entries[i].mods == mods {
			f(&kt.entries[i])
			return
		}
	}
	kt.entries = append(kt.entries, typeEntry{mods: mods})
	f(&kt.entries[len(kt.entries)-1])
}

// level parses "Level3" or "3" and returns a 0-based level.
func (p *parser) level() (int, error) {
	t := p.next()
	s := t.text
	if t.kind == tIdent && len(s) > 5 && strings.EqualFold(s[:5], "level") {
		s = s[5:]
	} else if t.kind != tNumber {
		return 0, &parseError{t.line, fmt.Sprintf("expected a level, found %s", t)}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 64 {
		return 0, &parseError{t.line, fmt.Sprintf("bad level %s", t.text)}
	}
	return n - 1, nil
}

// --- compatibility ---

func (p *parser) compatStmt() error {
	t := p.peek()
	if t.kind == tIdent && t.text == "virtual_modifiers" {
		p.next()
		return p.virtualMods()
	}
	if t.kind != tIdent || t.text != "interpret" || p.toks[p.pos+1].kind == tPunct && p.toks[p.pos+1].text == "." {
		return p.skipStatement() // defaults, indicators, group maps
	}
	p.next()
	in := interp{pred: predAnyOfOrNone, mods: 0xff, vmod: -1}
	st := p.next()
	switch {
	case st.kind == tIdent && st.text == "Any":
		in.any = true
	case st.kind == tIdent || st.kind == tNumber:
		k, ok := keysymToken(st)
		if !ok {
			return p.skipStatement() // unknown keysym; ignore the interpret
		}
		in.sym = k
	default:
		return &parseError{st.line, "bad interpret"}
	}
	if p.accept("+") {
		if p.peek().kind == tIdent && p.toks[p.pos+1].kind == tPunct && p.toks[p.pos+1].text == "(" {
			name := strings.ToLower(p.next().text)
			p.next()
			switch name {
			case "noneof":
				in.pred = predNoneOf
			case "anyofornone":
				in.pred = predAnyOfOrNone
			case "anyof":
				in.pred = predAnyOf
			case "allof":
				in.pred = predAllOf
			case "exactly":
				in.pred = predExactly
			default:
				return p.fail("unknown predicate %s", name)
			}
			m, err := p.modMask()
			if err != nil {
				return err
			}
			in.mods = m & 0xff
			if err := p.expect(")"); err != nil {
				return err
			}
		} else {
			m, err := p.modMask()
			if err != nil {
				return err
			}
			in.pred, in.mods = predExactly, m&0xff
		}
	}
	if err := p.expect("{"); err != nil {
		return err
	}
	for !p.accept("}") {
		if p.accept(";") {
			continue
		}
		field, err := p.ident()
		if err != nil {
			return err
		}
		if p.accept("=") {
			switch strings.ToLower(field) {
			case "virtualmodifier", "virtualmod":
				name, err := p.ident()
				if err != nil {
					return err
				}
				in.vmod = p.modIndex(name)
				if err := p.expect(";"); err != nil {
					return err
				}
				continue
			case "usemodmapmods", "usemodmap":
				v, err := p.ident()
				if err != nil {
					return err
				}
				in.levelOne = strings.EqualFold(v, "level1") || strings.EqualFold(v, "levelone")
				if err := p.expect(";"); err != nil {
					return err
				}
				continue
			}
		}
		if err := p.skipStatement(); err != nil {
			return err
		}
	}
	p.accept(";")
	p.interps = append(p.interps, in)
	return nil
}

func keysymToken(t token) (Keysym, bool) {
	if t.kind == tNumber {
		v, err := strconv.ParseUint(t.text, 0, 32)
		if err != nil {
			return 0, false
		}
		if v < 10 && !strings.HasPrefix(t.text, "0x") {
			return Keysym('0' + v), true // digits name the digit keysyms
		}
		return Keysym(v), true
	}
	return KeysymFromName(t.text)
}

// --- symbols ---

func (p *parser) symbolsStmt() error {
	t := p.peek()
	if t.kind != tIdent {
		return p.skipStatement()
	}
	switch t.text {
	case "virtual_modifiers":
		p.next()
		return p.virtualMods()
	case "name":
		p.next()
		if !p.accept("[") {
			return p.skipStatement()
		}
		g, err := p.groupIndex()
		if err != nil {
			return err
		}
		if err := p.expect("]"); err != nil {
			return err
		}
		if err := p.expect("="); err != nil {
			return err
		}
		s := p.next()
		for len(p.km.groupNames) <= g {
			p.km.groupNames = append(p.km.groupNames, "")
		}
		p.km.groupNames[g] = s.text
		return p.expect(";")
	case "key":
		p.next()
		return p.keyStmt()
	case "modifier_map", "modmap", "mod_map":
		p.next()
		return p.modmapStmt()
	}
	return p.skipStatement()
}

func (p *parser) groupIndex() (int, error) {
	t := p.next()
	s := t.text
	if t.kind == tIdent && len(s) > 5 && strings.EqualFold(s[:5], "group") {
		s = s[5:]
	} else if t.kind != tNumber {
		return 0, &parseError{t.line, fmt.Sprintf("expected a group, found %s", t)}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 32 {
		return 0, &parseError{t.line, fmt.Sprintf("bad group %s", t.text)}
	}
	return n - 1, nil
}

func (p *parser) keyStmt() error {
	nt := p.next()
	if nt.kind != tKeyName {
		return &parseError{nt.line, "expected key name"}
	}
	k := &key{name: nt.text, repeat: -1}
	if err := p.expect("{"); err != nil {
		return err
	}
	implicit := 0
	grp := func(i int) *keyGroup {
		for len(k.groups) <= i {
			k.groups = append(k.groups, keyGroup{})
		}
		return &k.groups[i]
	}
	for !p.accept("}") {
		if p.accept(",") || p.accept(";") {
			continue
		}
		if p.is("[") {
			levels, err := p.symList()
			if err != nil {
				return err
			}
			grp(implicit).levels = levels
			implicit++
			continue
		}
		field, err := p.ident()
		if err != nil {
			return err
		}
		gi := -1
		if p.accept("[") {
			if gi, err = p.groupIndex(); err != nil {
				return err
			}
			if err := p.expect("]"); err != nil {
				return err
			}
		}
		if err := p.expect("="); err != nil {
			return err
		}
		switch strings.ToLower(field) {
		case "type":
			s := p.next()
			if s.kind != tString {
				return &parseError{s.line, "expected type name"}
			}
			if gi < 0 {
				k.defaultType = s.text // every group without its own type
			} else {
				g := grp(gi)
				g.typeName, g.explicit = s.text, true
			}
		case "symbols":
			if gi < 0 {
				gi = 0
			}
			levels, err := p.symList()
			if err != nil {
				return err
			}
			grp(gi).levels = levels
		case "vmods", "virtualmods", "virtualmodifiers":
			m, err := p.modMask()
			if err != nil {
				return err
			}
			k.vmods, k.hasVmods = m&^0xff, true
		case "repeat", "repeats", "repeating":
			v, err := p.ident()
			if err != nil {
				return err
			}
			switch strings.ToLower(v) {
			case "yes", "true", "on":
				k.repeat = 1
			case "no", "false", "off":
				k.repeat = 0
			}
		case "groupswrap", "wrapgroups":
			p.next()
			k.outOfRange = groupWrap
		case "groupsclamp", "clampgroups":
			p.next()
			k.outOfRange = groupClamp
		case "groupsredirect", "redirectgroups":
			g, err := p.groupIndex()
			if err != nil {
				return err
			}
			k.outOfRange, k.redirect = groupRedirect, g
		default: // actions, overlays, radio groups...
			if err := p.skipValue(); err != nil {
				return err
			}
		}
	}
	p.accept(";")
	p.pending = append(p.pending, k)
	return nil
}

// skipValue skips one value inside a key body, up to ',' or '}'.
func (p *parser) skipValue() error {
	depth := 0
	for {
		t := p.peek()
		if t.kind == tEOF {
			return p.fail("unexpected end of key")
		}
		if t.kind == tPunct {
			switch t.text {
			case "[", "(", "{":
				depth++
			case "]", ")":
				depth--
			case "}":
				if depth == 0 {
					return nil
				}
				depth--
			case ",":
				if depth == 0 {
					return nil
				}
			}
		}
		p.next()
	}
}

// symList parses "[ a, A, { b, c }, NoSymbol ]".
func (p *parser) symList() ([][]Keysym, error) {
	if err := p.expect("["); err != nil {
		return nil, err
	}
	var levels [][]Keysym
	for !p.accept("]") {
		if p.accept(",") {
			continue
		}
		if p.accept("{") {
			var syms []Keysym
			for !p.accept("}") {
				if p.accept(",") {
					continue
				}
				t := p.next()
				if t.kind == tEOF {
					return nil, p.fail("unexpected end of symbols")
				}
				if k, ok := keysymToken(t); ok && k != NoSymbol {
					syms = append(syms, k)
				}
			}
			levels = append(levels, syms)
			continue
		}
		t := p.next()
		if t.kind == tEOF {
			return nil, p.fail("unexpected end of symbols")
		}
		k, ok := keysymToken(t)
		if !ok || k == NoSymbol {
			levels = append(levels, nil)
		} else {
			levels = append(levels, []Keysym{k})
		}
	}
	return levels, nil
}

func (p *parser) modmapStmt() error {
	name, err := p.ident()
	if err != nil {
		return err
	}
	mod := -1
	for i, n := range realModNames {
		if strings.EqualFold(n, name) {
			mod = i
		}
	}
	if err := p.expect("{"); err != nil {
		return err
	}
	for !p.accept("}") {
		if p.accept(",") {
			continue
		}
		t := p.next()
		switch t.kind {
		case tKeyName:
			p.modmaps = append(p.modmaps, modmapEntry{mod: mod, key: t.text, line: t.line})
		case tIdent, tNumber:
			if k, ok := keysymToken(t); ok {
				p.modmaps = append(p.modmaps, modmapEntry{mod: mod, sym: k, line: t.line})
			}
		default:
			return &parseError{t.line, "bad modifier_map entry"}
		}
	}
	return p.expect(";")
}
