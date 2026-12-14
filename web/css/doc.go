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
// # Values
//
// [ParseMath] parses calc() and the other math functions of CSS Values
// 4 (min, max, clamp, round, mod, rem, trigonometry, pow, sqrt, hypot,
// log, exp, abs, sign); [Math.Eval] computes them with typed
// arithmetic, given a [MathEnv] for percentages, relative lengths and
// keywords, and [Math.Serialize] gives their simplified specified form.
//
// [ParseColor] parses every <color> of CSS Color 4 and 5: hex, named
// and system colors, rgb(), hsl(), hwb(), lab(), lch(), oklab(),
// oklch(), color() in all predefined spaces, "none" components,
// color-mix(), relative colors, light-dark() and contrast-color(). A
// [ColorValue] keeps context-dependent forms and resolves them against
// a [ColorContext]; the resulting [Color] converts between spaces,
// mixes ([Mix]), maps into a gamut with the CSS gamut mapping
// algorithm, and implements image/color.Color. Specified and computed
// serializations match Chrome's, checked on 8,381 inputs.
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
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package css
