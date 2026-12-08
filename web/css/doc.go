// Package css parses CSS following CSS Syntax Module Level 3 (Editor's
// Draft, December 2026), including CSS Nesting: blocks mix declarations
// and nested rules, and declarations that follow a nested rule are kept
// in order as NestedDeclarations rules.
//
// The parser checks syntax only. It returns generic [Rule] and
// [Declaration] values whose preludes and values are lists of component
// values ([Value]: tokens, functions and simple blocks), exactly as the
// specification's parsing algorithms produce them. Interpreting them
// (selectors, properties, media queries, at-rule grammars) is left to
// the caller or to higher-level packages built on this one.
//
// Entry points mirror the specification's:
//
//   - [ParseStylesheet] and [ParseStylesheetBytes] for whole stylesheets
//     (the latter applies the specification's encoding rules);
//   - [ParseRule] for one rule, as CSSOM insertRule() does;
//   - [ParseDeclarations] for a style attribute;
//   - [ParseBlockContents] for the inside of a {}-block;
//   - [ParseDeclaration], [ParseComponentValue], [ParseComponentValues]
//     and [ParseCommaList] for smaller pieces;
//   - [Tokenizer] and [Tokenize] for raw tokens.
//
// [Serialize] turns component values back into text that parses to the
// same values, and [SerializeIdent], [SerializeString] and
// [SerializeURL] escape single items as CSSOM does. [ParseAnB] reads
// the An+B microsyntax of :nth-child().
//
// Rules and declarations keep byte offsets into the preprocessed source
// (Pos fields), and custom property declarations keep their original
// text, which CSS preserves as written.
//
// # Conformance
//
// The parser passes the css-parsing-tests suite (testdata/parsing).
// That suite mostly follows the 2021 Candidate Recommendation; the few
// cases whose expected results come from algorithms the specification
// has since replaced are listed in the tests with the reason. Inputs of
// any size parse in linear time, and functions and blocks nested deeper
// than [MaxNesting] are kept as plain tokens.
package css
