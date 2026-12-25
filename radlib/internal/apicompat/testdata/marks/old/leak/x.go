package leak

// Experimental: internal.
type common struct{ Name int }

func (common) Close() {}

// Win embeds it.
type Win struct{ common }

// Experimental: internal.
type impl struct{ F int }

func (impl) M() {}

// Client is promised.
type Client = impl

// Def is promised.
type Def impl

// Experimental: internal.
type base struct{}

type W struct{ base }

// Mode is marked, a variable of it is not.
//
// Experimental: new in 0.6.
type Mode int

var Current Mode
