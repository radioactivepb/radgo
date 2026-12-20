package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// goMod is the part of a go.mod file apicompat needs: the module path, the
// go version and the require and replace directives. Exclude, retract,
// toolchain and godebug lines are ignored.
type goMod struct {
	Module  string
	Go      string            // "1.24", or "" when the file has no go line
	Require map[string]string // module path -> version
	Replace map[string]replacement
}

// replacement is the right-hand side of a replace directive. Dir is set for
// a local directory replacement (resolved against the go.mod directory);
// otherwise Path and Version name another module version.
type replacement struct {
	Dir     string
	Path    string
	Version string
}

// parseGoMod reads the go.mod in dir.
func parseGoMod(dir string) (*goMod, error) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil, err
	}
	m := &goMod{Require: map[string]string{}, Replace: map[string]replacement{}}
	block := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	for lineNo := 1; sc.Scan(); lineNo++ {
		line := sc.Text()
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		for i := range f {
			f[i] = strings.Trim(f[i], "\"`")
		}
		if block != "" {
			if f[0] == ")" {
				block = ""
				continue
			}
			f = append([]string{block}, f...)
		} else if len(f) == 2 && f[1] == "(" {
			block = f[0]
			continue
		}
		switch f[0] {
		case "module":
			if len(f) != 2 {
				return nil, fmt.Errorf("%s/go.mod:%d: malformed module line", dir, lineNo)
			}
			m.Module = f[1]
		case "go":
			if len(f) == 2 {
				m.Go = f[1]
			}
		case "require":
			if len(f) != 3 {
				return nil, fmt.Errorf("%s/go.mod:%d: malformed require line", dir, lineNo)
			}
			m.Require[f[1]] = f[2]
		case "replace":
			arrow := -1
			for i, s := range f {
				if s == "=>" {
					arrow = i
				}
			}
			if arrow < 2 || arrow == len(f)-1 {
				return nil, fmt.Errorf("%s/go.mod:%d: malformed replace line", dir, lineNo)
			}
			from := f[1]
			to := f[arrow+1:]
			var r replacement
			if strings.HasPrefix(to[0], ".") || filepath.IsAbs(to[0]) {
				r.Dir = to[0]
				if !filepath.IsAbs(r.Dir) {
					r.Dir = filepath.Join(dir, r.Dir)
				}
			} else if len(to) == 2 {
				r.Path, r.Version = to[0], to[1]
			} else {
				return nil, fmt.Errorf("%s/go.mod:%d: malformed replace line", dir, lineNo)
			}
			// A version-specific replace (a v1 => b) is applied whatever the
			// version: apicompat resolves one version per module.
			m.Replace[from] = r
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if m.Module == "" {
		return nil, fmt.Errorf("%s/go.mod: no module line", dir)
	}
	return m, nil
}

// goVersion returns the types.Config.GoVersion for a module, "" if unknown.
func (m *goMod) goVersion() string {
	if m.Go == "" {
		return ""
	}
	v := m.Go
	// types wants "go1.24"; strip a patch release ("1.24.3") to be safe.
	if parts := strings.Split(v, "."); len(parts) > 2 {
		v = parts[0] + "." + parts[1]
	}
	return "go" + v
}

// module is one module whose packages a tree can import.
type module struct {
	Path      string
	Dir       string
	GoVersion string
}

// tree is one version of the module being checked: its root module, plus
// lazily resolved directories for the modules its go.mod requires. A tree
// is safe for concurrent use (platforms are loaded in parallel).
type tree struct {
	Label string // "v0.4.0", "working tree", ... for messages
	Root  module
	mod   *goMod
	res   *resolver

	// subs are modules whose source is inside Root.Dir: the old releases
	// an -oldsub tree is assembled from. They are part of the tree's API.
	subs []module
	// pathMap renames import paths of this tree to the paths the other
	// tree uses (-oldpath, and the implied mappings of -oldsub).
	pathMap []pathMapping

	mu   sync.Mutex
	deps map[string]*depResult // module path -> resolution (cached, errors included)
}

// pathMapping maps import path Old, and every path below it, to New.
type pathMapping struct {
	Old, New string
}

// mapPath applies the longest pathMap entry that covers p. ok is false
// when none does.
func (t *tree) mapPath(p string) (string, bool) {
	best := -1
	for i, m := range t.pathMap {
		if hasPathPrefix(p, m.Old) && (best < 0 || len(m.Old) > len(t.pathMap[best].Old)) {
			best = i
		}
	}
	if best < 0 {
		return p, false
	}
	m := t.pathMap[best]
	return m.New + p[len(m.Old):], true
}

// typePath returns the path a package of module modPath is type-checked
// and reported under: importPath renamed by the tree's pathMap if an entry
// covers it, else importPath with modPath's major-version suffix dropped.
func (t *tree) typePath(modPath, importPath string) string {
	if p, ok := t.mapPath(importPath); ok {
		return p
	}
	return canonIn(modPath, importPath)
}

type depResult struct {
	mod module
	err error
}

// newTree reads the go.mod in dir and returns the tree rooted there.
func newTree(label, dir string, res *resolver) (*tree, error) {
	gm, err := parseGoMod(dir)
	if err != nil {
		return nil, err
	}
	return &tree{
		Label: label,
		Root:  module{Path: gm.Module, Dir: dir, GoVersion: gm.goVersion()},
		mod:   gm,
		res:   res,
		deps:  map[string]*depResult{},
	}, nil
}

// lookup finds the module that provides importPath: the root module, or
// the required module with the longest matching path. ok is false for an
// import path no module of the tree provides (the standard library).
func (t *tree) lookup(importPath string) (m module, ok bool, err error) {
	if hasPathPrefix(importPath, t.Root.Path) {
		return t.Root, true, nil
	}
	sub := -1
	for i, m := range t.subs {
		if hasPathPrefix(importPath, m.Path) && (sub < 0 || len(m.Path) > len(t.subs[sub].Path)) {
			sub = i
		}
	}
	if sub >= 0 {
		return t.subs[sub], true, nil
	}
	best := ""
	for p := range t.mod.Require {
		if hasPathPrefix(importPath, p) && len(p) > len(best) {
			best = p
		}
	}
	if best == "" {
		return module{}, false, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r, done := t.deps[best]
	if !done {
		r = &depResult{}
		r.mod, r.err = t.res.resolve(t, best, t.mod.Require[best])
		t.deps[best] = r
	}
	return r.mod, true, r.err
}

// majorBase returns module path p without a trailing major-version element
// "/vN" (N >= 2, digits only, no leading zero), the Go module convention
// for a major version 2 or later: "example.com/m/v2" is "example.com/m".
func majorBase(p string) string {
	i := strings.LastIndex(p, "/v")
	if i < 0 {
		return p
	}
	n := p[i+2:]
	if len(n) == 0 || n[0] == '0' || n == "1" {
		return p
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return p
		}
	}
	return p[:i]
}

// canonIn returns importPath, a package of the module at modPath, with
// the module's major-version suffix dropped. Other paths are unchanged.
func canonIn(modPath, importPath string) string {
	if !hasPathPrefix(importPath, modPath) {
		return importPath
	}
	return majorBase(modPath) + importPath[len(modPath):]
}

// hasPathPrefix reports whether import path p is prefix or inside it.
func hasPathPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// resolver finds the source directory of a required module version. It
// owns the temporary directories it creates; Close removes them.
type resolver struct {
	// modSrc maps a module path to a local git repository (or plain
	// directory) holding that module, from -modsrc and the implicit
	// "repository containing the current directory" rule.
	modSrc map[string]string
	// modCache is `go env GOMODCACHE`, "" if unknown.
	modCache string
	// noDownload turns off the `go mod download` fallback (tests).
	noDownload bool

	mu   sync.Mutex
	tmps []string
	log  func(format string, args ...any)
}

// Close removes every directory the resolver materialised.
func (r *resolver) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.tmps {
		os.RemoveAll(d)
	}
	r.tmps = nil
}

func (r *resolver) tempDir(pattern string) (string, error) {
	d, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.tmps = append(r.tmps, d)
	r.mu.Unlock()
	return d, nil
}

func (r *resolver) logf(format string, args ...any) {
	if r.log != nil {
		r.log(format, args...)
	}
}

// resolve finds the directory of module modPath at version (as required by
// t's go.mod). The order is: a replace directive of t's go.mod; the module
// cache (GOMODCACHE/<path>@<version>, what `go build` would use); a -modsrc
// repository, from which the version's commit is extracted with git
// archive; and finally `go mod download -json`, which may need the network
// and credentials for a private module.
func (r *resolver) resolve(t *tree, modPath, version string) (module, error) {
	m := module{Path: modPath}
	if rep, ok := t.mod.Replace[modPath]; ok {
		if rep.Dir != "" {
			m.Dir = rep.Dir
			return withGoVersion(m)
		}
		modPath, version = rep.Path, rep.Version
	}
	if r.modCache != "" {
		ep, err1 := escapeModPath(modPath)
		ev, err2 := escapeModPath(version)
		if err1 == nil && err2 == nil {
			d := filepath.Join(r.modCache, filepath.FromSlash(ep)+"@"+ev)
			if fileExists(filepath.Join(d, "go.mod")) {
				m.Dir = d
				r.logf("%s: %s@%s from the module cache", t.Label, modPath, version)
				return withGoVersion(m)
			}
		}
	}
	if src, ok := r.modSrc[modPath]; ok {
		d, err := r.fromSource(src, version)
		if err != nil {
			return m, fmt.Errorf("module %s@%s from %s: %w", modPath, version, src, err)
		}
		m.Dir = d
		r.logf("%s: %s@%s from %s", t.Label, modPath, version, src)
		return withGoVersion(m)
	}
	if r.noDownload {
		return m, fmt.Errorf("module %s@%s: not in the module cache and no -modsrc given", modPath, version)
	}
	d, err := goModDownload(modPath, version)
	if err != nil {
		return m, fmt.Errorf("module %s@%s: not in the module cache, no -modsrc given, and go mod download failed: %w", modPath, version, err)
	}
	m.Dir = d
	r.logf("%s: %s@%s from go mod download", t.Label, modPath, version)
	return withGoVersion(m)
}

func withGoVersion(m module) (module, error) {
	gm, err := parseGoMod(m.Dir)
	if err != nil {
		return m, err
	}
	m.GoVersion = gm.goVersion()
	return m, nil
}

// pseudoRE matches the commit hash at the end of a pseudo-version such as
// v0.4.1-0.20261209060505-dc7a46cde6d4.
var pseudoRE = regexp.MustCompile(`-(?:0\.)?\d{14}-([0-9a-f]{12})(?:\+incompatible)?$`)

// fromSource materialises version of the module at src. If src is not a git
// work tree it is used as is, whatever the version. Otherwise the version's
// tag, or for a pseudo-version its commit, is extracted with git archive.
func (r *resolver) fromSource(src, version string) (string, error) {
	top, prefix, err := gitTop(src)
	if err != nil {
		return src, nil // not a git repository: use the directory itself
	}
	ref := strings.TrimSuffix(version, "+incompatible")
	if m := pseudoRE.FindStringSubmatch(version); m != nil {
		ref = m[1]
	}
	return r.archive(top, prefix, ref)
}

// archive extracts ref of the git repository top into a new temporary
// directory and returns the directory corresponding to prefix inside it.
func (r *resolver) archive(top, prefix, ref string) (string, error) {
	if _, err := git(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return "", fmt.Errorf("git ref %q not found in %s", ref, top)
	}
	d, err := r.tempDir("apicompat-")
	if err != nil {
		return "", err
	}
	if err := extract(top, prefix, ref, d); err != nil {
		return "", err
	}
	return filepath.Join(d, filepath.FromSlash(prefix)), nil
}

// extract writes the files of ref (below prefix, if not "") of the git
// repository top into the directory d, keeping their paths.
func extract(top, prefix, ref, d string) error {
	args := []string{"archive", "--format=tar", ref}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = top
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	xerr := untar(out, d)
	io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive %s: %v: %s", ref, err, strings.TrimSpace(stderr.String()))
	}
	if xerr != nil {
		return fmt.Errorf("extracting git archive %s: %w", ref, xerr)
	}
	return nil
}

// untar extracts regular files and directories of a tar stream into dir.
// Symbolic links and other entry types are skipped: a package directory
// reached through a symlink is not checked (a documented gap).
func untar(rd io.Reader, dir string) error {
	tr := tar.NewReader(rd)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if name == "." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
	}
}

// git runs git in dir and returns its trimmed standard output.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// gitTop returns the top directory of the git work tree containing dir and
// dir's path inside it ("" at the top, else slash-separated with a trailing
// slash removed).
func gitTop(dir string) (top, prefix string, err error) {
	top, err = git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	prefix, err = git(dir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", "", err
	}
	return top, strings.TrimSuffix(prefix, "/"), nil
}

// goModDownload runs `go mod download -json path@version` and returns the
// module's directory in the module cache.
func goModDownload(modPath, version string) (string, error) {
	tmp, err := os.MkdirTemp("", "apicompat-dl-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	cmd := exec.Command("go", "mod", "download", "-json", modPath+"@"+version)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GO111MODULE=on")
	out, err := cmd.Output() // -json reports errors on stdout too
	var res struct {
		Dir   string
		Error string
	}
	if jerr := json.Unmarshal(out, &res); jerr != nil {
		if err != nil {
			return "", err
		}
		return "", jerr
	}
	if res.Error != "" {
		return "", errors.New(res.Error)
	}
	if res.Dir == "" {
		return "", fmt.Errorf("no directory reported")
	}
	return res.Dir, nil
}

// escapeModPath applies the module cache's case encoding: every upper-case
// letter becomes '!' followed by its lower-case form.
func escapeModPath(s string) (string, error) {
	var b strings.Builder
	for _, r := range s {
		if r == '!' || r >= unicode.MaxASCII {
			return "", fmt.Errorf("invalid character in %q", s)
		}
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String(), nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// findModuleRoot walks up from dir to the nearest directory with a go.mod.
func findModuleRoot(dir string) (string, bool) {
	for {
		if fileExists(filepath.Join(dir, "go.mod")) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
