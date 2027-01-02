package highlight

import (
	"errors"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/highlight/internal/lazyhook"
	"git.radon.win/radon/radgo/radlib/text/regex"
)

// ErrNoGrammar is returned by Registry.Grammar for a scope name that was
// never added.
var ErrNoGrammar = errors.New("highlight: no grammar for scope")

// A Registry holds TextMate grammars by scope name, resolves references
// between them (a Markdown grammar embedding "source.go", say), and
// compiles each on first use. A Registry and its Grammars are safe for
// concurrent use.
type Registry struct {
	mu         sync.Mutex
	raws       map[string]*rawGrammar
	order      []string
	injectTo   map[string][]string
	fileTypes  map[string][]string // added with AddFileTypes
	grammars   map[string]*Grammar
	regexps    map[string]*regex.Regexp
	badRegexps []string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		raws:      map[string]*rawGrammar{},
		injectTo:  map[string][]string{},
		fileTypes: map[string][]string{},
		grammars:  map[string]*Grammar{},
		regexps:   map[string]*regex.Regexp{},
	}
}

// Add adds a grammar from its JSON (.tmLanguage.json) or XML property
// list (.tmLanguage) source and returns its scope name. A grammar with the
// same scope name replaces the old one for grammars compiled afterwards.
// An "injectTo" list in the grammar registers it as an injection, as
// AddInjection does. Arrays and objects nested more than 1000 deep are
// an error.
func (r *Registry) Add(data []byte) (scopeName string, err error) {
	g, err := parseGrammar(data)
	if err != nil {
		return "", err
	}
	r.add(g)
	return g.scopeName, nil
}

func (r *Registry) add(g *rawGrammar) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.raws[g.scopeName]; !ok {
		r.order = append(r.order, g.scopeName)
	}
	r.raws[g.scopeName] = g
	delete(r.grammars, g.scopeName)
	for _, t := range g.injectTo {
		r.addInjectionLocked(t, g.scopeName)
	}
}

func init() {
	lazyhook.Add = func(registry any, g lazyhook.Grammar) {
		registry.(*Registry).add(&rawGrammar{scopeName: g.Scope, firstLineMatch: g.FirstLine, fileTypes: g.FileTypes, source: g.Source})
	}
}

// parsed returns the grammar for a scope name, nil for none, and parses it
// first where that is still to do. r.mu is held.
func (r *Registry) parsed(scope string) *rawGrammar {
	g := r.raws[scope]
	if g == nil || g.source == nil {
		return g
	}
	data, err := g.source()
	if err == nil {
		g, err = parseGrammar(data)
	}
	if err != nil {
		panic("highlight: grammar for " + scope + ": " + err.Error())
	}
	r.raws[scope] = g
	return g
}

// AddInjection makes the grammar with scope name injector inject its
// rules, where its injectionSelector matches, into grammars whose scope
// name is target. This is what a VS Code extension's "injectTo" declares.
func (r *Registry) AddInjection(target, injector string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addInjectionLocked(target, injector)
}

// AddFileTypes makes ForFile choose the grammar with the given scope name
// for files with these extensions ("go", without the dot) or whole names
// ("Makefile"), on top of the grammar's own fileTypes. VS Code's grammars
// leave fileTypes out (their extensions are in the extension's
// package.json), so this is how to hook them up.
func (r *Registry) AddFileTypes(scopeName string, types ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range types {
		t = strings.TrimPrefix(t, ".")
		if !slices.Contains(r.fileTypes[scopeName], t) {
			r.fileTypes[scopeName] = append(r.fileTypes[scopeName], t)
		}
	}
}

func (r *Registry) addInjectionLocked(target, injector string) {
	if !slices.Contains(r.injectTo[target], injector) {
		r.injectTo[target] = append(r.injectTo[target], injector)
		delete(r.grammars, target)
	}
}

// Scopes returns the scope names of every grammar added, in order.
func (r *Registry) Scopes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.order)
}

func (r *Registry) lookup(scope string) *rawGrammar {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.parsed(scope)
}

// Grammar returns the compiled grammar for a scope name.
func (r *Registry) Grammar(scopeName string) (*Grammar, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.grammars[scopeName]; g != nil {
		return g, nil
	}
	raw := r.parsed(scopeName)
	if raw == nil {
		return nil, ErrNoGrammar
	}
	g := &Grammar{reg: r, raw: raw, injectors: slices.Clone(r.injectTo[scopeName])}
	r.grammars[scopeName] = g
	return g, nil
}

// ForFile returns the grammar for a file, chosen by the grammars'
// fileTypes and those added with AddFileTypes (an extension such as "go",
// or a whole name such as "Makefile"; the longest match wins) and, failing
// that, by their firstLineMatch against
// firstLine (a "#!/bin/sh" line, say). It returns nil if none fits.
func (r *Registry) ForFile(name, firstLine string) *Grammar {
	r.mu.Lock()
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	best, bestLen := "", -1
	for _, s := range r.order {
		for _, ft := range slices.Concat(r.raws[s].fileTypes, r.fileTypes[s]) {
			if (base == ft || strings.HasSuffix(base, "."+ft)) && len(ft) > bestLen {
				best, bestLen = s, len(ft)
			}
		}
	}
	var flm []string
	if best == "" && firstLine != "" {
		for _, s := range r.order {
			if r.raws[s].firstLineMatch != "" {
				flm = append(flm, s)
			}
		}
	}
	r.mu.Unlock()
	for _, s := range flm {
		re := r.compile(r.lookup(s).firstLineMatch)
		if re != nil && re.MatchString(firstLine) {
			best = s
			break
		}
	}
	if best == "" {
		return nil
	}
	g, _ := r.Grammar(best)
	return g
}

// Errors lists regular expressions in the grammars that failed to compile
// (with the reason). Rules using them never match; a well-formed grammar
// that vscode-textmate accepts has none.
func (r *Registry) Errors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.badRegexps)
}

// A Grammar tokenizes text line by line into scopes such as
// "keyword.control.go" or "string.quoted.double.go", with the semantics of
// vscode-textmate, the engine of Visual Studio Code. Get one from a
// Registry.
type Grammar struct {
	reg       *Registry
	raw       *rawGrammar
	injectors []string

	once       sync.Once
	root       *grammarInst
	rules      []*rule
	ids        map[ruleKey]int
	included   map[string]*grammarInst
	rootID     int
	injections []injection
}

type injection struct {
	matcher  func([]string) bool
	priority int
	ruleID   int
}

// ScopeName returns the grammar's scope name, such as "source.go".
func (g *Grammar) ScopeName() string { return g.raw.scopeName }

// Name returns the grammar's display name, such as "Go", if it has one.
func (g *Grammar) Name() string { return g.raw.name }

func (g *Grammar) init() {
	g.once.Do(func() {
		g.rules = []*rule{nil} // rule ids start at 1
		g.ids = map[ruleKey]int{}
		g.included = map[string]*grammarInst{}
		g.root = g.newInst(g.raw, nil)
		g.rootID = g.ruleID(g.root.self, repo{g.root, g.root.repo})
		// Injections: the grammar's own, then those of injector grammars.
		for _, inj := range g.raw.injections {
			id := g.ruleID(inj.rule, repo{g.root, g.root.repo})
			for _, m := range parseSelector(inj.selector) {
				g.injections = append(g.injections, injection{m.match, m.priority, id})
			}
		}
		for _, s := range g.injectors {
			ext := g.external(s, repo{})
			if ext == nil || ext.raw.injectionSelector == "" {
				continue
			}
			desc := &rawRule{patterns: ext.raw.patterns, hasPatterns: ext.raw.patterns != nil,
				repository: ext.raw.repository, name: ext.raw.name}
			id := g.ruleID(desc, repo{ext, ext.repo})
			for _, m := range parseSelector(ext.raw.injectionSelector) {
				g.injections = append(g.injections, injection{m.match, m.priority, id})
			}
		}
		sort.SliceStable(g.injections, func(i, j int) bool { return g.injections[i].priority < g.injections[j].priority })
	})
}

// A Token is a run of a line with the same scopes. Start and End are byte
// offsets into the line. Scopes run from the grammar's scope name to the
// innermost scope; the slice is shared and must not be modified. Text
// nested more than 128 scopes deep keeps the innermost 128.
type Token struct {
	Start, End int
	Scopes     []string
}

// maxScopes is the most scope names a token carries. Real grammars nest
// a few dozen deep; text such as ten thousand open brackets nests without
// limit, and a full copy of the names at every level would take memory
// quadratic in the depth. Past this depth the outermost names are left
// out.
const maxScopes = 128

// scopeList is an immutable stack of scope names.
type scopeList struct {
	parent *scopeList
	depth  int      // names from the root, this one included
	names  []string // the innermost maxScopes names, this one last
}

func (s *scopeList) push(path string) *scopeList {
	if path == "" {
		return s
	}
	cur := s
	for _, name := range strings.Split(path, " ") {
		var base []string
		depth := 1
		if cur != nil {
			base = cur.names
			depth = cur.depth + 1
		}
		if len(base) == maxScopes {
			base = base[1:]
		}
		names := make([]string, len(base)+1)
		copy(names, base)
		names[len(base)] = name
		cur = &scopeList{parent: cur, depth: depth, names: names}
	}
	return cur
}

func (s *scopeList) scopes() []string {
	if s == nil {
		return nil
	}
	return s.names
}

func scopeListEqual(a, b *scopeList) bool {
	for {
		if a == b {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		if a.names[len(a.names)-1] != b.names[len(b.names)-1] || a.depth != b.depth {
			return false
		}
		a, b = a.parent, b.parent
	}
}

// A State is the tokenizer's state at the end of a line: the stack of open
// rules. Pass it to TokenizeLine for the next line. States are immutable
// and may be kept, compared and shared between goroutines. A nil *State is
// the state before the first line.
type State struct {
	parent           *State
	ruleID           int
	enterPos         int
	anchorPos        int
	tag              *tokenizer // positions are only valid during this tokenize call
	beginCapturedEOL bool
	endRule          string
	hasEndRule       bool
	names, content   *scopeList
	depth            int
}

func (s *State) push(t *tokenizer, ruleID, enterPos, anchorPos int, eol bool, endRule string, hasEnd bool, names, content *scopeList) *State {
	return &State{parent: s, ruleID: ruleID, enterPos: enterPos, anchorPos: anchorPos, tag: t,
		beginCapturedEOL: eol, endRule: endRule, hasEndRule: hasEnd, names: names, content: content, depth: s.depth + 1}
}

func (s *State) getEnterPos(t *tokenizer) int {
	if s.tag != t {
		return -1
	}
	return s.enterPos
}

func (s *State) getAnchorPos(t *tokenizer) int {
	if s.tag != t {
		return -1
	}
	return s.anchorPos
}

func (s *State) withContent(c *scopeList) *State {
	if s.content == c {
		return s
	}
	n := *s
	n.content = c
	return &n
}

func (s *State) withEndRule(e string) *State {
	if s.hasEndRule && s.endRule == e {
		return s
	}
	n := *s
	n.endRule, n.hasEndRule = e, true
	return &n
}

func (s *State) safePop() *State {
	if s.parent != nil {
		return s.parent
	}
	return s
}

func (s *State) hasSameRuleAs(t *tokenizer, other *State) bool {
	for el := s; el != nil && el.getEnterPos(t) == other.getEnterPos(t); el = el.parent {
		if el.ruleID == other.ruleID {
			return true
		}
	}
	return false
}

// Equal reports whether two states would tokenize the following lines the
// same way. Incremental highlighters stop re-tokenizing once the state at
// the end of a line equals the one they had before an edit.
func (s *State) Equal(o *State) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil {
		return false
	}
	for a, b := s, o; ; a, b = a.parent, b.parent {
		if a == b {
			break
		}
		if a == nil || b == nil || a.depth != b.depth || a.ruleID != b.ruleID ||
			a.endRule != b.endRule || a.hasEndRule != b.hasEndRule {
			return false
		}
	}
	return scopeListEqual(s.content, o.content)
}

// Scopes returns the scopes open at the end of the line the state follows.
func (s *State) Scopes() []string {
	if s == nil {
		return nil
	}
	return s.content.scopes()
}

// lineText is a line as UTF-16 with a trailing "\n", plus the search
// cache of its scanners.
type lineText struct {
	u     []uint16
	cache map[*scanner]*scanCache
}

type tok16 struct {
	start, end int
	sc         *scopeList
}

type tokenizer struct {
	g    *Grammar
	toks []tok16
	last int
	// capDepth counts nested capture re-tokenizations; past
	// maxCaptureDepth a capture only gets its scope name, so a capture
	// whose patterns match its own text again ($self) ends.
	capDepth int
	// capBudget is how many more re-tokenizations the line may do, so
	// several such captures cannot branch exponentially.
	capBudget int
	// steps is what is left of the line's regex step budget when limited
	// is set. Once the searches need more than is left, stopped is set
	// and the last search and every later one on the line find nothing.
	steps   int
	limited bool
	stopped bool
	// used counts the steps of the line's searches, for tests.
	used int
}

const maxCaptureDepth = 64

func (t *tokenizer) produce(sc *scopeList, end int) {
	if t.last >= end {
		return
	}
	t.toks = append(t.toks, tok16{t.last, end, sc})
	t.last = end
}

// TokenizeLine tokenizes one line (without its line terminator) that
// follows state prev (nil for the first line), and returns its tokens and
// the state after it.
//
// A line longer than DefaultMaxLineLength bytes is not tokenized: it
// comes back as one token with the scopes open at its start (the
// grammar's scope name after a nil state), and the state returned is
// prev. Tokenizing is quadratic in the line length for many grammars, so
// one long line (minified code) would otherwise stall the caller. A
// Highlighter with a negative MaxLineLength tokenizes lines of any
// length, for trusted text.
//
// The regular expression searches of a line share a budget of
// DefaultMaxLineSteps steps, which ordinary source lines stay far below
// but a grammar rule whose lookahead reads to the end of the line for
// every token can reach well under the length limit. When the budget
// runs out, the rest of the line is one token with the scopes open at
// that point, and the state returned is prev, as for an over-long line.
func (g *Grammar) TokenizeLine(line string, prev *State) ([]Token, *State) {
	if len(line) > DefaultMaxLineLength {
		return g.plainLine(line, prev), prev
	}
	return g.tokenizeLine(line, prev, DefaultMaxLineSteps)
}

// plainLine is the token list of a line that is too long to tokenize:
// one token with the scopes open after prev.
func (g *Grammar) plainLine(line string, prev *State) []Token {
	scopes := []string{g.ScopeName()}
	if prev != nil {
		scopes = prev.Scopes()
	}
	return []Token{{0, len(line), scopes}}
}

// tokenizeLine is TokenizeLine for a line of any length, with a budget
// of maxSteps regex steps (zero for none).
func (g *Grammar) tokenizeLine(line string, prev *State, maxSteps int) ([]Token, *State) {
	toks, st, _ := g.tokenizeLineSteps(line, prev, maxSteps)
	return toks, st
}

// tokenizeLineSteps is tokenizeLine that also returns the steps the
// line's searches took.
func (g *Grammar) tokenizeLineSteps(line string, prev *State, maxSteps int) ([]Token, *State, int) {
	g.init()
	t := &tokenizer{g: g, capBudget: 4096 + 16*len(line), steps: maxSteps, limited: maxSteps > 0}
	start := prev
	isFirst := prev == nil
	if prev == nil {
		rootName := g.rules[g.rootID].getName(nil, nil)
		if rootName == "" {
			rootName = "unknown"
		}
		sl := (*scopeList)(nil).push(rootName)
		prev = &State{ruleID: g.rootID, enterPos: -1, anchorPos: -1, names: sl, content: sl, depth: 1}
	}
	u, idx := encode(line + "\n")
	lt := &lineText{u: u, cache: map[*scanner]*scanCache{}}
	st := t.tokenizeString(lt, isFirst, 0, prev, true)

	// getResult: drop the token made for the newline alone.
	n := len(u)
	if len(t.toks) > 0 && t.toks[len(t.toks)-1].start == n-1 {
		t.toks = t.toks[:len(t.toks)-1]
	}
	if len(t.toks) == 0 {
		t.last = -1
		t.produce(st.content, n)
		t.toks[len(t.toks)-1].start = 0
	}
	out := make([]Token, 0, len(t.toks))
	for _, tk := range t.toks {
		s, e := idx[min(tk.start, n)], idx[min(tk.end, n)]
		s, e = min(s, len(line)), min(e, len(line))
		if e <= s && len(line) > 0 {
			continue
		}
		out = append(out, Token{Start: s, End: e, Scopes: tk.sc.scopes()})
	}
	if t.stopped {
		// The step budget ran out: the state is unknown past that point,
		// so the line leaves it as it was, as an over-long line does.
		st = start
	}
	return out, st, t.used
}

// encode converts UTF-8 to UTF-16 and returns, for each UTF-16 index (and
// the end), the byte offset it starts at. An invalid byte becomes one
// U+FFFD unit.
func encode(s string) ([]uint16, []int) {
	u := make([]uint16, 0, len(s))
	idx := make([]int, 0, len(s)+1)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r >= 0x10000 {
			a, b := utf16.EncodeRune(r)
			u = append(u, uint16(a), uint16(b))
			idx = append(idx, i, i)
		} else {
			u = append(u, uint16(r))
			idx = append(idx, i)
		}
		i += n
	}
	idx = append(idx, len(s))
	return u, idx
}

func utf16String(u []uint16) string { return string(utf16.Decode(u)) }

// tokenizeString is vscode-textmate's _tokenizeString.
func (t *tokenizer) tokenizeString(line *lineText, isFirstLine bool, linePos int, stack *State, checkWhile bool) *State {
	g := t.g
	lineLength := len(line.u)
	anchorPosition := -1
	if checkWhile {
		stack, linePos, anchorPosition, isFirstLine = t.checkWhileConditions(line, isFirstLine, linePos, stack)
	}
	for {
		id, caps, ok := t.matchRuleOrInjections(line, isFirstLine, linePos, stack, anchorPosition)
		if !ok {
			t.produce(stack.content, lineLength)
			return stack
		}
		hasAdvanced := caps[1] > linePos
		if id == endRuleID {
			popped := g.rules[stack.ruleID]
			t.produce(stack.content, caps[0])
			stack = stack.withContent(stack.names)
			t.handleCaptures(line, isFirstLine, stack, popped.endCaptures, caps)
			t.produce(stack.content, caps[1])
			poppedState := stack
			stack = stack.parent
			anchorPosition = poppedState.getAnchorPos(t)
			if !hasAdvanced && poppedState.getEnterPos(t) == linePos {
				// Pushed and popped without advancing: assume the grammar
				// meant to stay in this state.
				stack = poppedState
				t.produce(stack.content, lineLength)
				return stack
			}
		} else {
			r := g.rules[id]
			t.produce(stack.content, caps[0])
			before := stack
			scopeName := r.getName(line.u, caps)
			names := stack.content.push(scopeName)
			stack = stack.push(t, id, linePos, anchorPosition, caps[1] == lineLength, "", false, names, names)
			switch r.kind {
			case kindBeginEnd, kindBeginWhile:
				bc := r.beginCaptures
				t.handleCaptures(line, isFirstLine, stack, bc, caps)
				t.produce(stack.content, caps[1])
				anchorPosition = caps[1]
				content := names.push(r.getContentName(line.u, caps))
				stack = stack.withContent(content)
				if r.kind == kindBeginEnd && r.end.hasBack {
					stack = stack.withEndRule(r.end.resolveBackReferences(line.u, caps))
				}
				if r.kind == kindBeginWhile && r.while.hasBack {
					stack = stack.withEndRule(r.while.resolveBackReferences(line.u, caps))
				}
				if !hasAdvanced && before.hasSameRuleAs(t, stack) {
					stack = stack.parent
					t.produce(stack.content, lineLength)
					return stack
				}
			default:
				t.handleCaptures(line, isFirstLine, stack, r.captures, caps)
				t.produce(stack.content, caps[1])
				stack = stack.parent
				if !hasAdvanced {
					stack = stack.safePop()
					t.produce(stack.content, lineLength)
					return stack
				}
			}
		}
		if caps[1] > linePos {
			linePos = caps[1]
			isFirstLine = false
		}
	}
}

func (t *tokenizer) checkWhileConditions(line *lineText, isFirstLine bool, linePos int, stack *State) (*State, int, int, bool) {
	g := t.g
	anchorPosition := -1
	if stack.beginCapturedEOL {
		anchorPosition = 0
	}
	var whiles []*State
	for n := stack; n != nil; n = n.parent {
		if g.rules[n.ruleID] != nil && g.rules[n.ruleID].kind == kindBeginWhile {
			whiles = append(whiles, n)
		}
	}
	for i := len(whiles) - 1; i >= 0; i-- {
		ws := whiles[i]
		r := g.rules[ws.ruleID]
		sc := g.whileScanner(r, ws.endRule, ws.hasEndRule, isFirstLine, linePos == anchorPosition)
		id, caps := sc.find(t, line, linePos)
		if t.stopped {
			// Out of steps: keep the scopes open at this point for the
			// rest of the line.
			break
		}
		if caps == nil {
			stack = ws.parent
			break
		}
		if id != whileRuleID {
			stack = ws.parent
			break
		}
		t.produce(ws.content, caps[0])
		t.handleCaptures(line, isFirstLine, ws, r.whileCaptures, caps)
		t.produce(ws.content, caps[1])
		anchorPosition = caps[1]
		if caps[1] > linePos {
			linePos = caps[1]
			isFirstLine = false
		}
	}
	return stack, linePos, anchorPosition, isFirstLine
}

func (t *tokenizer) matchRuleOrInjections(line *lineText, isFirstLine bool, linePos int, stack *State, anchorPosition int) (int, []int, bool) {
	g := t.g
	r := g.rules[stack.ruleID]
	sc := g.scannerFor(r, stack.endRule, stack.hasEndRule, isFirstLine, linePos == anchorPosition)
	id, caps := sc.find(t, line, linePos)
	if len(g.injections) == 0 {
		return id, caps, caps != nil
	}
	// Injections.
	scopes := stack.content.scopes()
	bestStart := -1
	var bestCaps []int
	bestID, bestPrio := 0, 0
	for _, inj := range g.injections {
		if !inj.matcher(scopes) {
			continue
		}
		ir := g.rules[inj.ruleID]
		isc := g.scannerFor(ir, "", false, isFirstLine, linePos == anchorPosition)
		iid, icaps := isc.find(t, line, linePos)
		if icaps == nil {
			continue
		}
		if bestStart >= 0 && icaps[0] >= bestStart {
			continue
		}
		bestStart, bestCaps, bestID, bestPrio = icaps[0], icaps, iid, inj.priority
		if bestStart == linePos {
			break
		}
	}
	if bestCaps == nil {
		return id, caps, caps != nil
	}
	if caps == nil {
		return bestID, bestCaps, true
	}
	if bestCaps[0] < caps[0] || bestPrio == -1 && bestCaps[0] == caps[0] {
		return bestID, bestCaps, true
	}
	return id, caps, true
}

type localScope struct {
	sc     *scopeList
	endPos int
}

func (t *tokenizer) handleCaptures(line *lineText, isFirstLine bool, stack *State, captures []*rule, caps []int) {
	if len(captures) == 0 {
		return
	}
	g := t.g
	n := min(len(captures), len(caps)/2)
	var local []localScope
	maxEnd := caps[1]
	for i := 0; i < n; i++ {
		cr := captures[i]
		if cr == nil {
			continue
		}
		cs, ce := caps[2*i], caps[2*i+1]
		if cs < 0 || ce-cs == 0 {
			continue
		}
		if cs > maxEnd {
			break
		}
		for len(local) > 0 && local[len(local)-1].endPos <= cs {
			t.produce(local[len(local)-1].sc, local[len(local)-1].endPos)
			local = local[:len(local)-1]
		}
		if len(local) > 0 {
			t.produce(local[len(local)-1].sc, cs)
		} else {
			t.produce(stack.content, cs)
		}
		if cr.retokenize != 0 && t.capDepth < maxCaptureDepth && t.capBudget > 0 {
			names := stack.content.push(cr.getName(line.u, caps))
			content := names.push(cr.getContentName(line.u, caps))
			clone := stack.push(t, cr.retokenize, cs, -1, false, "", false, names, content)
			sub := &lineText{u: line.u[:ce], cache: map[*scanner]*scanCache{}}
			t.capDepth++
			t.capBudget--
			t.tokenizeString(sub, isFirstLine && cs == 0, cs, clone, false)
			t.capDepth--
			continue
		}
		if name := cr.getName(line.u, caps); name != "" {
			base := stack.content
			if len(local) > 0 {
				base = local[len(local)-1].sc
			}
			local = append(local, localScope{base.push(name), ce})
		}
	}
	for len(local) > 0 {
		t.produce(local[len(local)-1].sc, local[len(local)-1].endPos)
		local = local[:len(local)-1]
	}
	_ = g
}
