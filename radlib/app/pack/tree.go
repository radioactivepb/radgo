package pack

import (
	"io/fs"
	"os"
	"path/filepath"
)

// sourceFile is one file a value of Resources or LinuxFiles puts into a
// package.
type sourceFile struct {
	rel  string // slash path below the folder that was named, "" for a file
	path string
}

// sourceFiles returns src itself, or, if it is a folder, the files in it
// in lexical order. A link to a file counts as a file; .git folders,
// links to folders below src and dangling links are left out. The list is
// complete before anything is copied, so a package written inside src
// does not copy itself.
func sourceFiles(src string) ([]sourceFile, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return []sourceFile{{path: src}}, nil
	}
	// src itself may be a link to a folder, which WalkDir would not enter.
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return nil, err
	}
	var out []sourceFile
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
				return nil
			}
		} else if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out = append(out, sourceFile{rel: filepath.ToSlash(rel), path: p})
		return nil
	})
	return out, err
}
