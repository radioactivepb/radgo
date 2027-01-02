// Package grammars bundles TextMate grammars for common languages, ready
// to use with text/highlight: Markdown, Go, JSON, JavaScript, JSX,
// TypeScript, TSX, Python, Rust, shell, YAML, TOML, HTML, CSS, C and
// diff.
//
// The grammars are the ones VS Code ships (MIT) and, for YAML and TOML,
// the TextMate bundles (a permissive license); data/SOURCES.md names each
// upstream file and data/LICENSE.* hold the licenses. They are embedded
// compressed and parsed only when first used.
//
// The simplest use is through the shared registry:
//
//	g := grammars.ForFile("main.go", "")    // by file name (or "#!" line)
//	g = grammars.Grammar("py")               // by name or alias
//	g = grammars.Grammar(grammars.FenceLanguage("rust title=x")) // a Markdown fence
//
// Markdown highlighting covers fenced code in every bundled language. To
// add grammars of your own, start from New, which returns a fresh
// highlight.Registry with every bundled grammar already in it, or call
// Register on a registry you have.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package grammars

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io"
	"path"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/internal/lazyhook"
)

//go:embed data/*.json.gz
var data embed.FS

// A Language describes a bundled grammar.
type Language struct {
	Name       string   // lower-case identifier: "go", "typescript", "shellscript"
	Title      string   // display name: "Go", "TypeScript", "Shell"
	Scope      string   // the grammar's scope name: "source.go"
	Aliases    []string // other names, as used in Markdown fences: "golang", "ts", "sh"
	Extensions []string // file extensions without the dot
	Filenames  []string // whole file names, such as "Makefile" or ".bashrc"
}

var languages = []Language{
	{"markdown", "Markdown", "text.html.markdown", []string{"md", "mkd"}, []string{"md", "markdown", "mdown", "mkd", "mkdn", "mdwn", "mdtxt", "mdtext"}, nil},
	{"go", "Go", "source.go", []string{"golang"}, []string{"go"}, nil},
	{"json", "JSON", "source.json", []string{"jsonc", "json5", "jsonl"}, []string{"json", "jsonc", "json5", "jsonl", "webmanifest", "code-workspace"}, []string{".babelrc", ".eslintrc", ".prettierrc", "composer.lock"}},
	{"javascript", "JavaScript", "source.js", []string{"js", "cjs", "mjs", "node"}, []string{"js", "cjs", "mjs", "es6"}, nil},
	{"jsx", "JavaScript JSX", "source.js.jsx", []string{"javascriptreact"}, []string{"jsx"}, nil},
	{"typescript", "TypeScript", "source.ts", []string{"ts", "cts", "mts"}, []string{"ts", "cts", "mts"}, nil},
	{"tsx", "TSX", "source.tsx", []string{"typescriptreact"}, []string{"tsx"}, nil},
	{"python", "Python", "source.python", []string{"py", "python3", "py3", "gyp"}, []string{"py", "pyi", "pyw", "pyx", "gyp", "gypi"}, []string{"SConstruct", "SConscript"}},
	{"rust", "Rust", "source.rust", []string{"rs"}, []string{"rs"}, nil},
	{"shellscript", "Shell", "source.shell", []string{"sh", "bash", "shell", "zsh", "ksh", "console", "shellsession"}, []string{"sh", "bash", "zsh", "ksh", "ebuild", "eclass"}, []string{".bashrc", ".bash_profile", ".bash_login", ".bash_logout", ".profile", ".zshrc", ".zprofile", ".zshenv", "PKGBUILD", "APKBUILD"}},
	{"yaml", "YAML", "source.yaml", []string{"yml"}, []string{"yaml", "yml"}, []string{".clang-format", ".clangd"}},
	{"toml", "TOML", "source.toml", nil, []string{"toml"}, []string{"Cargo.lock", "Pipfile", "poetry.lock"}},
	{"html", "HTML", "text.html.basic", []string{"htm", "xhtml"}, []string{"html", "htm", "xhtml", "shtml"}, nil},
	{"css", "CSS", "source.css", nil, []string{"css"}, nil},
	{"c", "C", "source.c", []string{"h"}, []string{"c", "h"}, nil},
	{"diff", "Diff", "source.diff", []string{"patch", "udiff"}, []string{"diff", "patch", "rej"}, nil},
}

var (
	byName = map[string]int{}
	byExt  = map[string]int{}
	byFile = map[string]int{}
)

func init() {
	for i, l := range languages {
		byName[l.Name] = i
		byName[strings.ToLower(l.Title)] = i
		for _, a := range l.Aliases {
			byName[a] = i
		}
		for _, e := range l.Extensions {
			byExt[e] = i
		}
		for _, f := range l.Filenames {
			byFile[f] = i
		}
	}
}

// Languages returns the bundled languages.
func Languages() []Language {
	out := make([]Language, len(languages))
	copy(out, languages)
	return out
}

// Lookup finds a language by name, title or alias, ignoring case:
// "Go", "golang", "py", "TypeScript", "sh".
func Lookup(name string) (Language, bool) {
	i, ok := byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Language{}, false
	}
	return languages[i], true
}

// FenceLanguage extracts the language name from a Markdown code fence's
// info string: "go", "rust title=main.rs", "{.python .numberLines}" and
// "js,linenos" give "go", "rust", "python" and "js". Pass the result to
// Lookup or Grammar.
func FenceLanguage(info string) string {
	s := strings.TrimSpace(info)
	s = strings.TrimPrefix(s, "{")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, ".")
	if i := strings.IndexAny(s, " \t,{}"); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(s)
}

// LanguageForFile finds the language of a file by its name (a path is
// fine): whole names such as "Makefile" first, then the extension,
// ignoring case.
func LanguageForFile(name string) (Language, bool) {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	if i, ok := byFile[base]; ok {
		return languages[i], true
	}
	if j := strings.LastIndexByte(base, '.'); j >= 0 {
		if i, ok := byExt[strings.ToLower(base[j+1:])]; ok {
			return languages[i], true
		}
	}
	return Language{}, false
}

// interpreters maps "#!" interpreters to languages.
var interpreters = map[string]string{
	"sh": "shellscript", "bash": "shellscript", "zsh": "shellscript", "ksh": "shellscript",
	"dash": "shellscript", "ash": "shellscript", "mksh": "shellscript",
	"python": "python", "python2": "python", "python3": "python", "pypy": "python", "pypy3": "python",
	"node": "javascript", "nodejs": "javascript", "bun": "javascript",
	"deno": "typescript", "ts-node": "typescript", "tsx": "typescript",
}

// LanguageForFirstLine finds the language of a script from its "#!"
// line: "#!/bin/sh", "#!/usr/bin/env python3".
func LanguageForFirstLine(line string) (Language, bool) {
	rest, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return Language{}, false
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		return Language{}, false
	}
	prog := path.Base(f[0])
	if prog == "env" {
		prog = ""
		for _, a := range f[1:] {
			if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") {
				prog = path.Base(a)
				break
			}
		}
	}
	name, ok := interpreters[prog]
	if !ok {
		// python3.12, pypy3.10 and the like.
		if i := strings.IndexAny(prog, "0123456789"); i > 0 {
			name, ok = interpreters[prog[:i]]
		}
	}
	if !ok {
		return Language{}, false
	}
	return languages[byName[name]], true
}

// Source returns the grammar's JSON (.tmLanguage.json) source, for
// registries of your own or to derive a modified grammar.
func Source(l Language) ([]byte, error) {
	z, err := data.ReadFile("data/" + l.Name + ".json.gz")
	if err != nil {
		return nil, err
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// ownTypes has the fileTypes and firstLineMatch of the grammars that have
// any, so that they need not be parsed for them. A test compares them.
var ownTypes = map[string]struct {
	fileTypes []string
	firstLine string
}{
	"toml": {[]string{"toml"}, ""},
	"yaml": {[]string{"yaml", "yml", "rviz", "reek", "clang-format", "yaml-tmlanguage", "syntax", "sublime-syntax"}, `^%YAML( ?1.\d+)?`},
}

// Register adds every bundled grammar to r, with its file extensions and
// names (Registry.AddFileTypes), so r.ForFile finds them too. Each is
// parsed when it is first used. The error is always nil.
func Register(r *highlight.Registry) error {
	for _, l := range languages {
		g := lazyhook.Grammar{Scope: l.Scope, Source: func() ([]byte, error) { return Source(l) }}
		if own, ok := ownTypes[l.Name]; ok {
			g.FileTypes, g.FirstLine = own.fileTypes, own.firstLine
		}
		lazyhook.Add(r, g)
		r.AddFileTypes(l.Scope, l.Extensions...)
		r.AddFileTypes(l.Scope, l.Filenames...)
	}
	return nil
}

// New returns a new registry holding every bundled grammar. Add your own
// grammars to it; one with the scope name of a bundled grammar replaces
// it.
func New() *highlight.Registry {
	r := highlight.NewRegistry()
	if err := Register(r); err != nil {
		panic("grammars: bundled data: " + err.Error())
	}
	return r
}

var (
	defOnce sync.Once
	def     *highlight.Registry
)

// Default returns a registry shared by the whole program holding every
// bundled grammar. It is safe for concurrent use; add grammars to a
// registry from New rather than to this one.
func Default() *highlight.Registry {
	defOnce.Do(func() { def = New() })
	return def
}

// Grammar returns the bundled grammar for a language name, title or alias
// (see Lookup) from the shared registry, or nil.
func Grammar(name string) *highlight.Grammar {
	l, ok := Lookup(name)
	if !ok {
		return nil
	}
	g, _ := Default().Grammar(l.Scope)
	return g
}

// ForFile returns the bundled grammar for a file from the shared
// registry: by name (see LanguageForFile) or, failing that, by its first
// line ("#!/bin/sh"; see LanguageForFirstLine; pass "" to skip). It
// returns nil if none fits.
func ForFile(name, firstLine string) *highlight.Grammar {
	l, ok := LanguageForFile(name)
	if !ok {
		l, ok = LanguageForFirstLine(firstLine)
	}
	if !ok {
		if firstLine == "" {
			return nil
		}
		return Default().ForFile("", firstLine)
	}
	g, _ := Default().Grammar(l.Scope)
	return g
}
