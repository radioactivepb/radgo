// Package jsonc reads JSON with comments and trailing commas (JSONC), the
// dialect of VS Code settings, tsconfig.json, devcontainer.json and many
// other configuration files.
//
// JSONC is RFC 8259 JSON plus two extensions: comments (// to the end of the
// line, and /* ... */) wherever whitespace may appear, and a single comma
// after the last element of an array or the last member of an object. There
// is no formal standard; the reference is the behaviour of
// microsoft/node-jsonc-parser, the parser VS Code uses.
//
// The package does not have its own value model. [Standardize] turns JSONC
// into plain JSON by overwriting comments and trailing commas with spaces,
// so the output has the same length, every line break stays where it was,
// and byte offsets reported by encoding/json (UnmarshalTypeError.Offset,
// RawMessage contents) still point at the same place in the original file.
// [Unmarshal] and [Decoder] are Standardize followed by encoding/json, with
// positions in errors turned into lines and columns.
//
//	var cfg struct {
//		Editor struct {
//			TabSize int `json:"tabSize"`
//		} `json:"editor"`
//	}
//	err := jsonc.Unmarshal([]byte(`{
//		// spaces, not tabs
//		"editor": {"tabSize": 4,},
//	}`), &cfg)
//
// # Strictness
//
// The whole input is validated before anything reaches encoding/json:
// the document must be well-formed UTF-8, numbers and strings must follow
// RFC 8259 exactly, and object keys must be unique unless
// [Options.AllowDuplicateKeys] is set. [Options.Strict] turns the extensions
// off and accepts exactly RFC 8259 JSON. A leading UTF-8 byte order mark is
// accepted (and overwritten with spaces) unless Strict is set.
//
// Not supported: JSON5 (unquoted keys, single quotes, hexadecimal numbers,
// Infinity and NaN; see DESIGN.md for the plan of a separate package),
// whitespace other than RFC 8259's four characters, empty documents, and a
// format-preserving edit API (planned; see DESIGN.md).
//
// # Limits
//
// Input size and nesting depth are bounded by [Options.MaxSize] and
// [Options.MaxDepth], whose zero values mean [DefaultMaxSize] and
// [DefaultMaxDepth]; there is no unlimited setting. Exceeding a limit returns
// an error matching [ErrTooLarge].
//
// # Concurrency
//
// The package-level functions and the methods on [Options] keep no state
// and are safe for concurrent use. A [Decoder] is used from one goroutine.
//
// # Status
//
// Experimental: API sketch only. Every function returns a "not
// implemented" error (Valid and More report false); nothing has been checked against JSONTestSuite or the
// node-jsonc-parser cases yet (see DESIGN.md for the conformance plan).
package jsonc
