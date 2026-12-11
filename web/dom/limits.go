package dom

// Limits bound a document built from untrusted input. A zero field
// means its default. A negative field means no limit, for trusted input
// only: a hostile page can then use as much memory as it likes
// (MaxNodes, MaxAttributes, MaxListeners) or nest elements deep enough
// that style, layout and paint run out of stack or time (MaxDepth).
// Limits are fixed when the document is created (template contents
// owner documents share their document's limits and node budget).
//
// When a bound is hit, script-facing operations fail with
// [ErrQuotaExceeded] and change nothing; the HTML parser degrades
// instead (see each field) and reports [ErrQuotaExceeded] from
// [ParseHTML] together with the partial document.
type Limits struct {
	// MaxDepth is the deepest an element may sit below the document
	// (default 512, Blink's parser bound). The parser inserts elements
	// that would go deeper as children of the ancestor at MaxDepth-1, as
	// Blink does, so the page still renders. Script insertions that would
	// put any node of the inserted subtree deeper fail. Every algorithm
	// in this package is iterative, so the bound protects style, layout
	// and paint, not this package.
	MaxDepth int
	// MaxAttributes is the most attributes one element may have (default
	// 1024). The parser keeps the first MaxAttributes of a tag.
	MaxAttributes int
	// MaxNodes is the most nodes connected to the document at once,
	// template contents included (default 2,097,152). The parser stops
	// inserting nodes past it (the document is truncated, as if the input
	// ended). Detached nodes are not counted; the JS heap limit bounds
	// those.
	MaxNodes int
	// MaxListeners is the most listeners on one target (default 65,536).
	MaxListeners int
}

// Default limits.
const (
	DefaultMaxDepth      = 512
	DefaultMaxAttributes = 1024
	DefaultMaxNodes      = 1 << 21
	DefaultMaxListeners  = 1 << 16
)

// WithDefaults returns l with zero fields replaced by the defaults.
// Negative fields are kept: they mean no limit.
func (l Limits) WithDefaults() Limits {
	if l.MaxDepth == 0 {
		l.MaxDepth = DefaultMaxDepth
	}
	if l.MaxAttributes == 0 {
		l.MaxAttributes = DefaultMaxAttributes
	}
	if l.MaxNodes == 0 {
		l.MaxNodes = DefaultMaxNodes
	}
	if l.MaxListeners == 0 {
		l.MaxListeners = DefaultMaxListeners
	}
	return l
}
