// Package jsonc reads JSON with comments and trailing commas (JSONC), the
// dialect of VS Code settings, tsconfig.json, devcontainer.json and many
// other configuration files that people edit by hand.
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # What JSONC is
//
// JSONC is ordinary JSON (RFC 8259) plus two extensions:
//
//   - comments wherever whitespace may appear: // runs to the end of the
//     line (LF or CR), and /* ... */ may span lines (it does not nest);
//   - one comma after the last element of an array or the last member of
//     an object: [1, 2,] and {"a": 1,}.
//
// Nothing else is added: keys and strings use double quotes, numbers are
// JSON numbers, and whitespace is space, tab, LF and CR. There is no formal
// standard; the reference is microsoft/node-jsonc-parser, the parser VS Code
// uses.
//
// # When to use it
//
// Use this package to read configuration that may contain comments or
// trailing commas into the same Go structs and `json:"..."` tags you would
// use with encoding/json, and to get errors that name the line and column
// of the file the user edited.
//
// When not to use it:
//
//   - Machine-to-machine JSON with no comments (API payloads, JSON Lines):
//     use encoding/json directly; it is what this package calls anyway.
//     Options.Strict exists for tests and for one code path that must
//     accept both, not as a faster JSON parser.
//   - JSON5 (unquoted keys, single quotes, hexadecimal numbers, Infinity
//     and NaN, leading or trailing decimal points, multi-line strings):
//     not accepted here; a separate encoding/json5 package is planned.
//   - YAML or TOML configuration: use encoding/yaml or encoding/toml.
//   - Writing JSONC: use json.MarshalIndent; this package does not write
//     comments, and changing a value in a file while keeping its comments
//     is not supported yet.
//
// # Quick start
//
// Decode a settings file into a struct:
//
//	type Settings struct {
//		TabSize int             `json:"editor.tabSize"`
//		Exclude map[string]bool `json:"files.exclude"`
//	}
//
//	data, err := os.ReadFile("settings.json")
//	if err != nil {
//		return err
//	}
//	var s Settings
//	if err := jsonc.Unmarshal(data, &s); err != nil {
//		return err // "jsonc: line 7, column 3: invalid character ..."
//	}
//
// To configure it, call the same function as a method on an *Options;
// every zero field is the default, and a nil *Options means all defaults:
//
//	opt := &jsonc.Options{DisallowUnknownFields: true}
//	err := opt.Unmarshal(data, &s)
//
// To use another JSON library, or encoding/json features this package does
// not wrap, convert first and decode the result yourself:
//
//	plain, err := jsonc.Standardize(data) // plain JSON, same length
//
// To read several values from a stream (separated by whitespace and
// comments), use NewDecoder and loop while More reports true.
//
// # How it works
//
// The input is checked completely first: it must be valid UTF-8, follow
// the JSON grammar exactly apart from the two extensions, have unique keys
// in every object (unless Options.AllowDuplicateKeys) and stay within the
// limits below. Then [Standardize] overwrites each comment, each trailing
// comma and a leading UTF-8 byte order mark with spaces, keeping every line
// break, so the plain JSON has the same length and every byte offset still
// points at the same place in the original. [Unmarshal] and [Decoder] hand
// that to encoding/json, so all of its rules apply (struct tags,
// case-insensitive field names, json.Unmarshaler, json.RawMessage), and
// turn the positions in its errors back into lines and columns.
//
// Rejecting duplicate keys is stricter than VS Code and tsc, which keep the
// last value; set Options.AllowDuplicateKeys to load such files.
// Options.Strict accepts exactly RFC 8259 JSON (no comments, no trailing
// commas, no byte order mark). An empty or comment-only document is an
// error unless Options.AllowEmpty is set.
//
// # Errors
//
// Problems in the text are a [*SyntaxError] with byte offset, line and
// column (1-based; columns count bytes). Values that do not fit the Go
// destination are a [*DecodeError] wrapping encoding/json's error, with the
// position of the offending value. Use errors.Is with [ErrTooLarge] and
// [ErrDuplicateKey] for the conditions worth branching on, and errors.As
// with [*LimitError] to learn which limit was hit.
//
// # Limits
//
// Input size and nesting depth are bounded by [Options.MaxSize] and
// [Options.MaxDepth], whose zero values mean [DefaultMaxSize] (32 MiB) and
// [DefaultMaxDepth] (1000 levels); a zero or negative field means the
// default, and there is no unlimited setting. Exceeding a limit returns a
// *SyntaxError at the position where the limit was crossed, whose Err is a
// *LimitError naming the field; it matches [ErrTooLarge]. Time and memory
// are linear in the input size.
//
// # Concurrency
//
// The package-level functions and the methods on [Options] keep no state
// and are safe for concurrent use. A [Decoder] is used from one goroutine.
//
// # Status
//
// Experimental: API sketch only. No unimplemented function gives a
// silent answer:
//
//   - Panic with "jsonc: unimplemented" (no error result): Valid,
//     Options.Valid, and Decoder.More on a Decoder made by NewDecoder (on
//     a zero Decoder More returns true, as documented).
//   - Return an error matching errors.ErrUnsupported: Standardize,
//     StandardizeInPlace, Unmarshal, the matching Options methods, and
//     Decoder.Decode on a Decoder made by NewDecoder.
//   - Implemented: NewDecoder, Decoder.InputOffset, and the error types'
//     methods.
//
// Nothing has been checked against JSONTestSuite or the
// node-jsonc-parser cases yet.
package jsonc
