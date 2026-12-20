package widget

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// docPackages are the directories whose exported API must be documented:
// this package and its public subpackages.
var docPackages = []string{".", "icon", "pdfexport", "spellcheck", "syntax"}

// TestExportedFuncsDocumented fails when an exported function or method in
// the package has no doc comment, so the docs pass stays done.
func TestExportedFuncsDocumented(t *testing.T) {
	for _, f := range parseDocFiles(t, ".") {
		for _, d := range f.file.Decls {
			if g, ok := d.(*ast.FuncDecl); ok && g.Name.IsExported() && g.Doc == nil {
				t.Errorf("%s: exported %s has no doc comment", f.fs.Position(g.Pos()), g.Name.Name)
			}
		}
	}
}

// TestExportedAPIDocumented extends TestExportedFuncsDocumented to the
// subpackages and to everything else exported: types, constants and
// variables, the exported fields of exported structs and the methods of
// exported interfaces.
//
// A field or method is documented by a comment of its own (above it or
// at the end of its line) or by the comment of the field or method that
// starts its group of consecutive lines, as in
//
//	// MinW, MinH, MaxW and MaxH bound the measured size.
//	MinW, MinH float64
//	MaxW, MaxH float64
//
// A type declared on one line (type Size struct{ W, H float64 }), and an
// interface with one method, are documented by the type's own comment.
// A method of an unexported type needs no comment unless the type is
// embedded in an exported struct, which makes the method part of that
// struct's API.
func TestExportedAPIDocumented(t *testing.T) {
	for _, dir := range docPackages {
		files := parseDocFiles(t, dir)
		embedded := embeddedTypes(files)
		for _, f := range files {
			for _, d := range f.file.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if dir == "." || !d.Name.IsExported() || d.Doc != nil {
						continue // "." is TestExportedFuncsDocumented's
					}
					if r := receiverName(d); r == "" || ast.IsExported(r) || embedded[r] {
						t.Errorf("%s: exported %s has no doc comment", f.fs.Position(d.Pos()), d.Name.Name)
					}
				case *ast.GenDecl:
					checkGenDecl(t, f, d)
				}
			}
		}
	}
}

type docFile struct {
	fs   *token.FileSet
	file *ast.File
}

// parseDocFiles parses the non-test Go files of dir.
func parseDocFiles(t *testing.T, dir string) []docFile {
	t.Helper()
	fs := token.NewFileSet()
	pkgs, err := parser.ParseDir(fs, dir, func(i os.FileInfo) bool { return !strings.HasSuffix(i.Name(), "_test.go") }, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var out []docFile
	for _, p := range pkgs {
		for _, f := range p.Files {
			out = append(out, docFile{fs, f})
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: no Go files", dir)
	}
	return out
}

// embeddedTypes returns the unexported types embedded in exported
// structs.
func embeddedTypes(files []docFile) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f.file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !ts.Name.IsExported() {
				return true
			}
			if st, ok := ts.Type.(*ast.StructType); ok {
				for _, fd := range st.Fields.List {
					if len(fd.Names) == 0 {
						if id, ok := baseType(fd.Type).(*ast.Ident); ok && !id.IsExported() {
							out[id.Name] = true
						}
					}
				}
			}
			return true
		})
	}
	return out
}

// receiverName returns the name of d's receiver type, or "" for a
// function.
func receiverName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return ""
	}
	if id, ok := baseType(d.Recv.List[0].Type).(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// baseType strips pointers and type arguments from a type expression.
func baseType(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return e
		}
	}
}

func checkGenDecl(t *testing.T, f docFile, g *ast.GenDecl) {
	t.Helper()
	for _, s := range g.Specs {
		switch s := s.(type) {
		case *ast.ValueSpec:
			for _, n := range s.Names {
				if n.IsExported() && g.Doc == nil && s.Doc == nil && s.Comment == nil {
					t.Errorf("%s: exported %s has no doc comment", f.fs.Position(n.Pos()), n.Name)
				}
			}
		case *ast.TypeSpec:
			if !s.Name.IsExported() {
				continue
			}
			if g.Doc == nil && s.Doc == nil {
				t.Errorf("%s: exported type %s has no doc comment", f.fs.Position(s.Pos()), s.Name.Name)
			}
			if f.fs.Position(s.Pos()).Line == f.fs.Position(s.End()).Line {
				continue // one line: the type's comment covers it
			}
			switch x := s.Type.(type) {
			case *ast.StructType:
				checkFields(t, f, s.Name.Name, x.Fields)
			case *ast.InterfaceType:
				methods := 0
				for _, m := range x.Methods.List {
					methods += len(m.Names)
				}
				if methods > 1 {
					checkFields(t, f, s.Name.Name, x.Methods)
				}
			}
		}
	}
}

// checkFields reports exported fields (or interface methods) with no
// comment of their own or of their group.
func checkFields(t *testing.T, f docFile, typ string, fl *ast.FieldList) {
	t.Helper()
	groupDoc, prevEnd := false, -1
	for _, fd := range fl.List {
		line := f.fs.Position(fd.Pos()).Line
		if fd.Doc != nil {
			line = f.fs.Position(fd.Doc.Pos()).Line
		}
		if line != prevEnd+1 {
			groupDoc = false // a blank line starts a new group
		}
		prevEnd = f.fs.Position(fd.End()).Line
		if fd.Doc != nil || fd.Comment != nil {
			groupDoc = true
		}
		if groupDoc || len(fd.Names) == 0 {
			continue
		}
		for _, n := range fd.Names {
			if n.IsExported() {
				t.Errorf("%s: %s.%s has no doc comment", f.fs.Position(n.Pos()), typ, n.Name)
			}
		}
	}
}
