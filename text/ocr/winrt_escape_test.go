package ocr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestWinRTOutParamsOnHeap is issue #74. WinRT and combase write their
// results through pointers that windows.go passes as uintptr. A variable
// whose address is passed must not live on the goroutine stack: the
// stack can move (grow or shrink) between the conversion and the system
// call, and the callee would then write into the old stack. call is
// marked //go:uintptrescapes, as syscall.LazyProc.Call is, which puts
// every such variable on the heap (the Go heap does not move) and keeps
// it alive for the call.
//
// The test reads windows.go, so it runs on every platform. It checks the
// directive is there and, unless -short, that the compiler's escape
// analysis for GOOS=windows moves every local whose address windows.go
// passes as uintptr(unsafe.Pointer(&x)) to the heap.
func TestWinRTOutParamsOnHeap(t *testing.T) {
	src, err := os.ReadFile("windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "//go:uintptrescapes\nfunc call(") {
		t.Error("windows.go: call lost //go:uintptrescapes: out-parameters may stay on the stack (#74)")
	}

	// Locals whose address windows.go takes, by declaration line.
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "windows.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{} // "line: name"
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			// uintptr(unsafe.Pointer(&x)): an address handed to Windows.
			if !isCall(n, "uintptr") {
				return true
			}
			p := n.(*ast.CallExpr).Args[0]
			if !isCall(p, "Pointer") {
				return true
			}
			u, ok := p.(*ast.CallExpr).Args[0].(*ast.UnaryExpr)
			if !ok || u.Op != token.AND {
				return true
			}
			id, ok := u.X.(*ast.Ident) // not &pix[0]: a slice's array is on the heap
			if !ok || id.Obj == nil || id.Obj.Kind != ast.Var {
				return true
			}
			decl := declPos(id.Obj)
			if !decl.IsValid() || decl < fn.Pos() || decl > fn.End() {
				return true // package-level variable
			}
			want[strconv.Itoa(fset.Position(decl).Line)+": "+id.Name] = true
			return true
		})
	}
	if len(want) < 15 {
		t.Fatalf("found only %d address-taken locals in windows.go; the parse is wrong", len(want))
	}
	if testing.Short() {
		return
	}
	gobin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		gobin += ".exe"
	}
	if _, err := os.Stat(gobin); err != nil {
		t.Skip("go tool not found:", err)
	}
	cmd := exec.Command(gobin, "build", "-gcflags=-m", "-o", os.DevNull, ".")
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build -gcflags=-m: %v\n%s", err, out)
	}
	got := map[string]bool{}
	for _, l := range strings.Split(string(out), "\n") {
		// ./windows.go:178:6: moved to heap: dim
		i := strings.Index(l, "windows.go:")
		if i < 0 || strings.Contains(l[:i], "_") {
			continue
		}
		parts := strings.SplitN(l[i+len("windows.go:"):], ":", 3)
		if len(parts) < 3 {
			continue
		}
		if name, ok := strings.CutPrefix(strings.TrimSpace(parts[2]), "moved to heap: "); ok {
			got[parts[0]+": "+name] = true
		}
	}
	for k := range want {
		if !got[k] {
			t.Errorf("windows.go:%s stays on the stack; its address is passed to Windows (#74)", k)
		}
	}
}

// isCall reports whether n is a one-argument call of a function or
// conversion named name (pkg.name or name).
func isCall(n ast.Node, name string) bool {
	c, ok := n.(*ast.CallExpr)
	if !ok || len(c.Args) != 1 {
		return false
	}
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name == name
	case *ast.SelectorExpr:
		return f.Sel.Name == name
	}
	return false
}

func declPos(o *ast.Object) token.Pos {
	switch d := o.Decl.(type) {
	case *ast.ValueSpec:
		for _, n := range d.Names {
			if n.Name == o.Name {
				return n.Pos()
			}
		}
	case *ast.Field:
		for _, n := range d.Names {
			if n.Name == o.Name {
				return n.Pos()
			}
		}
	case *ast.AssignStmt:
		for _, e := range d.Lhs {
			if n, ok := e.(*ast.Ident); ok && n.Name == o.Name {
				return n.Pos()
			}
		}
	}
	return token.NoPos
}
