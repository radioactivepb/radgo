package lsp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/shellenv"
)

// ServerConfig says how to run a language server and for which files.
// The package ships no list of servers: which one a program offers for a
// language is the program's choice. A program that supports several keeps
// a []ServerConfig (radui's lspedit.Servers runs one from such a table).
//
// Experimental: new in 0.4.
type ServerConfig struct {
	// Command is the server's program: a bare name such as "gopls", looked
	// up as the user's shell would, or an absolute path. A relative path
	// is refused, as it could name a program inside the project.
	Command string
	// Args are the program's arguments, such as "--stdio".
	Args []string
	// Languages maps the files the server takes to their LSP language IDs.
	// A key is a file extension with its dot (".go"), in lower case, or a
	// whole file name ("CMakeLists.txt").
	Languages map[string]string
	// RootMarkers are the names that mark a project's root folder, the
	// most telling first: {"go.work", "go.mod", ".git"}. See FindRoot.
	RootMarkers []string
	// Dirs, if set, lists more folders to look in when Command is not on
	// the PATH, such as GOPATH/bin. Relative folders are skipped. It may
	// run on several goroutines at once.
	Dirs func(ctx context.Context) []string
}

// LanguageID returns the language ID of the file at path, and whether
// the server takes it: the whole file name is looked up first, then the
// extension in lower case.
func (s *ServerConfig) LanguageID(path string) (string, bool) {
	base := filepath.Base(path)
	if id, ok := s.Languages[base]; ok {
		return id, true
	}
	ext := strings.ToLower(filepath.Ext(base))
	if ext == "" {
		return "", false
	}
	id, ok := s.Languages[ext]
	return id, ok
}

// Find returns the path of the server's program. It looks on the PATH of
// the user's login shell (sys/shellenv), so that a program started from
// the macOS Dock finds it too, and then in Dirs. When the server is not
// installed the error is exec.ErrNotFound under errors.Is.
//
// It may start the user's shell, which takes a while: do not call it on
// a UI goroutine.
func (s *ServerConfig) Find(ctx context.Context) (string, error) {
	name := s.Command
	missing := &exec.Error{Name: name, Err: exec.ErrNotFound}
	if filepath.IsAbs(name) {
		p, err := exec.LookPath(name)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return "", missing
		}
		return p, err
	}
	if name == "" || filepath.Base(name) != name {
		return "", fmt.Errorf("lsp: server command %q: want a program name or an absolute path", name)
	}
	p, err := shellenv.LookPath(ctx, name)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil && filepath.IsAbs(p) {
		return p, nil
	}
	if s.Dirs != nil {
		for _, dir := range s.Dirs(ctx) {
			if !filepath.IsAbs(dir) {
				continue
			}
			if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return p, nil
			}
		}
	}
	return "", missing
}

// Start finds the server's program and runs it for the project in the
// folder root, as the function Start does. The server gets the
// environment of the user's login shell, without the relative folders of
// its PATH, which would name folders of the project. opt.RootURI is set
// to root when it is empty. With root "" the server has no project: it
// runs in the home folder and no RootURI is sent. opt may be nil and is
// not changed.
//
// A language server runs code that the project chooses (build scripts,
// plugins, a project's own compiler), so start one only for folders the
// user trusts.
func (s *ServerConfig) Start(ctx context.Context, root string, opt *Options) (*Client, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	exe, err := s.Find(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, s.Args...)
	env, _ := shellenv.Environ(ctx) // the process's own when the shell fails
	env = absolutePATH(env)
	if runtime.GOOS == "windows" {
		// cmd.exe, which runs .cmd servers such as npm's, would look for
		// programs such as node in the project's folder first.
		env = append(env[:len(env):len(env)], "NoDefaultCurrentDirectoryInExePath=1")
	}
	cmd.Env = env
	if root != "" {
		cmd.Dir = root
		if o.RootURI == "" {
			o.RootURI = FileURI(root)
		}
	} else if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	return Start(ctx, cmd, &o)
}

// absolutePATH returns env without the relative folders of its PATH, an
// empty one included, which means the current folder. The server runs in
// the project's folder, and the programs that it starts by name (also the
// interpreter in "#!/usr/bin/env node") must not come from there.
func absolutePATH(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, list, _ := strings.Cut(kv, "=")
		if key != "PATH" && (runtime.GOOS != "windows" || !strings.EqualFold(key, "PATH")) {
			out = append(out, kv)
			continue
		}
		var dirs []string
		for _, d := range filepath.SplitList(list) {
			if !filepath.IsAbs(d) {
				continue
			}
			if strings.ContainsRune(d, filepath.ListSeparator) {
				d = `"` + d + `"` // it was quoted, on Windows
			}
			dirs = append(dirs, d)
		}
		// With none left it goes: an empty PATH is the current folder too.
		if len(dirs) > 0 {
			out = append(out, key+"="+strings.Join(dirs, string(filepath.ListSeparator)))
		}
	}
	return out
}

// FindRoot returns the project root of the folder dir: the nearest
// folder at or above dir that holds markers[0] (a file or a folder), else
// the nearest one that holds markers[1], and so on. So the order of
// markers is their priority: with {"go.work", "go.mod"} a go.work further
// up wins over a nearer go.mod. When no folder holds any marker, it
// returns dir and false.
//
// On Unix a marker does not count in a folder that every user may write to,
// such as /tmp, when it belongs to somebody else than this user, root or the
// folder's owner: any user could put it there to have the files below taken
// for a project of theirs.
//
// Experimental: new in 0.4.
func FindRoot(dir string, markers ...string) (root string, ok bool) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for _, m := range markers {
		for d := dir; ; {
			if _, err := os.Stat(filepath.Join(d, m)); err == nil && !planted(d, m) {
				return d, true
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	return dir, false
}
