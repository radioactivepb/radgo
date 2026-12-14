package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Package status (API.md, "Stability and experimental packages"; radlib
// #97): every public library package says in its package doc whether it is
// inside the v2 compatibility promise. The status line is a line of the
// package doc that starts, after leading spaces, with "Stable:" or
// "Experimental:", by convention under a "# Status" heading.

// Package statuses returned by docStatus.
const (
	statusNone         = ""
	statusStable       = "Stable"
	statusExperimental = "Experimental"
	statusBoth         = "both"
)

// docStatus reports the status a package doc comment declares.
func docStatus(doc string) string {
	stable, exp := false, false
	for _, line := range strings.Split(doc, "\n") {
		t := strings.TrimSpace(line)
		stable = stable || strings.HasPrefix(t, "Stable:")
		exp = exp || strings.HasPrefix(t, "Experimental:")
	}
	switch {
	case stable && exp:
		return statusBoth
	case stable:
		return statusStable
	case exp:
		return statusExperimental
	}
	return statusNone
}

// checkStatus walks the module rooted at root and returns one problem per
// public library package whose doc has no status line, or both. Internal
// packages (including internal/sketch), commands (package main), testdata
// and directories starting with "." or "_" are skipped, as the go tool
// skips them. Every non-test file's package doc counts, whatever its build
// constraints, as go doc shows them all.
func checkStatus(root string) ([]string, error) {
	var problems []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if path != root {
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "internal" {
				return filepath.SkipDir
			}
			// A nested module is not part of this one.
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
		}
		files, err := filepath.Glob(filepath.Join(path, "*.go"))
		if err != nil {
			return err
		}
		var doc strings.Builder
		lib := false
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.PackageClauseOnly|parser.ParseComments)
			if err != nil {
				return err
			}
			if af.Name.Name == "main" {
				continue // a command, or a //go:build ignore generator
			}
			lib = true
			if af.Doc != nil {
				doc.WriteString(af.Doc.Text())
			}
		}
		if !lib {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		switch docStatus(doc.String()) {
		case statusNone:
			problems = append(problems, fmt.Sprintf("%s: package doc has no status line (\"Stable: ...\" or \"Experimental: ...\" under # Status)", rel))
		case statusBoth:
			problems = append(problems, fmt.Sprintf("%s: package doc has both a Stable: and an Experimental: line", rel))
		}
		return nil
	})
	sort.Strings(problems)
	return problems, err
}
