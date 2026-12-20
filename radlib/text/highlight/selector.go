package highlight

import "regexp"

// Scope selectors, as injection selectors use them ("source.go -comment",
// "L:text.html.markdown (meta.a | meta.b)"). This is vscode-textmate's
// matcher.ts.

type selectorMatcher struct {
	match    func(scopes []string) bool
	priority int // -1 for L:, 1 for R:, else 0
}

var selectorToken = regexp.MustCompile(`([LR]:|[\w\.:][\w\.:\-]*|[\,\|\-\(\)])`)
var selectorIdent = regexp.MustCompile(`[\w\.:]+`)

func parseSelector(sel string) []selectorMatcher {
	toks := selectorToken.FindAllString(sel, -1)
	i := 0
	var tok string
	next := func() {
		if i < len(toks) {
			tok = toks[i]
			i++
		} else {
			tok = ""
		}
	}
	isIdent := func(s string) bool { return s != "" && selectorIdent.MatchString(s) }
	var parseInner func() func([]string) bool
	var parseOperand func() func([]string) bool
	parseConjunction := func() func([]string) bool {
		var ms []func([]string) bool
		for m := parseOperand(); m != nil; m = parseOperand() {
			ms = append(ms, m)
		}
		return func(s []string) bool {
			for _, m := range ms {
				if !m(s) {
					return false
				}
			}
			return true
		}
	}
	parseOperand = func() func([]string) bool {
		if tok == "-" {
			next()
			neg := parseOperand()
			return func(s []string) bool { return neg != nil && !neg(s) }
		}
		if tok == "(" {
			next()
			inner := parseInner()
			if tok == ")" {
				next()
			}
			return inner
		}
		if isIdent(tok) {
			var ids []string
			for isIdent(tok) {
				ids = append(ids, tok)
				next()
			}
			return func(s []string) bool { return nameMatch(ids, s) }
		}
		return nil
	}
	parseInner = func() func([]string) bool {
		var ms []func([]string) bool
		m := parseConjunction()
		for m != nil {
			ms = append(ms, m)
			if tok == "|" || tok == "," {
				for tok == "|" || tok == "," {
					next()
				}
			} else {
				break
			}
			m = parseConjunction()
		}
		return func(s []string) bool {
			for _, m := range ms {
				if m(s) {
					return true
				}
			}
			return false
		}
	}
	var out []selectorMatcher
	next()
	for tok != "" {
		prio := 0
		if len(tok) == 2 && tok[1] == ':' {
			switch tok[0] {
			case 'R':
				prio = 1
			case 'L':
				prio = -1
			}
			next()
		}
		out = append(out, selectorMatcher{parseConjunction(), prio})
		if tok != "," {
			break
		}
		next()
	}
	return out
}

// nameMatch reports whether the identifiers match scopes in order, each
// as a scope or a dotted prefix of one.
func nameMatch(ids, scopes []string) bool {
	if len(scopes) < len(ids) {
		return false
	}
	last := 0
	for _, id := range ids {
		found := false
		for i := last; i < len(scopes); i++ {
			if scopeMatches(scopes[i], id) {
				last = i + 1
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func scopeMatches(scope, sel string) bool {
	if scope == "" {
		return false
	}
	if scope == sel {
		return true
	}
	return len(scope) > len(sel) && scope[:len(sel)] == sel && scope[len(sel)] == '.'
}
