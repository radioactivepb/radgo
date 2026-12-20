// Package glob matches file paths against glob patterns such as
// "src/**/*.go" or "*.{jpg,png}", finds the files in a directory tree
// that match one, and decides which paths of a tree are ignored by
// .gitignore files, the way git decides.
//
// EXPERIMENTAL, WORK IN PROGRESS: this package is an API sketch. Its
// functions are unimplemented: they panic or return an "unimplemented"
// error (see Status below). Do not use it yet.
//
// # When to use it
//
// Use it for include and exclude filters on file paths: build and
// packaging file lists, "files to search" in an editor, backup or sync
// tools that should skip what git ignores, file dialogs with filters.
//
// Use something else when:
//
//   - a single file name or a pattern without "**" or braces is enough:
//     the standard library's path.Match, filepath.Match and fs.Glob do
//     that with no extra dependency (this package accepts their
//     patterns too, with the differences listed under Pattern syntax);
//   - you match text that is not a path (log lines, identifiers): use a
//     regular expression (the standard library's regexp, or text/regex
//     for JavaScript syntax);
//   - you need the rules of a different ignore format (.dockerignore,
//     .npmignore, .eslintignore and similar differ from .gitignore in
//     anchoring and negation): Ignore implements .gitignore only, and
//     giving it another file name does not change its rules.
//
// # Quick start
//
// Compile a pattern once and match slash-separated paths with it:
//
//	p, err := glob.Compile("src/**/*.{go,s}", nil) // nil: default options
//	if err != nil {
//		return err // the pattern is malformed or too large
//	}
//	p.Match("src/x.go")       // true
//	p.Match("src/a/b/y.s")    // true
//	p.Match("src/a/z.c")      // false
//
// Find the matching files of a directory tree; any fs.FS works, such as
// os.DirFS for a real directory:
//
//	files, err := p.Glob(os.DirFS("/home/me/project")) // "src/x.go", ...
//
// Ask whether a path is ignored by the .gitignore files of a tree, or
// walk the tree skipping ignored paths:
//
//	ig, err := glob.LoadIgnore(os.DirFS(repo), nil)
//	ig.Match("build/out.o", false) // false: a file, not a directory
//	err = ig.WalkDir(os.DirFS(repo), ".", func(path string, d fs.DirEntry, err error) error {
//		// called only for paths that are not ignored
//		return err
//	})
//
// # Paths
//
// Patterns and names always use '/' as the separator, on every
// operating system, and '\' in a pattern always escapes the next
// character. Paths from an fs.FS already use '/'; convert operating
// system paths with filepath.ToSlash before matching, and never use a
// Windows path as a pattern. Names are matched exactly as given, without
// cleaning: "a/" and "./a" are not "a".
//
// # Pattern syntax
//
// A Pattern matches a whole name, character by character, where a
// character is a UTF-8 rune (each byte that is not valid UTF-8 counts as
// one character):
//
//   - '*' matches any run of characters except '/', including none.
//   - '?' matches one character except '/'.
//   - '[...]' (a bracket expression) matches one character except '/'
//     from a set. The set lists characters and ranges by code point
//     ("[a-z0-9_]"); a reversed range ("[z-a]") matches nothing. A '!'
//     or '^' right after '[' negates the set. A ']' right after the '['
//     (or after the '!' or '^') is a member, so "[]a]" matches ']' or
//     'a' and "[]-a]" is the range from ']' to 'a'. A '-' first, last,
//     or right after a range is a member ("[a-c-e]" is a-c, '-' and
//     'e'). Inside, '\' escapes the next character. The classes
//     [:alnum:] [:alpha:] [:blank:] [:cntrl:] [:digit:] [:graph:]
//     [:lower:] [:print:] [:punct:] [:space:] [:upper:] [:xdigit:]
//     match ASCII characters of that kind ("[[:digit:]x]").
//   - A run of two or more '*' that is a whole path element ("**",
//     "**/x", "x/**", "x/**/y", and "***" counts the same) matches zero
//     or more whole elements: "**/x" matches "x" and "a/b/x"; "x/**/y"
//     matches "x/y" and "x/a/b/y"; "x/**" matches everything inside x,
//     and "x/", but not "x" itself; "**" alone matches every name. An
//     escaped slash counts as a slash ("**\/x" is "**/x"). Any other
//     run of '*' ("a**b", "**.go") is a single '*'.
//   - '{a,b,...}' matches any of its comma-separated alternatives.
//     Alternatives may be empty ("x{,y}" matches "x" and "xy"), may
//     nest, and may contain '/', wildcards and "**". A brace pair with
//     no comma at its own level ("{a}") and a '}' with no '{' before it
//     are literal. Inside a bracket expression, braces and commas are
//     ordinary members. Precisely: a pattern with braces matches the
//     names that at least one of its expansions (see Expand) matches;
//     so in "a/{*,b}*" the first alternative forms "a/**".
//   - '\' makes the next character literal.
//   - Every other character matches itself.
//
// Malformed patterns are errors (*SyntaxError): a '[' without its ']'
// (also inside braces, so "{a,[}" is an error), an unknown class name,
// a '\' at the end, a '{' without its '}', and the shell's sequence
// expressions ("{1..9}"), which are not supported.
//
// Dot files are ordinary names: "*" matches ".git" and "**" descends
// into ".cache", as with path.Match and in .gitignore files.
// Options.ExplicitDot gives the shell's rule instead, where a leading
// '.' must be written. Matching is case sensitive unless
// Options.IgnoreCase is set; the package never guesses from the
// operating system, because case-insensitive and case-sensitive file
// systems exist on every platform.
//
// For patterns without "**", braces, "[!", classes, and the bracket
// forms path.Match rejects ("[]a]", "[a-]"), Match agrees with
// path.Match, except that a bracket expression never matches '/' here.
//
// # Matching cost
//
// Matching never backtracks. Compile turns the pattern into a
// nondeterministic automaton and Match follows all its possible states
// at once, one name byte at a time, so a match takes time proportional
// to (states x name length) and memory proportional to the states.
// Braces are not expanded: an automaton state is a position in the
// pattern together with one of at most four notes about the run of '*'
// it is in, so there are at most four states per pattern byte. Simple
// patterns (a literal, "*.go", "prefix*", "**/name") are matched without
// the automaton. The Options limits bound pattern length, brace
// expansions and brace nesting, so a hostile pattern cannot take
// unbounded time or memory.
//
// # Gitignore
//
// Ignore reads .gitignore rules from files, lines or a whole tree, and
// answers whether a path is ignored (Match) and why (Check). Its rules,
// precedence and cost are documented on the type. Ignore compares bytes
// and folds only ASCII letters, as git does; Pattern compares UTF-8
// characters and folds all letters.
//
// # Concurrency
//
// All package-level functions are safe for concurrent use. A Pattern is
// immutable and safe for concurrent use. An Ignore is safe for
// concurrent use once rules are no longer being added.
//
// # Status
//
// Experimental: this is an API sketch and nothing is implemented yet.
// No stub silently does nothing:
//
//   - Panic with "glob: unimplemented" (no error result): QuoteMeta,
//     QuoteIgnore, Pattern.Match, Pattern.CouldMatchUnder,
//     Pattern.LiteralPrefix, Ignore.Match, Ignore.Check and Ignore.Rules.
//     MustCompile panics with the error from Compile.
//   - Return an error matching errors.ErrUnsupported: Compile, Match,
//     Glob, Expand, LoadIgnore, Pattern.Glob, Pattern.WalkDir,
//     Ignore.AddFS, Ignore.AddFile, Ignore.AddLines and Ignore.WalkDir.
//   - Implemented: NewIgnore, Pattern.String and the SyntaxError methods.
//
// Behaviour is to be checked against git's own matcher and
// git check-ignore, and brace expansion against bash.
package glob
