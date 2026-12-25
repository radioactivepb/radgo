package main

import (
	"go/ast"
	"go/token"
	"regexp"
)

// A name carries its own status when its doc comment says so: a line or a
// sentence that starts "Experimental:" (API.md, "Stability and
// experimental packages"). A marked name of a Stable package is not part
// of the promise yet. The package doc keeps the stricter rule of
// isExperimental, a line that starts with the word, so that a sentence
// about one feature there does not mark the package.

// markRE matches a mark in a comment's text: "Experimental:" starting a
// line, or "Experimental:" or "Experimental." starting a sentence or a
// paragraph. The looser form is there for the released tags, which cannot
// be edited; new marks start their line.
var markRE = regexp.MustCompile(`(?m)(^[ \t]*Experimental:|(?:\A|\n\n|[.!?]\)?[ \t]*[ \n])[ \t]*Experimental[:.])`)

// hasMark reports whether one of the comment groups marks what it documents.
func hasMark(groups ...*ast.CommentGroup) bool {
	for _, g := range groups {
		if g != nil && markRE.MatchString(g.Text()) {
			return true
		}
	}
	return false
}

// collectMarks records in m the positions of the names that files (the
// files of one package) mark. A position is that of the declaring
// identifier, which types.Object.Pos returns, so a promoted or
// instantiated member is found by its own declaration.
//
// The mark of a const or var group covers every name of the group. A mark
// in the doc comment of one line of a group, or of one field or interface
// method, heads a run: it covers that line and the lines below it that have
// no doc comment and no blank line in between (the cursor constants of
// radui/window are written so). A trailing comment covers its line only.
// The mark of a type covers its fields, interface methods and methods.
// Constants of a marked type are handled where types are known
// (extractAPI). Functions are not covered by any type's mark.
func collectMarks(fset *token.FileSet, m map[token.Pos]bool, files []*ast.File) {
	types := map[string]bool{} // marked type names
	for _, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				group := hasMark(d.Doc)
				values := markRun{fset: fset}
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.ValueSpec:
						if values.covers(s, s.Doc) || group || hasMark(s.Comment) {
							for _, n := range s.Names {
								m[n.Pos()] = true
							}
						}
					case *ast.TypeSpec:
						marked := group || hasMark(s.Doc, s.Comment)
						if marked {
							m[s.Name.Pos()] = true
							types[s.Name.Name] = true
						}
						markMembers(fset, m, s.Type, marked)
					}
				}
			case *ast.FuncDecl:
				if hasMark(d.Doc) {
					m[d.Name.Pos()] = true
				}
			}
		}
	}
	// Methods of a marked type, in whichever file they are.
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv != nil && len(fd.Recv.List) == 1 {
				if types[baseName(fd.Recv.List[0].Type)] {
					m[fd.Name.Pos()] = true
				}
			}
		}
	}
}

// markRun follows the lines of a group or of a field list, to carry a mark
// from a doc comment down to the lines it heads.
type markRun struct {
	fset   *token.FileSet
	marked bool
	end    int // last line of the previous entry
}

// covers reports whether n, the next entry, with doc comment doc, is
// marked by that comment or by the head of its run.
func (r *markRun) covers(n ast.Node, doc *ast.CommentGroup) bool {
	switch {
	case doc != nil:
		r.marked = hasMark(doc)
	case r.fset.Position(n.Pos()).Line != r.end+1:
		r.marked = false
	}
	r.end = r.fset.Position(n.End()).Line
	return r.marked
}

// markMembers records the fields of a struct type expression and the
// methods of an interface type expression: all of them when the type is
// marked, else those marked themselves.
func markMembers(fset *token.FileSet, m map[token.Pos]bool, typ ast.Expr, all bool) {
	var list *ast.FieldList
	switch t := typ.(type) {
	case *ast.StructType:
		list = t.Fields
	case *ast.InterfaceType:
		list = t.Methods
	}
	if list == nil {
		return
	}
	fields := markRun{fset: fset}
	for _, f := range list.List {
		if !fields.covers(f, f.Doc) && !all && !hasMark(f.Comment) {
			continue
		}
		for _, n := range f.Names {
			m[n.Pos()] = true
		}
		if len(f.Names) == 0 { // embedded: the field is named by the type
			if id := typeIdent(f.Type); id != nil {
				m[id.Pos()] = true
			}
		}
	}
}

// typeIdent returns the identifier that names an embedded field of type e
// (T, *T, p.T, T[X]), or nil.
func typeIdent(e ast.Expr) *ast.Ident {
	switch t := e.(type) {
	case *ast.Ident:
		return t
	case *ast.StarExpr:
		return typeIdent(t.X)
	case *ast.SelectorExpr:
		return t.Sel
	case *ast.IndexExpr:
		return typeIdent(t.X)
	case *ast.IndexListExpr:
		return typeIdent(t.X)
	}
	return nil
}

// baseName is the name of a method receiver's type, or "".
func baseName(e ast.Expr) string {
	if id := typeIdent(e); id != nil {
		return id.Name
	}
	return ""
}
