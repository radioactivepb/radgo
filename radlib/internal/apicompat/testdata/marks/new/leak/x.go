package leak

// Experimental: internal.
type common struct{ Name string }

func (common) Close(int) {}

// Win embeds it.
type Win struct{ common }

// Experimental: internal.
type impl struct{ F string }

func (impl) M(int) {}

// Client is promised.
type Client = impl

// Def is promised.
type Def impl

// Experimental: internal.
type base struct{ X int }

type W struct{ base }

// Mode is marked, a variable of it is not.
//
// Experimental: new in 0.6.
type Mode int

var Current int

func (base) Go() {}
