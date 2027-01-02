// Package lazyhook lets package text/highlight/grammars add its grammars to
// a registry without parsing them, which is not exported API of package
// text/highlight. Package highlight fills Add when it is initialised;
// nothing else may set it.
package lazyhook

// A Grammar says of a grammar what a registry has to know before it parses
// it. All of it must be what the source has, and the source must not have
// an injectTo list.
type Grammar struct {
	Scope     string // its scopeName
	FirstLine string // its firstLineMatch
	FileTypes []string
	Source    func() ([]byte, error) // read on first use; must not fail
}

// Add is highlight.Registry.Add, but g is parsed when it is first used.
// registry is a *highlight.Registry.
var Add func(registry any, g Grammar)
