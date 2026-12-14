// Package toml reads and writes TOML 1.1 and 1.0 documents.
//
// Parse returns a document as nested map[string]any; Unmarshal and Marshal
// map documents to Go values with "toml" struct tags, in the manner of
// encoding/json. Offset date-times are time.Time; local date-times, dates
// and times are LocalDateTime, LocalDate and LocalTime.
//
// Decoder.DecodeMetadata also reports the keys a document defines, with
// their lines and columns, and which of them matched no field, so a
// program can warn about unknown keys in a config file and keep going.
// A *DecodeError gives the line and column of the value that did not fit.
//
// The decoder accepts TOML 1.1 by default; Decoder.SetVersion(V1_0) makes
// it reject the 1.1 additions. The encoder writes output that is valid in
// both versions. The parser passes every test of toml-lang/toml-test for
// both versions (testdata/toml-test.tar.gz), and encoding each valid test
// document and parsing it again gives the same values.
//
// Nesting is bounded so that hostile input cannot exhaust the stack:
// on the path from the document root to any value, each table-header or
// dotted-key part, array and inline table is one level, except that a key
// inside an inline table shares its level with the array or inline table
// it holds. More than 1000 levels is a *ParseError (so "a = [[...]]"
// allows 999 arrays and "a = {b = {...}}" 998 inline tables), and Marshal
// returns an *EncodeError for values nested past its own bound, such as a
// cycle.
// Decoder.Decode reads at most DefaultMaxBytes (32 MiB) unless
// Decoder.SetMaxBytes says otherwise; longer input gives an error wrapping
// ErrTooLarge. Parse and Unmarshal take a slice the caller already holds
// and do not limit its size.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package toml
