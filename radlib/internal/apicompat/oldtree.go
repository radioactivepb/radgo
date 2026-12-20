package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// pathMapFlag collects repeated -oldpath old=new flags.
type pathMapFlag []pathMapping

func (m *pathMapFlag) String() string { return "" }

func (m *pathMapFlag) Set(s string) error {
	o, n, ok := strings.Cut(s, "=")
	if !ok || o == "" || n == "" {
		return errors.New("want old/import/path=new/import/path")
	}
	for _, e := range *m {
		if e.Old == o {
			return fmt.Errorf("%s mapped twice", o)
		}
	}
	*m = append(*m, pathMapping{Old: o, New: n})
	return nil
}

// oldSub is one -oldsub dir=ref: the old tree holds ref's whole tree in
// the folder dir (slash-separated, relative to the module root).
type oldSub struct {
	Dir, Ref string
}

// oldSubFlag collects repeated -oldsub dir=ref flags, in order.
type oldSubFlag []oldSub

func (s *oldSubFlag) String() string { return "" }

func (s *oldSubFlag) Set(v string) error {
	d, ref, ok := strings.Cut(v, "=")
	if !ok || d == "" || ref == "" {
		return errors.New("want dir=ref")
	}
	d = strings.TrimSuffix(filepath.ToSlash(d), "/")
	if c := path.Clean(d); c != d || d == "." || path.IsAbs(d) || d == ".." || strings.HasPrefix(d, "../") {
		return fmt.Errorf("%q: want a clean folder below the module root, like radlib", d)
	}
	for _, e := range *s {
		if hasPathPrefix(d, e.Dir) || hasPathPrefix(e.Dir, d) {
			return fmt.Errorf("folders %s and %s overlap", e.Dir, d)
		}
	}
	*s = append(*s, oldSub{Dir: d, Ref: ref})
	return nil
}

// assembleOld builds the old tree from several git refs of the repository
// top, each a whole module (its go.mod at the top of the ref), extracted
// into its folder of one temporary directory. This is how the radgo
// module, which holds radlib/ and radui/, is compared with the last
// releases of the two modules it replaced.
//
// The assembled tree's root module has the path modPath (the new tree's),
// so its packages are modPath/<dir>/...; each sub-module's own path (as
// its go.mod names it) is mapped to modPath/<dir>, which is how the old
// sources' imports of each other (radui-go/v2 importing radlib-go/v2)
// resolve to the folders and type-check as radgo packages. maps (-oldpath)
// are added to those mappings and win over them for the same old path.
// The root requires what the sub-modules require, without the sub-modules
// themselves.
func assembleOld(res *resolver, top, modPath string, subs []oldSub, maps []pathMapping) (*tree, error) {
	root, err := res.tempDir("apicompat-old-")
	if err != nil {
		return nil, err
	}
	gm := &goMod{Module: modPath, Require: map[string]string{}, Replace: map[string]replacement{}}
	t := &tree{res: res, mod: gm, deps: map[string]*depResult{}}
	var labels []string
	explicit := map[string]string{}
	for _, m := range maps {
		explicit[m.Old] = m.New
	}
	subMods := map[string]bool{}
	var mods []*goMod
	for _, s := range subs {
		if _, err := git(top, "rev-parse", "--verify", "--quiet", s.Ref+"^{commit}"); err != nil {
			return nil, fmt.Errorf("-oldsub %s: git ref %q not found in %s", s.Dir, s.Ref, top)
		}
		dst := filepath.Join(root, filepath.FromSlash(s.Dir))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return nil, err
		}
		if err := extract(top, "", s.Ref, dst); err != nil {
			return nil, err
		}
		sm, err := parseGoMod(dst)
		if err != nil {
			return nil, fmt.Errorf("-oldsub %s=%s: %v", s.Dir, s.Ref, err)
		}
		if subMods[sm.Module] {
			return nil, fmt.Errorf("-oldsub %s=%s: module %s given twice", s.Dir, s.Ref, sm.Module)
		}
		subMods[sm.Module] = true
		mods = append(mods, sm)
		// The folder is part of the root module now, not a nested module
		// that packageDirs would skip.
		for _, f := range []string{"go.mod", "go.sum"} {
			if err := os.Remove(filepath.Join(dst, f)); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
		t.subs = append(t.subs, module{Path: sm.Module, Dir: dst, GoVersion: sm.goVersion()})
		if n, ok := explicit[sm.Module]; ok {
			// The folder's packages are compared under the -oldpath
			// target too, as the imports of them are.
			t.pathMap = append(t.pathMap, pathMapping{Old: modPath + "/" + s.Dir, New: n})
		} else {
			t.pathMap = append(t.pathMap, pathMapping{Old: sm.Module, New: modPath + "/" + s.Dir})
		}
		labels = append(labels, s.Dir+"="+refLabel(top, s.Ref))
		res.logf("old tree: %s from %s (module %s)", s.Dir, s.Ref, sm.Module)
	}
	for _, sm := range mods {
		for p, v := range sm.Require {
			if subMods[p] {
				continue
			}
			if have, ok := gm.Require[p]; ok && have != v {
				res.logf("old tree: %s required at %s and %s; using %s", p, have, v, maxVersion(have, v))
				v = maxVersion(have, v)
			}
			gm.Require[p] = v
		}
		for p, r := range sm.Replace {
			if !subMods[p] {
				gm.Replace[p] = r
			}
		}
		if goVersionLess(gm.Go, sm.Go) {
			gm.Go = sm.Go
		}
	}
	t.pathMap = append(t.pathMap, maps...)
	for _, m := range t.pathMap {
		res.logf("old tree: import path %s is compared as %s", m.Old, m.New)
	}
	t.Label = strings.Join(labels, ", ")
	t.Root = module{Path: modPath, Dir: root, GoVersion: gm.goVersion()}
	return t, nil
}

// goVersionLess reports whether go.mod go version a is older than b ("" is
// oldest).
func goVersionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// semverRE matches a semantic version tag: v1.2.3, v1.2.3-rc.1,
// v1.2.3+meta. Groups: major, minor, patch, prerelease.
var semverRE = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// semverLess reports whether semantic version a sorts before b (both match
// semverRE), by the semver precedence rules.
func semverLess(a, b string) bool {
	ma, mb := semverRE.FindStringSubmatch(a), semverRE.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		if c := cmpNum(ma[i], mb[i]); c != 0 {
			return c < 0
		}
	}
	pa, pb := ma[4], mb[4]
	switch {
	case pa == pb:
		return false
	case pa == "":
		return false // a release sorts after its prereleases
	case pb == "":
		return true
	}
	ia, ib := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		x, y := ia[i], ib[i]
		if x == y {
			continue
		}
		xn, yn := isNum(x), isNum(y)
		switch {
		case xn && yn:
			return cmpNum(x, y) < 0
		case xn != yn:
			return xn // numeric identifiers sort first
		default:
			return x < y
		}
	}
	return len(ia) < len(ib)
}

// maxVersion returns the higher of two module versions; if either is not
// a plain semantic version, b.
func maxVersion(a, b string) string {
	if semverRE.MatchString(a) && semverRE.MatchString(b) && semverLess(b, a) {
		return a
	}
	return b
}

// cmpNum compares two decimal digit strings without leading zeros.
func cmpNum(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func isNum(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// latestTag returns the highest semantic-version tag (v1.2.3, see
// semverRE) reachable from HEAD of the git work tree containing dir. Tags
// with any other name, such as legacy/radlib-go/v2.0.0, are not considered.
func latestTag(dir string) (string, error) {
	out, err := git(dir, "tag", "--merged", "HEAD")
	if err != nil {
		return "", err
	}
	var tags []string
	for _, t := range strings.Split(out, "\n") {
		if semverRE.MatchString(t) {
			tags = append(tags, t)
		}
	}
	if len(tags) == 0 {
		return "", errors.New("no v<major>.<minor>.<patch> tag reachable from HEAD (tags like legacy/... are not considered)")
	}
	sort.Slice(tags, func(i, j int) bool { return semverLess(tags[i], tags[j]) })
	return tags[len(tags)-1], nil
}
