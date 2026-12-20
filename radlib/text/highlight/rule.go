package highlight

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/text/regex"
)

// This file follows vscode-textmate's rule.ts: grammars compile into
// numbered rules, and each rule that scans (match, include-only,
// begin/end, begin/while) owns a list of regular expressions searched
// together like an OnigScanner.

type ruleKind uint8

const (
	kindMatch ruleKind = iota
	kindInclude
	kindBeginEnd
	kindBeginWhile
	kindCapture
)

const (
	endRuleID   = -1
	whileRuleID = -2
)

type rule struct {
	id          int
	kind        ruleKind
	name        string
	nameCap     bool
	contentName string
	contentCap  bool

	match *regSource // kindMatch
	begin *regSource
	end   *regSource
	while *regSource

	captures, beginCaptures, endCaptures, whileCaptures []*rule

	retokenize int // kindCapture: rule to tokenize the captured text with

	applyEndLast bool
	patterns     []int
	hasMissing   bool

	mu     sync.Mutex
	list   *regList // the rule's own patterns (and end)
	wlist  *regList // begin/while: the while pattern
	endSrc string   // end source the list was last set up with
}

var capturingName = regexp.MustCompile(`\$(\d+)|\$\{(\d+):/(downcase|upcase)\}`)

func hasCaptures(s string) bool { return s != "" && capturingName.MatchString(s) }

// replaceCaptures substitutes $n and ${n:/downcase} in a scope name.
func replaceCaptures(s string, line []uint16, caps []int) string {
	return capturingName.ReplaceAllStringFunc(s, func(m string) string {
		sm := capturingName.FindStringSubmatch(m)
		idx := sm[1]
		if idx == "" {
			idx = sm[2]
		}
		n, _ := strconv.Atoi(idx)
		if 2*n+1 >= len(caps) {
			return m
		}
		if caps[2*n] < 0 {
			return "" // a group that did not take part
		}
		r := utf16String(line[caps[2*n]:caps[2*n+1]])
		r = strings.TrimLeft(r, ".")
		switch sm[3] {
		case "downcase":
			r = strings.ToLower(r)
		case "upcase":
			r = strings.ToUpper(r)
		}
		return r
	})
}

func (r *rule) getName(line []uint16, caps []int) string {
	if !r.nameCap || caps == nil {
		return r.name
	}
	return replaceCaptures(r.name, line, caps)
}

func (r *rule) getContentName(line []uint16, caps []int) string {
	if !r.contentCap {
		return r.contentName
	}
	return replaceCaptures(r.contentName, line, caps)
}

var hasBackRefs = regexp.MustCompile(`\\(\d+)`)

// regSource is one regular expression of a scanner: its source with \z
// rewritten as vscode-textmate does, and the rule it belongs to.
type regSource struct {
	src       string
	ruleID    int
	hasAnchor bool
	hasBack   bool
	anchors   [4]string // A0G0, A0G1, A1G0, A1G1
}

const noMatchChar = "\xef\xbf\xbf" // U+FFFF, which never occurs in text

func newRegSource(src string, ruleID int) *regSource {
	rs := &regSource{ruleID: ruleID}
	var out strings.Builder
	last := 0
	for i := 0; i < len(src); i++ {
		if src[i] == '\\' && i+1 < len(src) {
			switch src[i+1] {
			case 'z':
				out.WriteString(src[last:i])
				out.WriteString(`$(?!\n)(?<!\n)`)
				last = i + 2
			case 'A', 'G':
				rs.hasAnchor = true
			}
			i++
		}
	}
	if last == 0 {
		rs.src = src
	} else {
		out.WriteString(src[last:])
		rs.src = out.String()
	}
	rs.hasBack = hasBackRefs.MatchString(rs.src)
	rs.buildAnchors()
	return rs
}

func (rs *regSource) clone() *regSource {
	c := *rs
	return &c
}

func (rs *regSource) setSource(s string) {
	if rs.src == s {
		return
	}
	rs.src = s
	rs.buildAnchors()
}

func (rs *regSource) buildAnchors() {
	if !rs.hasAnchor {
		return
	}
	var b [4]strings.Builder
	s := rs.src
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			n := s[i+1]
			for k := range b {
				b[k].WriteByte('\\')
				allowA, allowG := k >= 2, k%2 == 1
				switch {
				case n == 'A' && !allowA, n == 'G' && !allowG:
					b[k].WriteString(noMatchChar)
				default:
					b[k].WriteByte(n)
				}
			}
			i++
			continue
		}
		for k := range b {
			b[k].WriteByte(c)
		}
	}
	for k := range b {
		rs.anchors[k] = b[k].String()
	}
}

func (rs *regSource) resolve(allowA, allowG bool) string {
	if !rs.hasAnchor {
		return rs.src
	}
	k := 0
	if allowA {
		k += 2
	}
	if allowG {
		k++
	}
	return rs.anchors[k]
}

// resolveBackReferences fills \n in an end or while pattern with the text
// the begin pattern captured, escaped.
func (rs *regSource) resolveBackReferences(line []uint16, caps []int) string {
	return hasBackRefs.ReplaceAllStringFunc(rs.src, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		if 2*n+1 >= len(caps) || caps[2*n] < 0 {
			return ""
		}
		return escapeRegExp(utf16String(line[caps[2*n]:caps[2*n+1]]))
	})
}

func escapeRegExp(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune(`\|([{}]).?*+^$`, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// regList is RegExpSourceList: the sources of one scanner, compiled on
// demand once per anchor combination.
type regList struct {
	items      []*regSource
	hasAnchors bool
	compiled   [5]*scanner // 4 = without anchors
}

func (l *regList) push(rs *regSource) {
	l.items = append(l.items, rs)
	l.hasAnchors = l.hasAnchors || rs.hasAnchor
}

func (l *regList) unshift(rs *regSource) {
	l.items = append([]*regSource{rs}, l.items...)
	l.hasAnchors = l.hasAnchors || rs.hasAnchor
}

func (l *regList) setSource(i int, s string) {
	if l.items[i].src != s {
		l.compiled = [5]*scanner{}
		l.items[i].setSource(s)
	}
}

func (l *regList) scanner(g *Grammar, allowA, allowG bool) *scanner {
	k := 4
	if l.hasAnchors {
		k = 0
		if allowA {
			k += 2
		}
		if allowG {
			k++
		}
	}
	if l.compiled[k] == nil {
		srcs := make([]string, len(l.items))
		ids := make([]int, len(l.items))
		for i, it := range l.items {
			if k == 4 {
				srcs[i] = it.src
			} else {
				srcs[i] = it.resolve(allowA, allowG)
			}
			ids[i] = it.ruleID
		}
		l.compiled[k] = g.reg.newScanner(srcs, ids)
	}
	return l.compiled[k]
}

// scanner searches several expressions at once and reports the match that
// starts first, the earliest-listed one on a tie, as OnigScanner does.
type scanner struct {
	res  []*regex.Regexp // nil for expressions that failed to compile
	ids  []int
	hasG []bool // the expression uses \G, so its results depend on the start
}

func (r *Registry) compile(src string) *regex.Regexp {
	r.mu.Lock()
	re, ok := r.regexps[src]
	r.mu.Unlock()
	if ok {
		return re
	}
	re, err := regex.CompileOniguruma(src, regex.OnigOptions{})
	if err != nil {
		re = nil
		r.mu.Lock()
		if len(r.badRegexps) < 100 {
			r.badRegexps = append(r.badRegexps, src+": "+err.Error())
		}
		r.mu.Unlock()
	} else {
		re.BacktrackLimit = backtrackLimit
		re.SearchLimit = searchLimit
	}
	r.mu.Lock()
	r.regexps[src] = re
	r.mu.Unlock()
	return re
}

// backtrackLimit bounds one regular expression search, so that a
// pathological line cannot stall highlighting; a search past it counts as
// no match.
const backtrackLimit = 1 << 20

// searchLimit bounds the work of one search over a whole line.
const searchLimit = 1 << 22

func (r *Registry) newScanner(srcs []string, ids []int) *scanner {
	sc := &scanner{res: make([]*regex.Regexp, len(srcs)), ids: ids, hasG: make([]bool, len(srcs))}
	for i, s := range srcs {
		sc.res[i] = r.compile(s)
		sc.hasG[i] = strings.Contains(s, `\G`)
	}
	return sc
}

// scanCache remembers, for one line, the last result of each expression
// of a scanner: a search from p that found a match at m (or none) gives
// the same answer for any start in [p, m] (or past p), unless the
// expression uses \G.
type scanCache struct {
	from  []int
	match [][]int // nil: no match
}

func (sc *scanner) find(t *tokenizer, line *lineText, pos int) (idx int, caps []int) {
	if t.stopped {
		return -1, nil
	}
	var cache *scanCache
	if line.cache != nil {
		cache = line.cache[sc]
		if cache == nil {
			cache = &scanCache{from: make([]int, len(sc.res)), match: make([][]int, len(sc.res))}
			for i := range cache.from {
				cache.from[i] = -1
			}
			line.cache[sc] = cache
		}
	}
	best := -1
	var bestCaps []int
	for i, re := range sc.res {
		if re == nil {
			continue
		}
		var m []int
		if cache != nil && cache.from[i] >= 0 && pos >= cache.from[i] &&
			(cache.match[i] == nil || cache.match[i][0] >= pos) {
			m = cache.match[i]
		} else {
			left := t.steps
			if t.limited && left == 0 {
				// The searches so far used exactly the budget. A search
				// that takes no steps (a prefilter that finds no start)
				// still runs; any other stops below. (A maxSteps of 0
				// would mean no limit.)
				left = 1
			}
			mm, steps, err := re.AppendExecUTF16Steps(nil, line.u, pos, left)
			t.used += steps
			if t.limited {
				// A search the budget stopped reports more steps than
				// were left; one that finished in exactly the rest keeps
				// its result.
				if t.steps -= steps; t.steps < 0 {
					// The line's budget is spent: this search and every
					// later one find nothing.
					t.stopped = true
					return -1, nil
				}
			}
			if err == nil && mm != nil {
				m = mm
			}
			if cache != nil && !sc.hasG[i] {
				cache.from[i], cache.match[i] = pos, m
			}
		}
		if m == nil {
			continue
		}
		if best < 0 || m[0] < bestCaps[0] {
			best, bestCaps = i, m
			if m[0] == pos {
				break
			}
		}
	}
	if best < 0 {
		return -1, nil
	}
	return sc.ids[best], bestCaps
}

// Rule compilation (RuleFactory).

// repo is a repository together with the grammar instance it belongs to;
// rule ids are kept per instance, as vscode-textmate keeps them on its
// per-grammar copies of the raw rules.
type repo struct {
	inst *grammarInst
	m    map[string]*rawRule
}

type grammarInst struct {
	raw  *rawGrammar
	self *rawRule
	base *rawRule
	repo map[string]*rawRule
}

func (g *Grammar) newInst(raw *rawGrammar, base *rawRule) *grammarInst {
	self := &rawRule{patterns: raw.patterns, hasPatterns: raw.patterns != nil, name: raw.scopeName}
	m := make(map[string]*rawRule, len(raw.repository)+2)
	for k, v := range raw.repository {
		m[k] = v
	}
	if base == nil {
		base = self
	}
	m["$self"] = self
	m["$base"] = base
	return &grammarInst{raw: raw, self: self, base: base, repo: m}
}

type ruleKey struct {
	inst *grammarInst
	r    *rawRule
}

func (g *Grammar) register(r *rule) int {
	g.rules = append(g.rules, r)
	r.id = len(g.rules) - 1
	return r.id
}

func (g *Grammar) ruleID(desc *rawRule, rp repo) int {
	if desc == nil {
		return -1
	}
	key := ruleKey{rp.inst, desc}
	if id, ok := g.ids[key]; ok {
		return id
	}
	r := &rule{}
	id := g.register(r)
	g.ids[key] = id
	r.name, r.nameCap = desc.name, hasCaptures(desc.name)
	switch {
	case desc.hasMatch:
		r.kind = kindMatch
		r.contentName = ""
		r.match = newRegSource(desc.match, id)
		r.captures = g.compileCaptures(desc.captures, rp)
	case !desc.hasBegin:
		r.kind = kindInclude
		r.contentName, r.contentCap = desc.contentName, hasCaptures(desc.contentName)
		if desc.repository != nil {
			m := make(map[string]*rawRule, len(rp.m)+len(desc.repository))
			for k, v := range rp.m {
				m[k] = v
			}
			for k, v := range desc.repository {
				m[k] = v
			}
			rp = repo{rp.inst, m}
		}
		pats := desc.patterns
		if !desc.hasPatterns && desc.include != "" {
			pats = []*rawRule{{include: desc.include}}
		}
		r.patterns, r.hasMissing = g.compilePatterns(pats, rp)
	case desc.hasWhile:
		r.kind = kindBeginWhile
		r.contentName, r.contentCap = desc.contentName, hasCaptures(desc.contentName)
		r.begin = newRegSource(desc.begin, id)
		r.beginCaptures = g.compileCaptures(orCaptures(desc.beginCaptures, desc.captures), rp)
		r.while = newRegSource(desc.while, whileRuleID)
		r.whileCaptures = g.compileCaptures(orCaptures(desc.whileCaptures, desc.captures), rp)
		r.patterns, r.hasMissing = g.compilePatterns(desc.patterns, rp)
	default:
		r.kind = kindBeginEnd
		r.contentName, r.contentCap = desc.contentName, hasCaptures(desc.contentName)
		r.begin = newRegSource(desc.begin, id)
		r.beginCaptures = g.compileCaptures(orCaptures(desc.beginCaptures, desc.captures), rp)
		r.end = newRegSource(desc.end, endRuleID)
		r.endCaptures = g.compileCaptures(orCaptures(desc.endCaptures, desc.captures), rp)
		r.applyEndLast = desc.applyEndPatternLast
		r.patterns, r.hasMissing = g.compilePatterns(desc.patterns, rp)
	}
	return id
}

func orCaptures(a, b rawCaptures) rawCaptures {
	if a != nil {
		return a
	}
	return b
}

func (g *Grammar) compileCaptures(c rawCaptures, rp repo) []*rule {
	if c == nil {
		return nil
	}
	keys := sortedCaptureKeys(c)
	if len(keys) == 0 {
		return nil
	}
	out := make([]*rule, keys[len(keys)-1]+1)
	for _, k := range keys {
		d := c[k]
		retok := 0
		if d.hasPatterns {
			retok = g.ruleID(d, rp)
		}
		cr := &rule{kind: kindCapture, retokenize: retok}
		cr.name, cr.nameCap = d.name, hasCaptures(d.name)
		cr.contentName, cr.contentCap = d.contentName, hasCaptures(d.contentName)
		g.register(cr)
		out[k] = cr
	}
	return out
}

func (g *Grammar) compilePatterns(pats []*rawRule, rp repo) ([]int, bool) {
	var out []int
	for _, p := range pats {
		id := -1
		if p.include != "" {
			inc := p.include
			switch {
			case inc == "$base" || inc == "$self":
				id = g.ruleID(rp.m[inc], rp)
			case strings.HasPrefix(inc, "#"):
				if d := rp.m[inc[1:]]; d != nil {
					id = g.ruleID(d, rp)
				}
			default:
				scope, ruleName, hasRule := strings.Cut(inc, "#")
				if ext := g.external(scope, rp); ext != nil {
					erp := repo{ext, ext.repo}
					if hasRule {
						if d := ext.repo[ruleName]; d != nil {
							id = g.ruleID(d, erp)
						}
					} else {
						id = g.ruleID(ext.self, erp)
					}
				}
			}
		} else {
			id = g.ruleID(p, rp)
		}
		if id == -1 {
			continue
		}
		r := g.rules[id]
		if (r.kind == kindInclude || r.kind == kindBeginEnd || r.kind == kindBeginWhile) && r.hasMissing && len(r.patterns) == 0 {
			continue
		}
		out = append(out, id)
	}
	return out, len(pats) != len(out)
}

// external returns the per-grammar copy of another grammar, made on first
// use with the including repository's $base, like getExternalGrammar.
func (g *Grammar) external(scope string, rp repo) *grammarInst {
	if inst, ok := g.included[scope]; ok {
		return inst
	}
	raw := g.reg.lookup(scope)
	if raw == nil {
		return nil
	}
	var base *rawRule
	if rp.m != nil {
		base = rp.m["$base"]
	}
	inst := g.newInst(raw, base)
	g.included[scope] = inst
	return inst
}

// Scanners of rules.

// collect adds the patterns of rule id to out. seen holds the include rules already expanded into out, so a rule that
// includes itself (through $self or a cycle of #names) ends.
func (g *Grammar) collect(id int, out *regList, seen map[int]bool) {
	r := g.rules[id]
	switch r.kind {
	case kindMatch:
		out.push(r.match)
	case kindInclude:
		if seen[id] {
			return
		}
		seen[id] = true
		for _, p := range r.patterns {
			g.collect(p, out, seen)
		}
	case kindBeginEnd, kindBeginWhile:
		out.push(r.begin)
	}
}

// scannerFor returns the scanner that runs while rule r is on top of the
// stack. endSrc is the resolved end pattern for begin/end rules whose end
// refers to begin captures.
func (g *Grammar) scannerFor(r *rule, endSrc string, hasEnd bool, allowA, allowG bool) *scanner {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.list == nil {
		r.list = &regList{}
		switch r.kind {
		case kindMatch:
			r.list.push(r.match)
		case kindInclude, kindBeginEnd, kindBeginWhile:
			seen := map[int]bool{}
			for _, p := range r.patterns {
				g.collect(p, r.list, seen)
			}
		}
		if r.kind == kindBeginEnd {
			e := r.end
			if e.hasBack {
				e = e.clone()
			}
			if r.applyEndLast {
				r.list.push(e)
			} else {
				r.list.unshift(e)
			}
		}
	}
	if r.kind == kindBeginEnd && r.end.hasBack {
		if !hasEnd {
			endSrc = ""
		}
		if r.applyEndLast {
			r.list.setSource(len(r.list.items)-1, endSrc)
		} else {
			r.list.setSource(0, endSrc)
		}
	}
	return r.list.scanner(g, allowA, allowG)
}

func (g *Grammar) whileScanner(r *rule, endSrc string, hasEnd bool, allowA, allowG bool) *scanner {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wlist == nil {
		r.wlist = &regList{}
		w := r.while
		if w.hasBack {
			w = w.clone()
		}
		r.wlist.push(w)
	}
	if r.while.hasBack {
		if !hasEnd {
			endSrc = ""
		}
		r.wlist.setSource(0, endSrc)
	}
	return r.wlist.scanner(g, allowA, allowG)
}
