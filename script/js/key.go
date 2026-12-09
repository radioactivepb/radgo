package js

// PropertyKey is a property name: a string or a symbol. It is comparable,
// so it can key Go maps.
//
// A string that is a canonical array index ("0" to "4294967294") is held
// in a uint32 form, so arrays, typed arrays and indexed host objects never
// parse or format digits on the fast path; Key("7") and IndexKey(7) are
// equal. Other strings are held as WTF-8. Typed arrays also treat other
// canonical numeric strings ("-0", "1.5") specially; that check is made on
// the string form and is not part of the key.
//
// The zero PropertyKey is invalid: every method that takes one returns
// [ErrInvalidKey] for it. The empty string is Key("").
//
// String and index keys are plain values, safe to copy and to share
// between goroutines. A symbol key refers to an agent's [Symbol] and is
// used only with that agent.
type PropertyKey struct {
	name  string  // WTF-8; "" for index and symbol keys
	sym   *Symbol // non-nil for symbol keys
	index uint32  // array index + 1 when kind is keyIndex
	kind  uint8   // 0 invalid, string, index, symbol
}

// Key returns the key for the string name, read as WTF-8. Canonical array
// index strings get the index form.
func Key(name string) PropertyKey { panic("unimplemented") }

// IndexKey returns the key for an array index. i must be at most
// 2^32 - 2; 2^32 - 1 is not an array index and gets the string form
// "4294967295".
func IndexKey(i uint32) PropertyKey { panic("unimplemented") }

// SymbolKey returns the key for s. A nil s gives the invalid key.
func SymbolKey(s *Symbol) PropertyKey { panic("unimplemented") }

// IsValid reports whether k is not the zero key.
func (k PropertyKey) IsValid() bool { return k.kind != 0 }

// Index returns the array index and true if k is an array index key.
func (k PropertyKey) Index() (uint32, bool) { panic("unimplemented") }

// Name returns the string form (WTF-8) and true if k is a string key,
// including array indices, which are formatted.
func (k PropertyKey) Name() (string, bool) { panic("unimplemented") }

// Symbol returns the symbol and true if k is a symbol key.
func (k PropertyKey) Symbol() (*Symbol, bool) { panic("unimplemented") }

// Value returns k as a String or Symbol value.
func (k PropertyKey) Value() Value { panic("unimplemented") }

// String returns a debug form: the name, or "Symbol(desc)".
func (k PropertyKey) String() string { panic("unimplemented") }
