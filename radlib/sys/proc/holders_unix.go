//go:build linux || darwin

package proc

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// resolveDir makes dir absolute and resolves its links.
func resolveDir(dir string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("proc: holders: %w", &fs.PathError{Op: "lstat", Path: dir, Err: syscall.ENOENT})
	}
	full := dir
	if !filepath.IsAbs(full) {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("proc: holders: %w", err)
		}
		// Not filepath.Join, which would drop "link/.." before the link
		// has been followed.
		full = wd + "/" + full
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", fmt.Errorf("proc: holders: %w", err)
	}
	return real, nil
}

// pathSet gathers what one process holds below a folder.
type pathSet struct {
	dir   string // resolved
	paths map[string]bool
}

// add records path if it is dir or lies below it.
func (s *pathSet) add(path string) {
	rest, ok := strings.CutPrefix(path, s.dir)
	if !ok || rest != "" && rest[0] != '/' && s.dir != "/" {
		return
	}
	if s.paths == nil {
		s.paths = map[string]bool{}
	}
	s.paths[path] = true
}

func (s *pathSet) sorted() []string {
	out := make([]string, 0, len(s.paths))
	for p := range s.paths {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}
