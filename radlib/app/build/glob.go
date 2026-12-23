package build

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// expand turns input patterns into a sorted list of absolute file
// paths. See Step.Inputs for the pattern rules.
func (b *Builder) expand(patterns []string) ([]string, error) {
	var files []string
	for _, p := range patterns {
		// Only what the caller wrote is a pattern: the project root
		// may hold "[", "*" or "?" itself (#522).
		base, pat := b.splitPattern(p)
		full := filepath.Join(base, filepath.FromSlash(pat))
		if !hasMeta(pat) {
			var err error
			if files, err = b.appendPath(files, full); err != nil {
				return nil, err
			}
			continue
		}
		// Walk from the longest leading run of elements without
		// pattern characters.
		elems := strings.Split(pat, "/")
		i := 0
		for i < len(elems) && !hasMeta(elems[i]) {
			i++
		}
		root := globRoot(base, elems[:i])
		elems = elems[i:]
		for _, e := range elems {
			if _, err := path.Match(e, ""); err != nil {
				return nil, &os.PathError{Op: "match", Path: p, Err: err}
			}
		}
		// "icon [large].png" may be the name of a file: what exists
		// under the pattern's own name is an input as well.
		if _, err := os.Lstat(full); err == nil {
			if files, err = b.appendPath(files, full); err != nil {
				return nil, err
			}
		}
		if _, err := os.Stat(root); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err := b.walk(root, func(f string) {
			rel, err := filepath.Rel(root, f)
			if err == nil && matchElems(elems, strings.Split(filepath.ToSlash(rel), "/")) {
				files = append(files, f)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return dedupSorted(files), nil
}

// expandPaths is expand for paths that are never patterns, such as a
// step's outputs: each is a file or a directory (every file under it),
// whatever characters its name holds.
func (b *Builder) expandPaths(paths []string) ([]string, error) {
	var files []string
	for _, p := range paths {
		var err error
		if files, err = b.appendPath(files, b.abs(p, ".")); err != nil {
			return nil, err
		}
	}
	return dedupSorted(files), nil
}

// appendPath appends the file abs, or every file under the directory
// abs, to files. A path that does not exist adds nothing.
func (b *Builder) appendPath(files []string, abs string) ([]string, error) {
	fi, err := os.Stat(abs)
	switch {
	case os.IsNotExist(err):
		return files, nil
	case err != nil:
		return nil, err
	case !fi.IsDir():
		return append(files, abs), nil
	}
	err = b.walk(abs, func(f string) { files = append(files, f) })
	return files, err
}

// splitPattern splits an input pattern into the directory it is
// relative to, which is taken as it is, and the cleaned, slash-separated
// pattern below it. That directory is the project root for a relative
// pattern and for an absolute one that lies in the project; for any
// other absolute pattern it is the root of its volume ("/", `C:\`).
func (b *Builder) splitPattern(p string) (base, pat string) {
	if !filepath.IsAbs(p) {
		return b.dir, filepath.ToSlash(filepath.Clean(p))
	}
	p = filepath.Clean(p)
	if rel, err := filepath.Rel(b.dir, p); err == nil && filepath.IsLocal(rel) {
		return b.dir, filepath.ToSlash(rel)
	}
	base = filepath.VolumeName(p) + string(filepath.Separator)
	pat = strings.TrimLeft(filepath.ToSlash(p[len(filepath.VolumeName(p)):]), "/")
	if pat == "" {
		pat = "."
	}
	return base, pat
}

// globRoot joins base with the leading pattern elements that hold no
// pattern characters. filepath.Join keeps the separator of a volume
// root, so a pattern at a drive root is searched from `C:\` and not
// from "C:", which is the current directory on that drive.
func globRoot(base string, lead []string) string {
	return filepath.Join(append([]string{base}, lead...)...)
}

// walk calls fn for every regular file (or symlink to one) under root,
// skipping .git, the output directory and the cache directory below
// root. A root that is itself a link to a directory is followed: the
// caller named it. Links to directories below it are not.
func (b *Builder) walk(root string, fn func(string)) error {
	skip := func(p string, _ fs.DirEntry) bool { return p == b.outDir || p == b.cacheDir }
	if li, err := os.Lstat(root); err == nil && !li.IsDir() {
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			root += string(filepath.Separator) // WalkDir's Lstat then follows the link
			// Through the link these two have other paths.
			out, _ := os.Stat(b.outDir)
			cache, _ := os.Stat(b.cacheDir)
			skip = func(_ string, d fs.DirEntry) bool {
				fi, err := d.Info()
				return err == nil && (os.SameFile(fi, out) || os.SameFile(fi, cache))
			}
		}
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || skip(p, d)) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if fi, err := os.Stat(p); err != nil || fi.IsDir() {
				return nil // dangling, or a link to a directory: not followed
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		fn(p)
		return nil
	})
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// matchElems matches path elements against pattern elements, where "**"
// matches zero or more elements.
func matchElems(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchElems(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

func dedupSorted(s []string) []string {
	sort.Strings(s)
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}
