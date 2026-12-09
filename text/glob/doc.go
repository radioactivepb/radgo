// Package glob matches slash-separated paths against glob patterns with
// more syntax than path.Match ('**', brace alternatives, POSIX classes,
// '!' negation in brackets), finds matching files in an fs.FS, and
// applies .gitignore rules as git does.
//
//	p := glob.MustCompile("src/**/*.{go,s}", nil)
//	p.Match("src/a/b/x.go") // true
//	files, err := p.Glob(os.DirFS(root))
//
//	ig, err := glob.LoadIgnore(os.DirFS(repo), nil)
//	ig.Match("build/out.o", false) // true when .gitignore says so
//
// # Pattern syntax
//
// A Pattern is matched against a whole name, character by character
// (UTF-8 runes; an invalid byte is one character):
//
//   - '*' matches any run of characters except '/', including none.
//   - '?' matches one character except '/'.
//   - '[...]' matches one character except '/' from a set: single
//     characters, ranges by code point ("a-z"; a reversed range matches
//     nothing), and the ASCII classes [:alnum:] [:alpha:] [:blank:]
//     [:cntrl:] [:digit:] [:graph:] [:lower:] [:print:] [:punct:]
//     [:space:] [:upper:] [:xdigit:]. A leading '!' or '^' negates. A
//     ']' first in the set and a '-' first or last are literal; '\'
//     escapes inside the set.
//   - '**' as a whole path element ("**", "**/x", "x/**", "x/**/y")
//     matches zero or more whole elements: "**/x" matches "x" and
//     "a/b/x", "x/**/y" matches "x/y", and "x/**" matches everything
//     below x but not x itself, as in git. Elsewhere ("a**b") it is '*'.
//   - '{a,b,...}' matches any of its comma-separated alternatives, which
//     may be empty, may nest, and may contain '/' and '**'. A Pattern
//     with braces matches exactly the names that one of its Expand
//     results matches. Braces follow bash brace expansion, except that
//     braces inside '[...]' are literal, an unclosed '{' is an error and
//     sequence expressions ({1..9}) are an error instead of expanding.
//   - '\' makes the next character literal.
//
// Everything else matches itself. Patterns use '/' as the separator on
// every platform and '\' is always an escape, so a Windows path must not
// be used as a pattern; names given to Match must be slash-separated
// too (filepath.ToSlash), and fs.FS paths already are.
//
// Dot files are ordinary names by default, as in path.Match and git: "*"
// matches ".git" and "**" descends into ".cache". Options.ExplicitDot
// gives the shell's rule instead. Matching is case sensitive unless
// Options.IgnoreCase is set; nothing is inferred from the platform.
//
// For patterns without '**', braces, '[!', POSIX classes and the bracket
// forms path.Match rejects ("[]a]", "[a-]"), Match agrees with
// path.Match, except that '[...]' never matches '/' here.
//
// # Matching cost
//
// Compile builds a nondeterministic automaton with a state per pattern
// item and Match runs it over the name keeping a set of live states, so
// there is no backtracking: a match takes O(m*n) time and O(m) memory
// for m states and an n-byte name. Braces are compiled as alternation,
// not expanded; m is at most four times the pattern length (a '**' next
// to a brace is compiled once for each context it can appear in).
// Literal patterns, literal prefixes and suffixes ("*.go") and "**/name"
// are matched without the automaton. Patterns are limited in length,
// brace expansions and brace depth (Options), so a hostile pattern
// cannot take unbounded time or memory.
//
// # Gitignore
//
// Ignore implements gitignore(5) with git's wildmatch: negation,
// anchoring, directory-only rules, '**', escapes, trailing spaces,
// nested ignore files with git's precedence, and the rule that a path
// below an excluded directory cannot be re-included. Check reports the
// deciding rule like git check-ignore -v. Ignore.WalkDir walks an
// fs.FS, reading nested ignore files as it goes and skipping what they
// exclude.
//
// # Concurrency
//
// A Pattern is safe for concurrent use. An Ignore is safe for concurrent
// use once its rules have been added.
//
// # Status
//
// Experimental: this is an API sketch; nothing is implemented yet (see
// DESIGN.md). Behaviour is to be checked against git's wildmatch and
// check-ignore and against bash brace expansion.
package glob
