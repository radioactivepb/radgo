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
		abs := b.abs(p, ".")
		if !hasMeta(filepath.ToSlash(abs)) {
			fi, err := os.Stat(abs)
			switch {
			case os.IsNotExist(err):
				continue
			case err != nil:
				return nil, err
			case !fi.IsDir():
				files = append(files, abs)
				continue
			}
			err = b.walk(abs, func(f string) { files = append(files, f) })
			if err != nil {
				return nil, err
			}
			continue
		}
		// Split off the longest leading run of elements without
		// pattern characters and walk from there.
		elems := strings.Split(filepath.ToSlash(abs), "/")
		i := 0
		for i < len(elems) && !hasMeta(elems[i]) {
			i++
		}
		root := filepath.FromSlash(strings.Join(elems[:i], "/"))
		if root == "" {
			root = "/"
		}
		pat := elems[i:]
		for _, e := range pat {
			if _, err := path.Match(e, ""); err != nil {
				return nil, &os.PathError{Op: "match", Path: p, Err: err}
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
			if err == nil && matchElems(pat, strings.Split(filepath.ToSlash(rel), "/")) {
				files = append(files, f)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return dedupSorted(files), nil
}

// walk calls fn for every regular file (or symlink to one) under root,
// skipping .git, the output directory and the cache directory below
// root.
func (b *Builder) walk(root string, fn func(string)) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || p == b.outDir || p == b.cacheDir) {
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
