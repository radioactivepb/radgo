// Package toml reads and writes TOML 1.1 and 1.0 documents.
//
// Parse returns a document as nested map[string]any; Unmarshal and Marshal
// map documents to Go values with "toml" struct tags, in the manner of
// encoding/json. Offset date-times are time.Time; local date-times, dates
// and times are LocalDateTime, LocalDate and LocalTime.
//
// The decoder accepts TOML 1.1 by default; Decoder.SetVersion(V1_0) makes
// it reject the 1.1 additions. The encoder writes output that is valid in
// both versions. The parser passes every test of toml-lang/toml-test for
// both versions (testdata/toml-test.tar.gz), and encoding each valid test
// document and parsing it again gives the same values.
//
// Nesting is bounded so that hostile input cannot exhaust the stack:
// arrays, inline tables and dotted or bracketed table keys may nest at
// most 1000 levels (deeper is a *ParseError), and Marshal returns an
// *EncodeError for values nested past its own bound, such as a cycle.
// Input size is not limited; callers reading untrusted input should limit
// it.
package toml
