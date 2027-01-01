package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/doc"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/internal/platforms"
)

// The two library trees. internal packages and commands are not API.
var trees = []string{"radlib", "radui"}

// A mask has bit i set for platforms.All[i].
type mask uint32

type pkg struct {
	Path     string // below the module root: radlib/doc/pdf
	Name     string
	Doc      string
	Synopsis string
	On       mask
	Symbols  []*symbol
}

func (p *pkg) experimental() bool { return hasMark(p.Doc, "Experimental:") }

// A symbol is one exported name with one signature. A name whose signature
// differs between platforms has one symbol for each.
type symbol struct {
	Name         string // New, Writer, Writer.Close
	Sig          string
	Doc          string
	On           mask
	Experimental bool
	Deprecated   bool

	key   string // Sig without parameter names, to merge platforms' files
	owner string // the type a method or field belongs to, "" otherwise
	rank  int    // consts, vars, funcs, then types with their members
}

// load reads the public packages of the module at root, sorted by path.
func load(root string) ([]*pkg, error) {
	release, err := releaseTags(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	var pkgs []*pkg
	for _, tree := range trees {
		err := filepath.WalkDir(filepath.Join(root, tree), func(dir string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			n := d.Name()
			if n == "internal" || n == "testdata" || n == "vendor" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			p, err := loadDir(dir, release)
			if err != nil || p == nil {
				return err
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return err
			}
			p.Path = filepath.ToSlash(rel)
			pkgs = append(pkgs, p)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Path < pkgs[j].Path })
	return pkgs, nil
}

// releaseTags returns the go1.N build tags of go.mod's toolchain, so that
// the output does not depend on the Go that runs the generator.
func releaseTags(gomod string) ([]string, error) {
	b, err := os.ReadFile(gomod)
	if err != nil {
		return nil, err
	}
	minor := 0
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || (f[0] != "go" && f[0] != "toolchain") {
			continue
		}
		v := strings.Split(strings.TrimPrefix(f[1], "go"), ".")
		if len(v) > 1 {
			if n, err := strconv.Atoi(v[1]); err == nil && n > minor {
				minor = n
			}
		}
	}
	if minor == 0 {
		return nil, fmt.Errorf("%s: no go version", gomod)
	}
	var tags []string
	for i := 1; i <= minor; i++ {
		tags = append(tags, "go1."+strconv.Itoa(i))
	}
	return tags, nil
}

// loadDir returns the package in dir, or nil if no platform has one.
func loadDir(dir string, release []string) (*pkg, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	p := &pkg{}
	found := map[[2]string]*symbol{}
	for _, e := range entries { // sorted by name
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		var on mask
		for i, pl := range platforms.All {
			ctx := build.Context{GOOS: pl.OS, GOARCH: pl.Arch, Compiler: "gc", ReleaseTags: release}
			ok, err := ctx.MatchFile(dir, name)
			if err != nil {
				return nil, err
			}
			if ok {
				on |= 1 << i
			}
		}
		if on == 0 {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		if f.Name.Name == "main" {
			continue
		}
		p.Name = f.Name.Name
		p.On |= on
		if f.Doc != nil {
			// doc.go comes before most other names, but any file may
			// carry the package comment; keep all of them.
			p.Doc += f.Doc.Text()
		}
		for _, s := range fileSymbols(fset, f) {
			s.On = on
			k := [2]string{s.Name, s.key}
			if old := found[k]; old != nil {
				// Keep the declaration that says more.
				if len(s.Sig) > len(old.Sig) {
					old.Sig = s.Sig
				}
				old.On |= on
				if old.Doc == "" {
					old.Doc = s.Doc
				}
				// A mark counts when every file that has the name
				// carries it, as in apicompat.
				old.Experimental = old.Experimental && s.Experimental
				continue
			}
			found[k] = s
		}
	}
	if p.Name == "" {
		return nil, nil
	}
	p.Synopsis = new(doc.Package).Synopsis(p.Doc)
	marked := map[string]bool{}
	for _, s := range found {
		if s.Experimental {
			marked[s.Name] = true
		}
	}
	for _, s := range found {
		s.Experimental = s.Experimental || marked[s.owner]
		p.Symbols = append(p.Symbols, s)
	}
	sort.Slice(p.Symbols, func(i, j int) bool {
		a, b := p.Symbols[i], p.Symbols[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Sig < b.Sig
	})
	return p, nil
}

const (
	rankConst = iota
	rankVar
	rankFunc
	rankType
)

// fileSymbols returns the exported declarations of one file.
func fileSymbols(fset *token.FileSet, f *ast.File) []*symbol {
	var out []*symbol
	add := func(rank int, owner, name, sig, comment string) {
		out = append(out, &symbol{
			Name: name, Sig: sig, key: sig, Doc: comment, owner: owner, rank: rank,
			Experimental: hasMark(comment, "Experimental:") || hasMark(comment, "Experimental."),
			Deprecated:   hasMark(comment, "Deprecated:"),
		})
	}
	show := func(n any) string { return oneLine(fset, n) }
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() {
				continue
			}
			name, owner, rank := d.Name.Name, "", rankFunc
			if d.Recv != nil {
				owner = receiver(d.Recv.List[0].Type)
				if !ast.IsExported(owner) {
					continue
				}
				name, rank = owner+"."+name, rankType
			}
			bare := *d
			bare.Doc, bare.Body = nil, nil
			add(rank, owner, name, show(&bare), d.Doc.Text())
			out[len(out)-1].key = funcKey(fset, d)
		case *ast.GenDecl:
			var typ ast.Expr // carried down an iota block
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					if s.Type != nil || len(s.Values) > 0 {
						typ = s.Type
					}
					for i, id := range s.Names {
						if !id.IsExported() {
							continue
						}
						sig := d.Tok.String() + " " + id.Name
						if typ != nil {
							sig += " " + show(typ)
						}
						if i < len(s.Values) {
							if v := show(s.Values[i]); len(v) <= 60 && !strings.Contains(v, "iota") {
								sig += " = " + v
							}
						}
						rank := rankConst
						if d.Tok == token.VAR {
							rank = rankVar
						}
						add(rank, "", id.Name, sig, groupDoc(d, s.Doc, s.Comment))
					}
				case *ast.TypeSpec:
					if !s.Name.IsExported() {
						continue
					}
					comment := groupDoc(d, s.Doc, s.Comment)
					owner := s.Name.Name
					head := "type " + owner
					if s.TypeParams != nil {
						var ps []string
						for _, fl := range s.TypeParams.List {
							ps = append(ps, names(fl.Names)+" "+show(fl.Type))
						}
						head += "[" + strings.Join(ps, ", ") + "]"
					}
					if s.Assign.IsValid() {
						head += " ="
					}
					member := func(id, sig string, doc, comment *ast.CommentGroup) {
						text := doc.Text()
						if text == "" {
							text = comment.Text()
						}
						add(rankType, owner, owner+"."+id, sig, text)
					}
					switch t := s.Type.(type) {
					case *ast.StructType:
						add(rankType, "", owner, head+" struct", comment)
						for _, fl := range t.Fields.List {
							if len(fl.Names) == 0 {
								if id := receiver(fl.Type); ast.IsExported(id) {
									member(id, "embedded "+owner+"."+id+" "+show(fl.Type), fl.Doc, fl.Comment)
								}
							}
							for _, id := range fl.Names {
								if id.IsExported() {
									member(id.Name, "field "+owner+"."+id.Name+" "+show(fl.Type), fl.Doc, fl.Comment)
								}
							}
						}
					case *ast.InterfaceType:
						add(rankType, "", owner, head+" interface", comment)
						for _, fl := range t.Methods.List {
							if ft, ok := fl.Type.(*ast.FuncType); ok && len(fl.Names) == 1 {
								if id := fl.Names[0]; id.IsExported() {
									member(id.Name, "method "+owner+"."+id.Name+strings.TrimPrefix(show(ft), "func"), fl.Doc, fl.Comment)
								}
								continue
							}
							e := show(fl.Type)
							member("("+e+")", "embedded "+owner+" "+e, fl.Doc, fl.Comment)
						}
					default:
						add(rankType, "", owner, head+" "+show(s.Type), comment)
					}
				}
			}
		}
	}
	return out
}

// groupDoc is a spec's own comment, with the declaration's before it, so
// that a mark on a group covers its lines.
func groupDoc(d *ast.GenDecl, own, trailing *ast.CommentGroup) string {
	s := own.Text()
	if s == "" {
		s = trailing.Text()
	}
	if g := d.Doc.Text(); g != "" {
		if s == "" {
			return g
		}
		if hasMark(g, "Experimental:") || hasMark(g, "Experimental.") {
			return s + "\n" + g
		}
	}
	return s
}

func hasMark(doc, mark string) bool {
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), mark) {
			return true
		}
	}
	return false
}

func names(ids []*ast.Ident) string {
	var s []string
	for _, id := range ids {
		s = append(s, id.Name)
	}
	return strings.Join(s, ", ")
}

// receiver returns the type name of a receiver or embedded field.
func receiver(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return receiver(t.X)
	case *ast.IndexExpr:
		return receiver(t.X)
	case *ast.IndexListExpr:
		return receiver(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.Ident:
		return t.Name
	case *ast.ParenExpr:
		return receiver(t.X)
	}
	return path.Base(fmt.Sprintf("%T", e))
}

var tidy = strings.NewReplacer("( ", "(", ", )", ")", " )", ")", "[ ", "[", ", ]", "]")

// maxSig bounds a line: a long literal type says nothing more by being
// complete.
const maxSig = 200

// funcKey is a function's declaration without the names of its receiver,
// parameters and results.
func funcKey(fset *token.FileSet, d *ast.FuncDecl) string {
	var b strings.Builder
	list := func(fl *ast.FieldList) {
		b.WriteByte('(')
		if fl != nil {
			for _, f := range fl.List {
				for range max(len(f.Names), 1) {
					b.WriteString(oneLine(fset, f.Type) + ",")
				}
			}
		}
		b.WriteByte(')')
	}
	list(d.Recv)
	b.WriteString(d.Name.Name)
	list(d.Type.TypeParams)
	list(d.Type.Params)
	list(d.Type.Results)
	return b.String()
}

// oneLine formats a node on one line, without comments.
func oneLine(fset *token.FileSet, n any) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, n); err != nil {
		return "?"
	}
	var lines []string
	for _, l := range strings.Split(b.String(), "\n") {
		// Struct and interface literals keep their comments.
		if i := strings.Index(l, "// "); i >= 0 && !strings.Contains(l[:i], `"`) {
			l = l[:i]
		}
		lines = append(lines, l)
	}
	s := tidy.Replace(strings.Join(strings.Fields(strings.Join(lines, " ")), " "))
	if len(s) > maxSig {
		cut := maxSig
		for cut > 0 && s[cut]&0xc0 == 0x80 {
			cut--
		}
		s = s[:cut] + " ..."
	}
	return s
}
