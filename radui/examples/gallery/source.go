package main

import (
	"embed"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

//go:embed demo_*.go
var demoFiles embed.FS

// sources holds the body of every function in the demo files by name,
// without the braces and one tab to the left.
var sources = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	names, err := fs.Glob(demoFiles, "*.go")
	if err != nil {
		panic(err)
	}
	for _, name := range names {
		src, err := demoFiles.ReadFile(name)
		if err != nil {
			panic(err)
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, src, parser.SkipObjectResolution)
		if err != nil {
			panic(err) // the program was built from this file
		}
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok || f.Recv != nil || f.Body == nil {
				continue
			}
			body := string(src[set.Position(f.Body.Lbrace).Offset+1 : set.Position(f.Body.Rbrace).Offset])
			lines := strings.Split(strings.Trim(body, "\r\n"), "\n")
			for i, l := range lines {
				lines[i] = strings.TrimPrefix(strings.TrimSuffix(l, "\r"), "\t")
			}
			out[f.Name.Name] = strings.TrimRight(strings.Join(lines, "\n"), "\t\n")
		}
	}
	return out
})

// sourceOf returns the code of fn, a function of the demo files.
func sourceOf(fn any) string {
	name := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
	return sources()[name[strings.LastIndexByte(name, '.')+1:]]
}
