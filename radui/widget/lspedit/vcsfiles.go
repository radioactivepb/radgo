package lspedit

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp"
)

// A version control system's own folder holds commands that its tools run
// (git's hooks and config), so no edit from a language server changes what
// is in one. net/lsp refuses edits that create, rename or delete files; if
// it ever passes them on, the old and the new path both belong here.

// errVersionControl is an edit of a file of a version control system.
var errVersionControl = errors.New("a language server may not change a version control folder (.git, .hg, .svn, .jj or a git repository's own)")

// underVersionControl reports whether u names a file in a version control
// folder, or such a folder itself, as the URI is written or with its links
// followed.
func underVersionControl(u lsp.URI) bool {
	windows := runtime.GOOS == "windows"
	// The name alone first, which does not touch the disk.
	if p, err := u.Path(); err == nil && hasVersionControlName(filepath.Clean(p), windows) {
		return true
	}
	p, err := localPath(u)
	if err != nil {
		return false // no file of this computer: nothing to follow
	}
	if inGitDirectory(p) {
		return true
	}
	r, err := filepath.EvalSymlinks(p)
	return err == nil && (hasVersionControlName(r, windows) || inGitDirectory(r))
}

// inGitDirectory reports whether path, or a folder above it, holds what git
// takes for a repository's own folder: objects and refs beside HEAD. A
// bare repository, and the folder a .git file points at, can have any name.
// The search ends at the top of a working tree, a folder with a .git in it:
// a worktree may well lie inside its bare repository, and its files are no
// part of that.
func inGitDirectory(path string) bool {
	isDir := func(name string) bool {
		fi, err := os.Stat(name)
		return err == nil && fi.IsDir()
	}
	for dir := filepath.Clean(path); ; {
		// Lstat: git takes a HEAD that is a link to a ref not yet made.
		if fi, err := os.Lstat(filepath.Join(dir, "HEAD")); err == nil && !fi.IsDir() &&
			isDir(filepath.Join(dir, "objects")) && isDir(filepath.Join(dir, "refs")) {
			return true
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return false
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false
		}
		dir = up
	}
}

// hasVersionControlName reports whether a name in the clean path is .git,
// .hg, .svn or .jj, in any case, as macOS and Windows find them. For a Windows
// path, a name also counts without what Windows drops from it (dots and
// spaces at its end, and a stream as in ".git::$INDEX_ALLOCATION"), and as
// the short name the folder gets (GIT~1).
func hasVersionControlName(path string, windows bool) bool {
	if windows {
		path = strings.ReplaceAll(path, `\`, "/")
	}
	for name := range strings.SplitSeq(path, "/") {
		if windows {
			name, _, _ = strings.Cut(name, ":")
			name = strings.TrimRight(name, ". ")
		}
		for _, v := range []string{".git", ".hg", ".svn", ".jj"} {
			if strings.EqualFold(name, v) || windows && strings.EqualFold(name, v[1:]+"~1") {
				return true
			}
		}
	}
	return false
}
