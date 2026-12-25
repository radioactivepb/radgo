// Package editorconfig finds the .editorconfig files that apply to a
// file and returns its EditorConfig settings (https://editorconfig.org):
// indent style and size, tab width, end of line, charset, trimming of
// trailing white space, final newline and maximum line length.
//
// # When to use it
//
// Use it in editors, formatters and linters that should follow a
// project's .editorconfig files. It implements the "core" of the
// EditorConfig spec: finding files, the glob dialect of section names,
// root = true and precedence. Applying the settings to text (converting
// indentation, line endings or charsets) is left to the caller; see
// text/textenc for charsets.
//
// # Quick start
//
//	props, err := editorconfig.Find("/home/me/project/src/main.go", nil)
//	if err != nil {
//		return err // an .editorconfig file was too large, or reading one failed
//	}
//	s := props.Settings()
//	if s.IndentStyle == "space" && s.IndentSize > 0 {
//		// indent with s.IndentSize spaces
//	}
//	lang := props["spelling_language"] // a property the spec does not type
//
// FindFS does the same inside an fs.FS, and Match tests one section
// glob against a path.
//
// # How files are found and merged
//
// Find reads the .editorconfig file of the file's directory, then of
// each parent directory, until it reads one whose preamble (the lines
// before the first section) has root = true, or reaches the file system
// root. Properties of nearer files override those of farther ones;
// within a file, later sections override earlier ones. A property set
// to "unset" is reported as "unset" (as the EditorConfig cores do) and
// Settings treats it as not set.
//
// The file format is the spec's: lines are trimmed; blank lines and
// lines starting with '#' or ';' are skipped; "[glob]" starts a
// section; "key = value" sets a property (names are case-insensitive).
// There are no inline comments: "a = b ; c" sets a to "b ; c". A line
// starting with '[' that is not a valid header (such as "[a#b]" or
// "[]") starts a section that matches nothing, so the pairs under it
// apply nowhere; the cores would add them to the section before it. Any
// other line is ignored. A UTF-8 byte order mark at the start is
// skipped. Keys over 1024 bytes and values over 4096 bytes are ignored,
// and a section name over 4096 bytes matches nothing (the spec's
// limits).
//
// # Section globs
//
// A section name without '/' matches the file name in the
// .editorconfig file's directory or any directory below it. A name with
// a '/' is matched against the path relative to that directory; a
// leading '/' only marks it so ("/src/*.go" is "src/*.go"). In a glob:
//
//   - '*' matches any characters except '/', including none;
//   - '**' matches any characters, '/' included; "a/**/b" matches
//     "a/b" too;
//   - '?' matches one character except '/';
//   - "[name]" matches one character of name, "[!name]" (or "[^name]")
//     one character not in name and not '/'; name may hold ranges such
//     as "a-z". A '[' with no ']' after it, or with a '/' before its
//     ']', is an ordinary character;
//   - "{s1,s2,s3}" matches any of the strings, which may be empty and
//     may hold globs and nested braces; braces without a comma ("{a}")
//     and unbalanced braces are ordinary characters;
//   - "{num1..num2}" matches an integer from num1 to num2 (either may
//     be negative), written without leading zeros. "0" itself counts
//     as a leading zero and never matches, as in the cores;
//   - '\' makes the next character ordinary ("\*", "\[", "\{").
//
// Matching is case-sensitive on every system, as in the cores on Unix
// (editorconfig-vim folds case on Windows; this package does not
// guess from the operating system).
//
// # Untrusted input
//
// An .editorconfig file comes with a cloned repository, so it is
// untrusted. Files over Options.MaxFileSize (DefaultMaxFileSize, 256
// KiB) are refused with ErrTooLarge. Globs are matched with Go's
// regexp package, which runs in time linear in the path length; each
// Find compiles the globs of the sections that have properties, so a
// hostile file at the size limit, with thousands of sections, costs
// a few hundred milliseconds per call. Numbers above 65536 in Settings
// are treated as not set.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Globs, parsing, precedence and the core defaults pass
// the EditorConfig core tests (editorconfig-core-test, vendored in
// testdata/core-test) except the command-line tests; behaviour beyond
// them follows editorconfig-core-py and the editorconfig-vim core except
// where the package doc above says otherwise. Find is tested on Linux,
// and on GitHub's Windows and macOS machines, not by hand on either.
package editorconfig
