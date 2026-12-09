package js

// Symbol is a Symbol value's identity. Symbols belong to one agent: the
// well-known symbols are per agent too, because a symbol can be a WeakMap
// key and so carries per-agent weak-collection entries (see DESIGN.md
// "Weak collections").
//
// Symbols are made only by Agent.NewSymbol, Agent.WellKnownSymbol and
// script; the zero Symbol is not usable. A symbol is garbage-collected when
// unreachable, except registered ones (Symbol.for), which live as long as
// their agent. Description may be called from any goroutine (it reads
// immutable fields); everything else follows the agent rule.
type Symbol struct {
	desc    string
	hasDesc bool
	agent   *Agent
}

// Description returns the description and whether there is one
// (Symbol() has none; Symbol("") has the empty one).
func (s *Symbol) Description() (string, bool) { return s.desc, s.hasDesc }

// Value returns s as a Value.
func (s *Symbol) Value() Value { panic("unimplemented") }

// WellKnown names a well-known symbol.
type WellKnown uint8

// The well-known symbols of ECMA-262 2026, table 1. The zero value is
// invalid.
const (
	_ WellKnown = iota
	SymAsyncIterator
	SymHasInstance
	SymIsConcatSpreadable
	SymIterator
	SymMatch
	SymMatchAll
	SymReplace
	SymSearch
	SymSpecies
	SymSplit
	SymToPrimitive
	SymToStringTag
	SymUnscopables
	SymAsyncDispose
	SymDispose
)
