package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// platform is one GOOS/GOARCH pair. Every platform is checked with
// CGO_ENABLED=0.
type platform struct {
	GOOS, GOARCH string
}

func (p platform) String() string { return p.GOOS + "/" + p.GOARCH }

// defaultPlatforms are the platforms checked when -platforms is not given:
// the ones radlib-go and radui-go build for.
var defaultPlatforms = []platform{
	{"linux", "amd64"},
	{"linux", "386"},
	{"darwin", "arm64"},
	{"windows", "amd64"},
}

// parsePlatforms parses a comma-separated GOOS/GOARCH list.
func parsePlatforms(s string) ([]platform, error) {
	var ps []platform
	seen := map[platform]bool{}
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		goos, goarch, ok := strings.Cut(f, "/")
		if !ok || goos == "" || goarch == "" || types.SizesFor("gc", goarch) == nil {
			return nil, fmt.Errorf("bad platform %q (want GOOS/GOARCH with a GOARCH the gc compiler knows)", f)
		}
		p := platform{goos, goarch}
		if !seen[p] {
			seen[p] = true
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 {
		return nil, errors.New("no platforms")
	}
	return ps, nil
}

// world type-checks packages for one platform. Packages are cached by
// source directory, so the standard library (and a dependency module both
// trees resolve to the same directory) is checked once per platform and
// shared by the old and new trees. A world is used by one goroutine.
type world struct {
	plat   platform
	fset   *token.FileSet
	ctx    build.Context
	sizes  types.Sizes
	goroot string // GOROOT/src

	pkgs map[string]*loaded // by directory
	// marks are the positions of the module packages' marked names.
	marks map[token.Pos]bool
}

// loaded is one type-checked package.
type loaded struct {
	pkg  *types.Package
	doc  string // package doc comment text (module packages only)
	err  error
	busy bool // being checked: an import cycle if seen again
}

func newWorld(p platform) *world {
	ctx := build.Default
	ctx.GOOS = p.GOOS
	ctx.GOARCH = p.GOARCH
	ctx.CgoEnabled = false
	ctx.Dir = ""
	ctx.ToolTags = toolTags(p)
	return &world{
		plat:   p,
		fset:   token.NewFileSet(),
		ctx:    ctx,
		sizes:  types.SizesFor("gc", p.GOARCH),
		goroot: filepath.Join(ctx.GOROOT, "src"),
		pkgs:   map[string]*loaded{},
		marks:  map[token.Pos]bool{},
	}
}

// toolTags returns the go tool's build tags for p (GOEXPERIMENT and
// GOAMD64-style tags), which select files in the standard library: the
// register ABI files of internal/abi, for example, exist only for some
// architectures. build.Default carries the host's tags, so the target's are
// asked from `go list`; if that fails, the host's tags are used minus the
// ones that are architecture-specific.
func toolTags(p platform) []string {
	cmd := exec.Command("go", "list", "-f", "{{range context.ToolTags}}{{.}} {{end}}", "unsafe")
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GOOS="+p.GOOS, "GOARCH="+p.GOARCH, "CGO_ENABLED=0", "GOFLAGS=", "GO111MODULE=off")
	if out, err := cmd.Output(); err == nil {
		return strings.Fields(string(out))
	}
	var tags []string
	for _, t := range build.Default.ToolTags {
		if strings.HasPrefix(t, "goexperiment.regabi") || strings.HasPrefix(t, build.Default.GOARCH+".") {
			continue
		}
		tags = append(tags, t)
	}
	return tags
}

// errNoGo reports a directory with no Go files for the platform: the
// package does not exist there.
var errNoGo = errors.New("no buildable Go files")

// importer resolves imports for packages of one tree on one world.
type importer struct {
	w *world
	t *tree
}

func (im importer) Import(path string) (*types.Package, error) {
	return im.ImportFrom(path, "", 0)
}

// ImportFrom resolves path as seen from the package in srcDir: a package of
// the tree's module or of a module its go.mod requires, else the standard
// library (with GOROOT/src/vendor for imports made from inside GOROOT).
func (im importer) ImportFrom(path, srcDir string, _ types.ImportMode) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if path == "C" {
		return nil, errors.New(`import "C" needs cgo; apicompat checks with CGO_ENABLED=0`)
	}
	m, ok, err := im.t.lookup(path)
	if err != nil {
		return nil, err
	}
	var dir, goVersion string
	module := ok
	if ok {
		dir = filepath.Join(m.Dir, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(path, m.Path), "/")))
		goVersion = m.GoVersion
	} else {
		dir = filepath.Join(im.w.goroot, filepath.FromSlash(path))
		if srcDir != "" && within(srcDir, im.w.goroot) {
			if v := filepath.Join(im.w.goroot, "vendor", filepath.FromSlash(path)); dirExists(v) {
				dir = v
			}
		}
	}
	// Packages of the root module and of required modules are
	// type-checked without their module's major-version suffix, so a
	// dependency type (radlib-go/image/gfx.Rect in a v1 tree,
	// radlib-go/v2/image/gfx.Rect in a v2 tree) is the same type on
	// both sides.
	// An -oldpath mapping renames the package first (the old releases'
	// paths become radgo paths).
	cpath := path
	if ok {
		cpath = im.t.typePath(m.Path, path)
	}
	l := im.w.load(im, cpath, dir, goVersion, module)
	if l.err != nil {
		return nil, l.err
	}
	return l.pkg, nil
}

// load type-checks the package in dir under the import path path. Function
// bodies are skipped: only the API matters. Soft type errors (unused
// imports and the like) are ignored; a hard error fails the package.
func (w *world) load(im importer, path, dir, goVersion string, module bool) *loaded {
	if l, ok := w.pkgs[dir]; ok {
		if l.busy {
			return &loaded{err: fmt.Errorf("import cycle through %s", path)}
		}
		return l
	}
	l := &loaded{busy: true}
	w.pkgs[dir] = l
	defer func() { l.busy = false }()

	bp, err := w.ctx.ImportDir(dir, 0)
	if err != nil {
		var noGo *build.NoGoError
		if errors.As(err, &noGo) {
			l.err = fmt.Errorf("package %s: %w on %s", path, errNoGo, w.plat)
		} else {
			l.err = fmt.Errorf("package %s on %s: %v", path, w.plat, err)
		}
		return l
	}
	mode := parser.SkipObjectResolution
	if module {
		mode |= parser.ParseComments
	}
	var files []*ast.File
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(w.fset, filepath.Join(dir, name), nil, mode)
		if err != nil {
			l.err = fmt.Errorf("package %s on %s: %v", path, w.plat, err)
			return l
		}
		files = append(files, f)
		if f.Doc != nil {
			l.doc += f.Doc.Text() + "\n"
		}
	}
	if module {
		collectMarks(w.fset, w.marks, files)
	}
	var hard error
	conf := types.Config{
		IgnoreFuncBodies: true,
		Importer:         im,
		Sizes:            w.sizes,
		GoVersion:        goVersion,
		Error: func(err error) {
			var te types.Error
			if errors.As(err, &te) && te.Soft {
				return
			}
			if hard == nil {
				hard = err
			}
		},
	}
	pkg, _ := conf.Check(path, w.fset, files, nil)
	if hard != nil {
		l.err = fmt.Errorf("type-checking %s on %s: %v", path, w.plat, hard)
		return l
	}
	l.pkg = pkg
	return l
}

// pkgAPI is the exported API of one package on one platform.
type pkgAPI struct {
	Path         string
	Pkg          *types.Package
	Experimental bool
	Stable       bool               // the package doc says "Stable:"
	Objs         map[string]*apiObj // by key: "F", "T", "T.M", "T.Field"
}

// loadAPI type-checks every importable package of t for w's platform and
// returns their APIs by import path. A package is importable when it is in
// t's module (not in a nested module), is not a command (package main), has
// no "internal" path element and is not under testdata or a directory whose
// name starts with "." or "_". A directory with no Go files for the platform
// is absent on that platform.
func loadAPI(w *world, t *tree) (map[string]*pkgAPI, error) {
	im := importer{w: w, t: t}
	dirs, err := packageDirs(t.Root.Dir)
	if err != nil {
		return nil, err
	}
	apis := map[string]*pkgAPI{}
	for _, rel := range dirs {
		path := t.Root.Path
		if rel != "" {
			path += "/" + rel
		}
		path = t.typePath(t.Root.Path, path)
		if isInternal(path) {
			continue
		}
		dir := filepath.Join(t.Root.Dir, filepath.FromSlash(rel))
		bp, err := w.ctx.ImportDir(dir, 0)
		if err != nil {
			var noGo *build.NoGoError
			if errors.As(err, &noGo) {
				continue
			}
			return nil, fmt.Errorf("package %s on %s: %v", path, w.plat, err)
		}
		if bp.Name == "main" {
			continue
		}
		l := w.load(im, path, dir, t.Root.GoVersion, true)
		if l.err != nil {
			return nil, l.err
		}
		api := extractAPI(l.pkg, isExperimental(l.doc), w.marks)
		api.Stable = docStatus(l.doc) == statusStable
		apis[path] = api
	}
	markElsewhere(apis)
	return apis, nil
}

// packageDirs lists the slash-separated directories under root (root itself
// is "") that may hold a package of root's module, sorted.
func packageDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root {
			name := d.Name()
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if fileExists(filepath.Join(p, "go.mod")) {
				return filepath.SkipDir // a nested module
			}
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			rel = ""
		}
		dirs = append(dirs, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(dirs)
	return dirs, err
}

// isInternal reports whether path has an "internal" element, which makes
// it unimportable from outside its module tree.
func isInternal(path string) bool {
	for _, e := range strings.Split(path, "/") {
		if e == "internal" {
			return true
		}
	}
	return false
}

// isExperimental reports whether a package doc comment marks the package
// experimental: some line of it, after leading spaces, starts with
// "Experimental:". API.md ("Stability and experimental packages") puts it
// under a "# Status" heading; the heading is not required here.
func isExperimental(doc string) bool {
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Experimental:") {
			return true
		}
	}
	return false
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
