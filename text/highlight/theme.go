package highlight

import (
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// FontStyle is a set of font style flags.
type FontStyle uint8

// Font style flags; combine them with |.
const (
	Italic FontStyle = 1 << iota
	Bold
	Underline
	Strikethrough
)

// Style is how a token looks.
type Style struct {
	Foreground color.NRGBA
	Background color.NRGBA
	FontStyle  FontStyle
}

// A Theme maps scopes to styles with the rules of a TextMate or VS Code
// color theme: the most specific matching scope selector wins, and
// settings a rule leaves out fall back to the enclosing scopes. A Theme is
// safe for concurrent use.
type Theme struct {
	// Name is the theme's name, if it has one.
	Name string
	// Dark reports whether the theme says it is dark ("type": "dark"), or,
	// failing that, whether its background is dark.
	Dark bool
	// Colors holds the theme's UI colors ("editor.background",
	// "editor.lineHighlightBackground", ...) for VS Code themes.
	Colors map[string]color.NRGBA

	defaults Style
	root     *trieNode
	palette  []color.NRGBA

	defFont, defFg, defBg int

	mu    sync.Mutex
	cache map[string]Style
}

type trieRule struct {
	depth   int
	parents []string
	font    int // -1 not set
	fg, bg  int // 0 not set; else index into colors
}

type trieNode struct {
	main     trieRule
	withPars []trieRule
	children map[string]*trieNode
}

// ParseTheme reads a VS Code color theme (JSON with "tokenColors") or a
// TextMate theme (.tmTheme property list, or JSON with "settings").
// Arrays and objects nested more than 1000 deep are an error.
func ParseTheme(data []byte) (*Theme, error) {
	o, err := decodeAny(data)
	if err != nil {
		return nil, err
	}
	th := &Theme{Name: o.str("name"), Colors: map[string]color.NRGBA{}}
	settings, ok := o.get("tokenColors")
	if !ok {
		settings, _ = o.get("settings")
	}
	list, _ := settings.([]any)
	if _, isStr := settings.(string); isStr {
		return nil, errors.New("highlight: theme refers to another file for tokenColors")
	}
	if cs := o.obj("colors"); cs != nil {
		for _, k := range cs.keys {
			if c, ok := parseHex(toString(cs.vals[k])); ok {
				th.Colors[k] = c
			}
		}
	}
	rules := parseThemeRules(list)
	// Like VS Code and Shiki: the editor colors are the defaults unless a
	// rule without a scope sets them.
	hasDefault := false
	for _, r := range rules {
		if r.scope == "" {
			hasDefault = true
		}
	}
	if !hasDefault {
		def := parsedRule{scope: "", index: -1, font: -1}
		if c, ok := o.obj("colors").get("editor.foreground"); ok {
			def.fg = toString(c)
		}
		if c, ok := o.obj("colors").get("editor.background"); ok {
			def.bg = toString(c)
		}
		rules = append([]parsedRule{def}, rules...)
	}
	th.build(rules)
	switch o.str("type") {
	case "dark", "hc", "hcDark":
		th.Dark = true
	case "light", "hcLight":
	default:
		bg := th.defaults.Background
		th.Dark = int(bg.R)*299+int(bg.G)*587+int(bg.B)*114 < 128*1000
	}
	return th, nil
}

type parsedRule struct {
	scope   string
	parents []string // innermost first
	index   int
	font    int
	fg, bg  string
}

func parseThemeRules(list []any) []parsedRule {
	var out []parsedRule
	for i, e := range list {
		entry, ok := e.(*object)
		if !ok {
			continue
		}
		set := entry.obj("settings")
		if set == nil {
			continue
		}
		var scopes []string
		switch sc := entry.vals["scope"].(type) {
		case string:
			sc = strings.Trim(sc, ",")
			scopes = strings.Split(sc, ",")
		case []any:
			for _, x := range sc {
				scopes = append(scopes, toString(x))
			}
		default:
			scopes = []string{""}
		}
		font := -1
		if fs, ok := set.vals["fontStyle"].(string); ok {
			font = 0
			for _, seg := range strings.Split(fs, " ") {
				switch seg {
				case "italic":
					font |= int(Italic)
				case "bold":
					font |= int(Bold)
				case "underline":
					font |= int(Underline)
				case "strikethrough":
					font |= int(Strikethrough)
				}
			}
		}
		fg, bg := "", ""
		if s, ok := set.vals["foreground"].(string); ok && validHex(s) {
			fg = s
		}
		if s, ok := set.vals["background"].(string); ok && validHex(s) {
			bg = s
		}
		for _, sc := range scopes {
			segs := strings.Split(strings.TrimSpace(sc), " ")
			r := parsedRule{scope: segs[len(segs)-1], index: i, font: font, fg: fg, bg: bg}
			if len(segs) > 1 {
				r.parents = slices.Clone(segs[:len(segs)-1])
				slices.Reverse(r.parents)
			}
			out = append(out, r)
		}
	}
	return out
}

func validHex(s string) bool {
	if len(s) == 0 || s[0] != '#' {
		return false
	}
	switch len(s) {
	case 4, 5, 7, 9:
	default:
		return false
	}
	for _, c := range s[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func parseHex(s string) (color.NRGBA, bool) {
	if !validHex(s) {
		return color.NRGBA{}, false
	}
	h := s[1:]
	if len(h) <= 4 {
		var b strings.Builder
		for _, c := range h {
			b.WriteRune(c)
			b.WriteRune(c)
		}
		h = b.String()
	}
	v, _ := strconv.ParseUint(h, 16, 32)
	if len(h) == 6 {
		return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, true
	}
	return color.NRGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
}

func cmpStrs(a, b []string) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	for i := range a {
		if c := strings.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return 0
}

// build is vscode-textmate's resolveParsedThemeRules.
func (th *Theme) build(rules []parsedRule) {
	slices.SortStableFunc(rules, func(a, b parsedRule) int {
		if c := strings.Compare(a.scope, b.scope); c != 0 {
			return c
		}
		if c := cmpStrs(a.parents, b.parents); c != 0 {
			return c
		}
		return a.index - b.index
	})
	defFont := 0
	defFg, defBg := "#000000", "#ffffff"
	for len(rules) > 0 && rules[0].scope == "" {
		r := rules[0]
		rules = rules[1:]
		if r.font != -1 {
			defFont = r.font
		}
		if r.fg != "" {
			defFg = r.fg
		}
		if r.bg != "" {
			defBg = r.bg
		}
	}
	var colors []color.NRGBA
	ids := map[string]int{}
	colorID := func(s string) int {
		if s == "" {
			return 0
		}
		s = strings.ToUpper(s)
		if id, ok := ids[s]; ok {
			return id
		}
		c, _ := parseHex(s)
		colors = append(colors, c)
		ids[s] = len(colors) // ids start at 1
		return len(colors)
	}
	fgID, bgID := colorID(defFg), colorID(defBg)
	th.root = &trieNode{main: trieRule{font: -1}}
	for _, r := range rules {
		th.root.insert(0, r.scope, r.parents, r.font, colorID(r.fg), colorID(r.bg))
	}
	th.palette = colors
	th.defaults = Style{Foreground: th.color(fgID), Background: th.color(bgID), FontStyle: FontStyle(defFont)}
	th.defFont, th.defFg, th.defBg = defFont, fgID, bgID
}

func (th *Theme) color(id int) color.NRGBA {
	if id <= 0 || id > len(th.palette) {
		return color.NRGBA{}
	}
	return th.palette[id-1]
}

func (n *trieNode) insert(depth int, scope string, parents []string, font, fg, bg int) {
	if scope == "" {
		n.insertHere(depth, parents, font, fg, bg)
		return
	}
	head, tail, _ := strings.Cut(scope, ".")
	child := n.children[head]
	if child == nil {
		child = &trieNode{main: n.main, withPars: slices.Clone(n.withPars)}
		if n.children == nil {
			n.children = map[string]*trieNode{}
		}
		n.children[head] = child
	}
	child.insert(depth+1, tail, parents, font, fg, bg)
}

func (r *trieRule) overwrite(depth, font, fg, bg int) {
	if r.depth <= depth {
		r.depth = depth
	}
	if font != -1 {
		r.font = font
	}
	if fg != 0 {
		r.fg = fg
	}
	if bg != 0 {
		r.bg = bg
	}
}

func (n *trieNode) insertHere(depth int, parents []string, font, fg, bg int) {
	if parents == nil {
		n.main.overwrite(depth, font, fg, bg)
		return
	}
	for i := range n.withPars {
		if cmpStrs(n.withPars[i].parents, parents) == 0 {
			n.withPars[i].overwrite(depth, font, fg, bg)
			return
		}
	}
	if font == -1 {
		font = n.main.font
	}
	if fg == 0 {
		fg = n.main.fg
	}
	if bg == 0 {
		bg = n.main.bg
	}
	n.withPars = append(n.withPars, trieRule{depth: depth, parents: parents, font: font, fg: fg, bg: bg})
}

func (n *trieNode) match(scope string) []trieRule {
	if scope != "" {
		head, tail, _ := strings.Cut(scope, ".")
		if c := n.children[head]; c != nil {
			return c.match(tail)
		}
	}
	rules := append(slices.Clone(n.withPars), n.main)
	slices.SortStableFunc(rules, cmpSpecificity)
	return rules
}

func cmpSpecificity(a, b trieRule) int {
	if a.depth != b.depth {
		return b.depth - a.depth
	}
	ai, bi := 0, 0
	for {
		if ai < len(a.parents) && a.parents[ai] == ">" {
			ai++
		}
		if bi < len(b.parents) && b.parents[bi] == ">" {
			bi++
		}
		if ai >= len(a.parents) || bi >= len(b.parents) {
			break
		}
		if d := len(b.parents[bi]) - len(a.parents[ai]); d != 0 {
			return d
		}
		ai++
		bi++
	}
	return len(b.parents) - len(a.parents)
}

// parentsMatch reports whether the enclosing scopes (innermost first)
// satisfy a rule's parent selectors.
func parentsMatch(path []string, parents []string) bool {
	if len(parents) == 0 {
		return true
	}
	i := len(path) - 1
	for k := 0; k < len(parents); k++ {
		p := parents[k]
		must := false
		if p == ">" {
			if k == len(parents)-1 {
				return false
			}
			k++
			p = parents[k]
			must = true
		}
		for i >= 0 {
			if scopeMatches(path[i], p) || path[i] == p {
				break
			}
			if must {
				return false
			}
			i--
		}
		if i < 0 {
			return false
		}
		i--
	}
	return true
}

// matchPath returns the rule for the innermost scope of path, or nil.
func (th *Theme) matchPath(path []string) *trieRule {
	scope := path[len(path)-1]
	for _, r := range th.root.match(scope) {
		if parentsMatch(path[:len(path)-1], r.parents) {
			return &r
		}
	}
	return nil
}

// Style returns the style of a token with the given scopes (outermost
// first, as Token.Scopes has them).
func (th *Theme) Style(scopes []string) Style {
	key := strings.Join(scopes, " ")
	th.mu.Lock()
	if s, ok := th.cache[key]; ok {
		th.mu.Unlock()
		return s
	}
	th.mu.Unlock()
	font, fg, bg := th.defFont, th.defFg, th.defBg
	for i := range scopes {
		if r := th.matchPath(scopes[:i+1]); r != nil {
			if r.font != -1 {
				font = r.font
			}
			if r.fg != 0 {
				fg = r.fg
			}
			if r.bg != 0 {
				bg = r.bg
			}
		}
	}
	s := Style{Foreground: th.color(fg), Background: th.color(bg), FontStyle: FontStyle(font)}
	th.mu.Lock()
	if th.cache == nil {
		th.cache = map[string]Style{}
	}
	if len(th.cache) > 1<<16 {
		clear(th.cache)
	}
	th.cache[key] = s
	th.mu.Unlock()
	return s
}

// Default returns the style of text with no scope: the theme's foreground
// and background.
func (th *Theme) Default() Style { return th.defaults }

// Hex formats a color as #rrggbb, or #rrggbbaa when it is not opaque.
func Hex(c color.NRGBA) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}
