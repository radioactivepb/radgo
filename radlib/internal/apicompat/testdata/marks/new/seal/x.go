package seal

import "example.com/marks/seal/internal/in"

// Closed names an internal type, so only the module implements it.
type Closed interface {
	Inner() []*in.T
	Added()
}

// Alias makes in.Public writable.
type Alias = in.Public

// Open names a type that a public alias gives away.
type Open interface {
	Inner() *in.Public
	Added()
}
