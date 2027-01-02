package docscheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type recipe struct {
	task    string
	pkg     string   // directory from the root
	names   []string // Func, Type or Type.Member
	example string   // file from the root
	fn      string
}

var (
	pkgCell  = regexp.MustCompile(`^\[[^\]]+\]\(\.\./([^)]+)\)$`)
	exCell   = regexp.MustCompile(`^\[(Example\w*)\]\(\.\./([^)]+)\)$`)
	nameSpan = regexp.MustCompile("`([^`]+)`")
)

func recipes(t *testing.T, cookbook string) []recipe {
	var rs []recipe
	for _, line := range strings.Split(cookbook, "\n") {
		c := strings.Split(strings.Trim(line, "| "), "|")
		if !strings.HasPrefix(line, "|") || len(c) != 4 {
			continue
		}
		for i := range c {
			c[i] = strings.TrimSpace(c[i])
		}
		if c[0] == "Task" || strings.HasPrefix(c[0], "---") {
			continue
		}
		p, e := pkgCell.FindStringSubmatch(c[1]), exCell.FindStringSubmatch(c[3])
		if p == nil || e == nil {
			t.Fatalf("cookbook row not understood: %s", line)
		}
		r := recipe{task: c[0], pkg: p[1], fn: e[1], example: e[2]}
		for _, m := range nameSpan.FindAllStringSubmatch(c[2], -1) {
			r.names = append(r.names, m[1])
		}
		rs = append(rs, r)
	}
	return rs
}

// declared returns the exported names of the Go files that match glob:
// "Func", "Type", "Type.Method", "Type.Field" and, for test files,
// their Example functions.
func declared(t *testing.T, glob string) map[string]bool {
	files, err := filepath.Glob(filepath.Join(root, glob))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				name := d.Name.Name
				if d.Recv != nil {
					name = receiver(d.Recv.List[0].Type) + "." + name
				}
				names[name] = true
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.ValueSpec:
						for _, n := range s.Names {
							names[n.Name] = true
						}
					case *ast.TypeSpec:
						names[s.Name.Name] = true
						var fields *ast.FieldList
						switch typ := s.Type.(type) {
						case *ast.StructType:
							fields = typ.Fields
						case *ast.InterfaceType:
							fields = typ.Methods
						}
						if fields == nil {
							continue
						}
						for _, fd := range fields.List {
							for _, n := range fd.Names {
								names[s.Name.Name+"."+n.Name] = true
							}
						}
					}
				}
			}
		}
	}
	return names
}

func receiver(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return receiver(e.X)
	case *ast.IndexExpr:
		return receiver(e.X)
	case *ast.IndexListExpr:
		return receiver(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}

func TestCookbook(t *testing.T) {
	rs := recipes(t, read(t, "docs/cookbook.md"))
	if len(rs) < 20 {
		t.Fatalf("only %d recipes read from docs/cookbook.md", len(rs))
	}
	for _, r := range rs {
		// Names are looked for in every file of the package: some exist
		// on one system only.
		names := declared(t, path.Join(r.pkg, "*.go"))
		for _, n := range r.names {
			if !names[n] {
				t.Errorf("%q: %s has no %s", r.task, r.pkg, n)
			}
		}
		if _, err := os.Stat(filepath.Join(root, r.example)); err != nil {
			t.Errorf("%q: %v", r.task, err)
			continue
		}
		if !declared(t, r.example)[r.fn] {
			t.Errorf("%q: %s has no func %s", r.task, r.example, r.fn)
		}
	}
}
