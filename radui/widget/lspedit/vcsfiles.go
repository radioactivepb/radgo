package lspedit

import (
	"errors"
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
var errVersionControl = errors.New("a language server may not change .git, .hg or .svn")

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
	r, err := filepath.EvalSymlinks(p)
	return err == nil && hasVersionControlName(r, windows)
}

// hasVersionControlName reports whether a name in the clean path is .git,
// .hg or .svn, in any case, as macOS and Windows find them. For a Windows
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
		for _, v := range []string{".git", ".hg", ".svn"} {
			if strings.EqualFold(name, v) || windows && strings.EqualFold(name, v[1:]+"~1") {
				return true
			}
		}
	}
	return false
}
