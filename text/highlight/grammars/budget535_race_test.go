//go:build race

package grammars

// budget535Slack is the time bound of TestBudget535CSSComment, in
// seconds; the race detector slows matching several times.
const budget535Slack = 20
