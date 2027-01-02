package grammars

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/highlight"
)

// samples has a line per language and a scope the line must produce.
var samples = map[string][2]string{
	"markdown":    {"# Title", "heading.1.markdown"},
	"go":          {"func main() {}", "keyword.function.go"},
	"json":        {`{"a": 1}`, "support.type.property-name.json"},
	"javascript":  {"const x = 1;", "storage.type.js"},
	"jsx":         {"const e = <div/>;", "entity.name.tag.js.jsx"},
	"typescript":  {"let x: number = 1;", "support.type.primitive.ts"},
	"tsx":         {"const e = <div/>;", "entity.name.tag.tsx"},
	"python":      {"def f(): pass", "storage.type.function.python"},
	"rust":        {"fn main() {}", "keyword.other.fn.rust"},
	"shellscript": {"echo $HOME", "variable.other.normal.shell"},
	"yaml":        {"key: value", "entity.name.tag.yaml"},
	"toml":        {"[table]", "entity.name.section.toml"},
	"html":        {"<p class=x>", "entity.name.tag.html"},
	"css":         {"a { color: red }", "support.type.property-name.css"},
	"c":           {"int main(void);", "storage.type.built-in.primitive.c"},
	"diff":        {"+added", "markup.inserted.diff"},
}

func hasScope(toks []highlight.Token, scope string) bool {
	for _, t := range toks {
		for _, s := range t.Scopes {
			if s == scope {
				return true
			}
		}
	}
	return false
}

func TestAll(t *testing.T) {
	r := Default()
	for _, l := range Languages() {
		s, ok := samples[l.Name]
		if !ok {
			t.Errorf("%s: no sample", l.Name)
			continue
		}
		g := Grammar(l.Name)
		if g == nil || g.ScopeName() != l.Scope {
			t.Fatalf("%s: grammar %v", l.Name, g)
		}
		toks, _ := g.TokenizeLine(s[0], nil)
		if !hasScope(toks, s[1]) {
			t.Errorf("%s: %q lacks %s: %v", l.Name, s[0], s[1], toks)
		}
	}
	if errs := r.Errors(); len(errs) > 0 {
		t.Errorf("regexps that failed to compile: %v", errs)
	}
}

func TestMarkdownFences(t *testing.T) {
	g := Grammar("markdown")
	for _, c := range []struct{ fence, line, scope string }{
		{"go", "func f() {}", "keyword.function.go"},
		{"python", "def f(): pass", "storage.type.function.python"},
		{"ts", "let x: number", "support.type.primitive.ts"},
		{"rust", "fn f() {}", "keyword.other.fn.rust"},
		{"sh", "echo hi", "support.function.builtin.shell"},
		{"json", `{"a":1}`, "support.type.property-name.json"},
		{"yaml", "a: b", "entity.name.tag.yaml"},
		{"diff", "+x", "markup.inserted.diff"},
	} {
		var st *highlight.State
		_, st = g.TokenizeLine("```"+c.fence, st)
		toks, _ := g.TokenizeLine(c.line, st)
		if !hasScope(toks, c.scope) {
			t.Errorf("fence %s: %v", c.fence, toks)
		}
	}
}

func TestLookup(t *testing.T) {
	for in, want := range map[string]string{
		"Go": "go", "golang": "go", "py": "python", "TypeScript": "typescript",
		"sh": "shellscript", "Shell": "shellscript", "yml": "yaml", "patch": "diff",
	} {
		if l, ok := Lookup(in); !ok || l.Name != want {
			t.Errorf("Lookup(%q) = %v, %v", in, l.Name, ok)
		}
	}
	if _, ok := Lookup("cobol"); ok {
		t.Error("cobol found")
	}
	for in, want := range map[string]string{
		"go": "go", "rust title=main.rs": "rust", "{.python .numberLines}": "python",
		"js,linenos": "js", "  Go  ": "go", "": "",
	} {
		if got := FenceLanguage(in); got != want {
			t.Errorf("FenceLanguage(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{
		"main.go": "go", "/a/b/README.MD": "markdown", `C:\x\app.tsx`: "tsx",
		".bashrc": "shellscript", "Cargo.lock": "toml", "x.h": "c",
	} {
		if l, ok := LanguageForFile(in); !ok || l.Name != want {
			t.Errorf("LanguageForFile(%q) = %v, %v", in, l.Name, ok)
		}
	}
	if g := ForFile("script", "#!/bin/bash"); g == nil || g.ScopeName() != "source.shell" {
		t.Errorf("shebang: %v", g)
	}
	for in, want := range map[string]string{
		"#!/bin/sh": "shellscript", "#!/usr/bin/env python3": "python", "#! /usr/bin/env -S node --x": "javascript",
		"#!/usr/bin/zsh -f": "shellscript",
	} {
		if l, ok := LanguageForFirstLine(in); !ok || l.Name != want {
			t.Errorf("LanguageForFirstLine(%q) = %v, %v", in, l.Name, ok)
		}
	}
	if _, ok := LanguageForFirstLine("hello"); ok {
		t.Error("plain first line matched")
	}
	if g := ForFile("notes.txt", ""); g != nil {
		t.Errorf("notes.txt: %v", g.ScopeName())
	}
	r := New()
	if g := r.ForFile("lib.rs", ""); g == nil || g.ScopeName() != "source.rust" {
		t.Errorf("Registry.ForFile: %v", g)
	}
}

func TestLongMarkdown(t *testing.T) {
	// A document mixing every fence kind tokenizes without errors.
	var b strings.Builder
	for _, l := range Languages() {
		s := samples[l.Name]
		b.WriteString("text *em* `code`\n```" + l.Name + "\n" + s[0] + "\n```\n")
	}
	toks := Grammar("md").Tokenize(b.String())
	if len(toks) < 4*len(Languages()) {
		t.Fatalf("%d lines", len(toks))
	}
}

// TestUnparsed: what Register says of the grammars instead of parsing them
// is what they have.
func TestUnparsed(t *testing.T) {
	for _, l := range Languages() {
		src, err := Source(l)
		if err != nil {
			t.Fatal(err)
		}
		var g struct {
			ScopeName, FirstLineMatch string
			FileTypes, InjectTo       []string
		}
		if err := json.Unmarshal(src, &g); err != nil {
			t.Fatal(err)
		}
		own := ownTypes[l.Name]
		if g.ScopeName != l.Scope || g.FirstLineMatch != own.firstLine || !slices.Equal(g.FileTypes, own.fileTypes) || len(g.InjectTo) > 0 {
			t.Errorf("%s has %+v, and is registered as %q, %+v", l.Name, g, l.Scope, own)
		}
	}
	// So files are told by them, with no grammar parsed yet.
	r := New()
	for _, f := range [][2]string{{"a.rviz", ""}, {"", "%YAML 1.2"}} {
		if g := r.ForFile(f[0], f[1]); g == nil || g.Name() != "yaml" {
			t.Errorf("ForFile(%q) = %v, want YAML", f, g)
		}
	}
}

// TestRegisterIsCheap: a program that highlights one language doesn't parse
// the others.
func TestRegisterIsCheap(t *testing.T) {
	if n := testing.AllocsPerRun(5, func() { New() }); n > 2000 {
		t.Errorf("New allocates %.0f times: does it parse the grammars?", n)
	}
}
