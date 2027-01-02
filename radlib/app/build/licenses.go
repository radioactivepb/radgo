package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// goLicenseName is the file in a [Builder.Licenses] folder that holds
// Go's license. It also marks the folder as one the step wrote.
const goLicenseName = "LICENSE-Go"

// distroGoLicenses are where Linux distributions put Go's license when
// their GOROOT has none (golang: Fedora and Red Hat's, go: Arch).
var distroGoLicenses = []string{
	"/usr/share/licenses/golang/LICENSE",
	"/usr/share/doc/golang/LICENSE",
	"/usr/share/licenses/go/LICENSE",
}

// LicensesOptions configure [Builder.Licenses]. The zero value collects
// what the programs' modules and Go ship.
type LicensesOptions struct {
	// Extra adds files to the folder, for what no Go package brings,
	// such as the license of a bundled font that sits elsewhere. It maps
	// the name in the folder (slash-separated) to the file, relative to
	// the project root.
	Extra map[string]string
	// ModuleFiles gives the license files of a module that ships none:
	// module path to files, relative to the project root. They go into
	// the module's folder under their own names.
	ModuleFiles map[string][]string
}

// Licenses adds a step that fills the folder OutDir/name with the
// license notices that go with the programs the Exe steps build: those
// of every module linked into them, of everything else in the project's
// own subfolders that is linked in, and Go's own. Packages ship the
// folder; its path is the step's one [Step.OutputPaths].
//
// The packages are those go list reports for every target of every exe,
// with that step's tags, flags and environment, so a dependency used on
// one platform only is included.
//
// Each module has a folder of its own, named by its path with "-" for
// "/". It holds the files at the module's root whose names are LICENSE,
// LICENCE, COPYING, UNLICENSE, OFL, NOTICE, NOTICES, COPYRIGHT or
// PATENTS, in any case, alone or followed by ".", "-" or "_" and more
// (LICENSE.txt, LICENSE-MIT), except .go files, and the files of a
// LICENSES folder. The same files are taken, under the same relative
// path, from every folder of the module that a linked package or one of
// its embedded files is in, and from the folders in between. Go's
// license is the file LICENSE-Go, taken from the GOROOT that builds the
// first exe or from where Homebrew, MacPorts or a Linux distribution puts
// it.
//
// Where programs of modules below the project (ExeOptions.Dir) use
// different versions of a module, each has its folder: the second is
// named with "@2" at its end.
//
// The program's own module, the one its main package is in, is treated
// the same, except that nothing is taken from its root: the program's own
// license belongs in [AppSpec].Files or in LicensesOptions.Extra. Other
// modules of a go.work are treated like any dependency, but need no
// license file. In a vendored project the files are read from the module
// cache, as go mod vendor leaves some out (run go mod download).
//
// The step fails if a module outside the program's module and its go.work
// has no license file at its root (LICENSE, LICENCE, COPYING, UNLICENSE, OFL or a file
// in LICENSES; a NOTICE alone is not one) and none in
// LicensesOptions.ModuleFiles. It always runs, and replaces the whole
// folder; it refuses to replace a folder that has files but no
// LICENSE-Go, because it did not write it. It depends on the exe steps.
// It panics if there is no exe step, if one was not made by Exe, if name
// or a name in Extra leaves its folder, and like [Builder.Step].
func (b *Builder) Licenses(name string, opt *LicensesOptions, exe ...*Step) *Step {
	o := LicensesOptions{}
	if opt != nil {
		o = *opt
	}
	o.Extra = maps.Clone(o.Extra)
	o.ModuleFiles = maps.Clone(o.ModuleFiles)
	if len(exe) == 0 {
		panic("build: Licenses needs a step made by Exe")
	}
	exes := b.ownAll(exe)
	for _, e := range exes {
		mustExe(e, "Licenses")
	}
	for n := range o.Extra {
		if !insideFolder(n) {
			panic(fmt.Sprintf("build: Licenses: Extra name %q leaves the folder", n))
		}
	}
	if !insideFolder(name) {
		panic(fmt.Sprintf("build: Licenses: name %q is not a folder under the output directory", name))
	}
	dir := filepath.Join(b.outDir, filepath.FromSlash(name))
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		files, modules, err := b.licenseFiles(ctx, r, &o, exes)
		if err != nil {
			return err
		}
		if err := writeLicenses(dir, files); err != nil {
			return err
		}
		r.Logf("licenses of %d modules and Go in %s", modules, dir)
		return nil
	})
	s.claim(dir, "give one of them another name")
	return s.DependOn(exes...).Outputs(dir)
}

// insideFolder reports whether the slash-separated name is below the
// folder it is relative to.
func insideFolder(name string) bool {
	p := filepath.FromSlash(name)
	return filepath.IsLocal(p) && filepath.Clean(p) != "."
}

// listedPackage is what Licenses reads of go list's answer.
type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	DepOnly    bool
	EmbedFiles []string
	Module     *struct {
		Path    string
		Version string
		Dir     string
		Main    bool
		Replace *struct{ Path, Version string }
	}
}

// linkedModule is a module with packages in a program.
type linkedModule struct {
	root string
	// own: the module of a program itself, of which nothing is taken
	// from the root.
	own bool
	// workspace: go calls it a main module, as it does every module of
	// a go.work, so it may be the user's own and need no license.
	workspace bool
	vendored  bool
	version   string          // tells vendored copies apart, which have a root each
	dirs      map[string]bool // folders below root to look in
	exe       *exeInfo        // the first program that links it
}

// licenseFiles returns the folder's contents, slash-separated names
// mapped to source files, and the number of modules other than the
// program's own.
func (b *Builder) licenseFiles(ctx context.Context, r *Run, o *LicensesOptions, exes []*Step) (map[string]string, int, error) {
	// By module path. Programs of modules below the project may each use
	// their own version of one.
	modules := map[string][]*linkedModule{}
	for _, e := range exes {
		lists := map[Target][]listedPackage{}
		var mu sync.Mutex
		err := forTargets(e.exe.targets, func(t Target) error {
			list, err := b.listDeps(ctx, r, e.exe, t)
			mu.Lock()
			defer mu.Unlock()
			lists[t] = list
			return err
		})
		if err != nil {
			return nil, 0, err
		}
		for _, t := range e.exe.targets {
			for _, p := range lists[t] {
				addPackage(modules, e.exe, p)
			}
		}
		if e.exe.dir != "" {
			// A program in a module below the project may use the
			// project's own module: that is no dependency.
			for _, list := range modules {
				for _, m := range list {
					if sameDir(m.root, b.dir) {
						m.own = true
					}
				}
			}
		}
	}

	if err := b.resolveVendored(ctx, r, o, modules); err != nil {
		return nil, 0, err
	}

	files := map[string]string{}
	folders := map[string]string{} // folder name to module path
	var missing []string
	count := 0
	for _, u := range inOrder(modules) {
		mod, m := u.path, u.m
		folder := strings.ReplaceAll(mod, "/", "-")
		if u.n > 1 {
			folder += "@" + strconv.Itoa(u.n) // "@" is in no module path
		}
		if other, ok := folders[folder]; ok {
			return nil, 0, fmt.Errorf("modules %s and %s would share the folder %s", other, mod, folder)
		}
		folders[folder] = mod
		root := m.root
		licensed := m.own || m.workspace
		if !m.own {
			count++
			found, err := addNotices(files, folder, root, ".")
			if err != nil {
				return nil, 0, fmt.Errorf("module %s: %w", mod, err)
			}
			licensed = licensed || found
		}
		for _, rel := range slices.Sorted(maps.Keys(m.dirs)) {
			if _, err := addNotices(files, folder, root, rel); err != nil {
				return nil, 0, fmt.Errorf("module %s: %w", mod, err)
			}
		}
		given := map[string]bool{}
		for _, f := range o.ModuleFiles[mod] {
			base := filepath.Base(f)
			if given[base] {
				return nil, 0, fmt.Errorf("module %s: two ModuleFiles are named %s", mod, base)
			}
			given[base] = true
			files[folder+"/"+base] = r.Path(f)
			licensed = true
		}
		if !licensed {
			missing = append(missing, fmt.Sprintf("%s (%s)", mod, root))
		}
	}
	if len(missing) > 0 {
		return nil, 0, fmt.Errorf("no license file in %s; name one in LicensesOptions.ModuleFiles", strings.Join(missing, ", "))
	}

	goLicense, err := b.goLicense(ctx, r, exes[0].exe)
	if err != nil {
		return nil, 0, err
	}
	for _, n := range slices.Sorted(maps.Keys(o.Extra)) {
		clean := path.Clean(n)
		if _, ok := files[clean]; ok || clean == goLicenseName {
			return nil, 0, fmt.Errorf("Extra name %q is already taken", n)
		}
		files[clean] = r.Path(o.Extra[n])
	}
	files[goLicenseName] = goLicense
	return files, count, nil
}

// resolveVendored points vendored modules at their folders in the module
// cache, or the ones that replace them, and then makes one entry of
// those of a module that share a folder.
func (b *Builder) resolveVendored(ctx context.Context, r *Run, o *LicensesOptions, modules map[string][]*linkedModule) error {
	for _, mod := range slices.Sorted(maps.Keys(modules)) {
		var kept []*linkedModule
		for _, m := range modules[mod] {
			if m.vendored && !m.own {
				full, err := b.moduleDir(ctx, r, m.exe, mod)
				if err != nil {
					return err
				}
				switch {
				case full != "":
					m.root = full
				case len(o.ModuleFiles[mod]) == 0:
					return fmt.Errorf("module %s: go mod vendor leaves license files out, and the module is not in the module cache: run go mod download, or name them in LicensesOptions.ModuleFiles", mod)
				}
			}
			i := slices.IndexFunc(kept, func(k *linkedModule) bool { return sameDir(k.root, m.root) })
			if i < 0 {
				kept = append(kept, m)
				continue
			}
			kept[i].own = kept[i].own || m.own
			maps.Copy(kept[i].dirs, m.dirs)
		}
		modules[mod] = kept
	}
	return nil
}

// usedModule is one version of the module path; n counts them from 1.
type usedModule struct {
	path string
	n    int
	m    *linkedModule
}

// inOrder returns the modules by path, and the versions of one in the
// order the programs brought them.
func inOrder(modules map[string][]*linkedModule) []usedModule {
	var out []usedModule
	for _, path := range slices.Sorted(maps.Keys(modules)) {
		for i, m := range modules[path] {
			out = append(out, usedModule{path, i + 1, m})
		}
	}
	return out
}

// moduleDir returns the folder of the module mod in the module cache, or
// the one that replaces it, and "" if it is not there. It is for vendored
// projects: go mod vendor copies no LICENSES folders.
func (b *Builder) moduleDir(ctx context.Context, r *Run, e *exeInfo, mod string) (string, error) {
	cmd := b.goCommand(ctx, r, e.dir, nil, e.env, "list", "-mod=readonly", "-m", "-f", "{{.Dir}}", mod)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := r.run(cmd); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// listDeps returns the packages linked into e's program for t.
func (b *Builder) listDeps(ctx context.Context, r *Run, e *exeInfo, t Target) ([]listedPackage, error) {
	args := []string{"list"}
	if len(e.tags) > 0 {
		args = append(args, "-tags", strings.Join(e.tags, ","))
	}
	args = append(args, e.flags...)
	args = append(args, "-deps", "-json=ImportPath,Dir,Standard,DepOnly,EmbedFiles,Module", e.pkg)
	cmd := b.goCommand(ctx, r, e.dir, &t, e.env, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := r.run(cmd); err != nil {
		return nil, err
	}
	var list []listedPackage
	dec := json.NewDecoder(&out)
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return list, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		list = append(list, p)
	}
}

// sameDir reports whether a and b are one folder, by whatever names.
func sameDir(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// addPackage notes p's module and the folders in it that p comes from.
func addPackage(modules map[string][]*linkedModule, e *exeInfo, p listedPackage) {
	if p.Standard || p.Module == nil {
		return
	}
	root, vendored, version := p.Module.Dir, false, ""
	if root == "" {
		// Vendored: the module's files are under vendor/PATH.
		rel := strings.TrimPrefix(p.ImportPath, p.Module.Path)
		root = filepath.Clean(strings.TrimSuffix(p.Dir, filepath.FromSlash(rel)))
		vendored, version = true, p.Module.Version
		if r := p.Module.Replace; r != nil {
			version += " => " + r.Path + " " + r.Version
		}
	}
	var m *linkedModule
	for _, o := range modules[p.Module.Path] {
		if o.vendored != vendored {
			continue
		}
		if vendored && o.version == version || !vendored && (o.root == root || sameDir(o.root, root)) {
			m = o
			break
		}
	}
	if m == nil {
		m = &linkedModule{root: root, workspace: p.Module.Main, vendored: vendored, version: version,
			exe: e, dirs: map[string]bool{}}
		modules[p.Module.Path] = append(modules[p.Module.Path], m)
	}
	if !p.DepOnly { // the program itself
		m.own = true
	}
	add := func(dir string) {
		// From the root as this package's go command named it.
		rel, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsLocal(rel) {
			return
		}
		for ; rel != "."; rel = filepath.Dir(rel) {
			m.dirs[rel] = true
		}
	}
	add(p.Dir)
	for _, f := range p.EmbedFiles {
		add(filepath.Join(p.Dir, filepath.Dir(filepath.FromSlash(f))))
	}
}

// addNotices adds the license and notice files of the folder rel of the
// module at root, and reports whether one of them is a license.
func addNotices(files map[string]string, folder, root, rel string) (licensed bool, err error) {
	dir := filepath.Join(root, rel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	prefix := path.Join(folder, filepath.ToSlash(rel))
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Name() == "LICENSES" && !regularFile(p) {
			sub, err := os.ReadDir(p)
			if err != nil {
				return false, err
			}
			for _, f := range sub {
				if q := filepath.Join(p, f.Name()); regularFile(q) {
					files[path.Join(prefix, e.Name(), f.Name())] = q
					licensed = true
				}
			}
			continue
		}
		license, notice := noticeKind(e.Name())
		license = license || e.Name() == "LICENSES"
		if (license || notice) && regularFile(p) {
			files[path.Join(prefix, e.Name())] = p
			licensed = licensed || license
		}
	}
	return licensed, nil
}

// regularFile reports whether p is a file, or a link to one.
func regularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// noticeKind reports whether a file's name says that it is a license, or
// another notice that goes with one.
func noticeKind(name string) (license, notice bool) {
	name = strings.ToLower(name)
	if path.Ext(name) == ".go" {
		return false, false
	}
	stem := name
	if i := strings.IndexAny(name, ".-_"); i >= 0 {
		stem = name[:i]
	}
	switch stem {
	case "license", "licence", "copying", "unlicense", "ofl":
		return true, false
	case "notice", "notices", "copyright", "patents":
		return false, true
	}
	return false, false
}

// goLicense returns the license file of the Go that builds e.
func (b *Builder) goLicense(ctx context.Context, r *Run, e *exeInfo) (string, error) {
	cmd := b.goCommand(ctx, r, e.dir, nil, e.env, "env", "GOROOT")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := r.run(cmd); err != nil {
		return "", err
	}
	goroot := strings.TrimSpace(out.String())
	return findGoLicense(goroot, distroGoLicenses)
}

// findGoLicense looks for Go's license: in GOROOT, where the archives
// and installers of go.dev put it; then where the packagers that leave it
// out of GOROOT put it for that GOROOT; then in others.
func findGoLicense(goroot string, others []string) (string, error) {
	// ".." below means the folder the files are in, not the link's.
	root := goroot
	if r, err := filepath.EvalSymlinks(goroot); err == nil {
		root = r
	}
	paths := []string{filepath.Join(root, "LICENSE")}
	base := filepath.Base(root)
	share := filepath.Join(root, "..", "..", "share", "doc")
	if base == "libexec" { // Homebrew: Cellar/go/VERSION
		paths = append(paths, filepath.Join(root, "..", "LICENSE"))
	}
	if v, ok := strings.CutPrefix(base, "go-"); ok {
		paths = append(paths,
			filepath.Join(share, base, "LICENSE"),                // MacPorts
			filepath.Join(share, "golang-"+v+"-go", "copyright")) // Debian, Ubuntu
	}
	for _, p := range append(paths, others...) {
		if regularFile(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("no Go LICENSE in GOROOT %s or where packagers put it: %s; a Go from go.dev has one", goroot, strings.Join(append(paths[1:], others...), ", "))
}

// writeLicenses replaces the folder dir with files.
func writeLicenses(dir string, files map[string]string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case len(entries) > 0 && !regularFile(filepath.Join(dir, goLicenseName)):
		return fmt.Errorf("%s has files but no %s, so this step did not write it; remove it or use another name", dir, goLicenseName)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // no-op after the rename
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data, err := os.ReadFile(files[name])
		if err != nil {
			return err
		}
		if err := writeAtomic(filepath.Join(tmp, filepath.FromSlash(name)), data, 0o644); err != nil {
			return err
		}
	}
	// The same modes whatever the umask: packages copy them.
	err = filepath.WalkDir(tmp, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return os.Chmod(p, 0o755)
	})
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}
