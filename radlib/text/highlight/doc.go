// Package highlight is a syntax highlighter for TextMate grammars and
// VS Code colour themes: the same grammars (.tmLanguage.json or XML
// .tmLanguage) and themes (.json or .tmTheme) that VS Code, Sublime Text,
// Shiki and GitHub's Linguist use, so any language with a grammar works.
//
// The tokenizer is a port of vscode-textmate and gives the same tokens and
// scopes, and the theme matcher gives the same styles as VS Code. Grammar
// regular expressions use Oniguruma syntax; they are compiled with
// text/regex's CompileOniguruma, so no C library is involved.
//
// # Use
//
// Subpackage grammars bundles grammars for common languages (Markdown,
// Go, JSON, JavaScript/TypeScript, Python, Rust, shell, YAML, TOML, HTML,
// CSS, C, diff) and subpackage themes bundles Dark+, Light+ and others:
//
//	g := grammars.ForFile("main.go", "")
//	highlight.WriteHTML(w, g, themes.ForMode(dark), text)
//
// For other grammars, add them to a Registry, then look one up by scope name or file name:
//
//	reg := highlight.NewRegistry()
//	reg.Add(goGrammarJSON)
//	g := reg.ForFile("main.go", firstLine)
//
// Tokenize line by line, passing each line's end State to the next line.
// Tokens give byte offsets into the line and the scope stack, outermost
// first ("source.go", "string.quoted.double.go"):
//
//	var st *highlight.State
//	for _, line := range lines {
//		var toks []highlight.Token
//		toks, st = g.TokenizeLine(line, st)
//		...
//	}
//
// Grammar.Tokenize does the same for a whole text. A Theme turns scopes
// into a Style (colours and font style): Theme.Style for one token,
// Theme.Spans for a line, WriteHTML for a whole text as HTML.
//
// # Editors
//
// A Highlighter keeps the tokens of a text/buffer Buffer current as it is
// edited. It tokenizes lazily up to the lines asked for and, after an edit,
// re-tokenizes only until the tokenizer state is back to what it was, so a
// keystroke usually costs one line. Call Highlighter.Advance from idle time
// to tokenize ahead.
//
// # Limits
//
// Lines longer than DefaultMaxLineLength bytes are not tokenized, by
// TokenizeLine, Tokenize, WriteHTML and the Highlighter alike, and come
// back as one token with the scopes open at the start of the line (the
// grammar's root scope on the first line), as VS Code does; the state
// carries over to the next line unchanged. Only the Highlighter can
// change the limit (Highlighter.MaxLineLength; negative for none, for
// trusted text). The limit is there because the time to tokenize one
// line grows with the square of its length for many grammars: a rule's
// lookahead may read to the end of the line for every token (200 KB of
// minified JavaScript on one line took 30 s). A line under the limit
// takes well under a second for ordinary code; text written to be slow
// is stopped by the step budget below.
//
// The regular expression searches of one line also share a budget of
// DefaultMaxLineSteps steps, about 0.5 to 1.5 s of tokenizing: when a
// line under the length limit still runs out of it, the rest of that line
// is one token with the scopes open at that point and the state carries over
// unchanged, as for an over-long line. A Highlighter with a negative
// MaxLineLength turns both limits off. Each regular expression search is
// bounded too, so a pathological grammar pattern makes a token plain
// rather than stalling; Registry.Errors lists patterns that failed to
// compile.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package highlight
