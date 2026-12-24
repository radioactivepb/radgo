// Command genalias writes gfx/alias.go (with -o alias.go): an alias, constant, variable or
// wrapper in radui-go's gfx for every exported identifier of radlib-go's
// image/gfx. Run it with go generate in the gfx directory after bumping
// radlib-go, or pass the image/gfx source directory as the argument.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

var fs = token.NewFileSet()

// firstPara returns the first paragraph of doc, and after it the paragraphs
// that mark the name Experimental or Deprecated, so that an alias is not
// taken for more stable than what it names.
func firstPara(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	paras := strings.Split(strings.TrimSpace(doc.Text()), "\n\n")
	t := strings.TrimSpace(paras[0])
	for _, p := range paras[1:] {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "Experimental:") || strings.HasPrefix(p, "Deprecated:") {
			t += "\n\n" + p
		}
	}
	return t
}

func comment(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		b.WriteString("// " + l + "\n")
	}
	return b.String()
}

func node(n any) string {
	var b bytes.Buffer
	printer.Fprint(&b, fs, n)
	return b.String()
}

type item struct {
	name, text string
}

var outFile = flag.String("o", "", "write to this file instead of standard output")

func main() {
	flag.Parse()
	dir := ""
	if flag.NArg() > 0 {
		dir = flag.Arg(0)
	} else {
		out, err := exec.Command("go", "list", "-f", "{{.Dir}}", "git.radon.win/radon/radgo/radlib/image/gfx").Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, "genalias: finding radlib-go image/gfx:", err)
			os.Exit(1)
		}
		dir = strings.TrimSpace(string(out))
	}
	src, err := generate(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genalias:", err)
		os.Exit(1)
	}
	if *outFile == "" {
		os.Stdout.Write(src)
		return
	}
	if err := os.WriteFile(*outFile, src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "genalias:", err)
		os.Exit(1)
	}
}

// generate returns the formatted alias.go for the package in dir. The
// output depends only on the declarations, not on their order or on
// which file holds them: types, const groups (by their first name),
// vars and funcs are each sorted by name.
func generate(dir string) ([]byte, error) {
	pkgs, err := parser.ParseDir(fs, dir, func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var types, funcs []item
	var consts []item // already-formatted const groups, named by their first constant
	var vars []item
	for _, p := range pkgs {
		files := make([]string, 0, len(p.Files))
		for n := range p.Files {
			files = append(files, n)
		}
		sort.Strings(files)
		for _, fn := range files {
			f := p.Files[fn]
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Recv != nil || !d.Name.IsExported() {
						continue
					}
					var args []string
					for i, fld := range d.Type.Params.List {
						if len(fld.Names) == 0 {
							panic("unnamed param in " + d.Name.Name)
						}
						for _, n := range fld.Names {
							a := n.Name
							if _, ok := fld.Type.(*ast.Ellipsis); ok && i == len(d.Type.Params.List)-1 {
								a += "..."
							}
							args = append(args, a)
						}
					}
					sig := strings.TrimPrefix(node(d.Type), "func")
					call := fmt.Sprintf("gfx.%s(%s)", d.Name.Name, strings.Join(args, ", "))
					body := "return " + call
					if d.Type.Results == nil {
						body = call
					}
					txt := comment(firstPara(d.Doc)+"\n\nIt calls [gfx."+d.Name.Name+"].") +
						fmt.Sprintf("func %s%s { %s }\n", d.Name.Name, sig, body)
					funcs = append(funcs, item{d.Name.Name, txt})
				case *ast.GenDecl:
					switch d.Tok {
					case token.TYPE:
						for _, s := range d.Specs {
							s := s.(*ast.TypeSpec)
							if !s.Name.IsExported() {
								continue
							}
							doc := s.Doc
							if doc == nil {
								doc = d.Doc
							}
							txt := comment(firstPara(doc)+"\n\nIt is an alias of [gfx."+s.Name.Name+"].") +
								fmt.Sprintf("type %s = gfx.%s\n", s.Name.Name, s.Name.Name)
							types = append(types, item{s.Name.Name, txt})
						}
					case token.CONST:
						var b strings.Builder
						n := 0
						first := ""
						for _, s := range d.Specs {
							s := s.(*ast.ValueSpec)
							for _, nm := range s.Names {
								if !nm.IsExported() {
									continue
								}
								n++
								if first == "" {
									first = nm.Name
								}
								if p := firstPara(s.Doc); p != "" {
									b.WriteString(comment(p))
								}
								fmt.Fprintf(&b, "%s = gfx.%s\n", nm.Name, nm.Name)
							}
						}
						if n == 0 {
							continue
						}
						doc := firstPara(d.Doc)
						if doc == "" {
							doc = "Constants from [gfx]."
						}
						consts = append(consts, item{first, comment(doc) + "const (\n" + b.String() + ")\n"})
					case token.VAR:
						for _, s := range d.Specs {
							s := s.(*ast.ValueSpec)
							for _, nm := range s.Names {
								if !nm.IsExported() {
									continue
								}
								doc := s.Doc
								if doc == nil {
									doc = d.Doc
								}
								txt := comment(firstPara(doc)+"\n\nIt is a copy of [gfx."+nm.Name+"].") +
									fmt.Sprintf("var %s = gfx.%s\n", nm.Name, nm.Name)
								vars = append(vars, item{nm.Name, txt})
							}
						}
					}
				}
			}
		}
	}
	sort.Slice(types, func(i, j int) bool { return types[i].name < types[j].name })
	sort.Slice(funcs, func(i, j int) bool { return funcs[i].name < funcs[j].name })
	sort.Slice(vars, func(i, j int) bool { return vars[i].name < vars[j].name })
	sort.Slice(consts, func(i, j int) bool { return consts[i].name < consts[j].name })
	var out, body strings.Builder
	for _, t := range types {
		body.WriteString(t.text + "\n")
	}
	for _, c := range consts {
		body.WriteString(c.text + "\n")
	}
	for _, v := range vars {
		body.WriteString(v.text + "\n")
	}
	for _, f := range funcs {
		body.WriteString(f.text + "\n")
	}
	out.WriteString("// Code generated by internal/genalias from radlib-go image/gfx; DO NOT EDIT.\n\npackage gfx\n\nimport (\n")
	if regexp.MustCompile(`\bimage\.[A-Z]`).MatchString(body.String()) {
		out.WriteString("\"image\"\n\n")
	}
	out.WriteString("\"git.radon.win/radon/radgo/radlib/image/gfx\"\n)\n\n")
	out.WriteString(body.String())
	src, err := format.Source([]byte(out.String()))
	if err != nil {
		return nil, fmt.Errorf("formatting output: %v", err)
	}
	return src, nil
}
