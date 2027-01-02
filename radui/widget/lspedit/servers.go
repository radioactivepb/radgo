package lspedit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/sys/shellenv"
	"git.radon.win/radon/radgo/radui/widget"
)

var (
	// ErrNoServer is Servers.Open's error for a file that no config takes.
	ErrNoServer = errors.New("lspedit: no language server for this file")
	// ErrNotAllowed is Servers.Open's error when ServersOptions.Allow
	// said no.
	ErrNotAllowed = errors.New("lspedit: the language server was not allowed to start")
)

// ServersOptions configures Servers. The zero value (or nil) is valid.
//
// The callbacks are told which server it is about: cfg is its entry in the
// table that NewServers was given (a copy: do not change it), and root the
// project's folder, or "" for files outside a project.
type ServersOptions struct {
	// OnStatus, if set, is told on the UI goroutine when a server's state
	// changes, as WorkspaceOptions.OnStatus is. It is also called from
	// inside Open, before Open returns.
	OnStatus func(cfg *lsp.ServerConfig, root string, s Status, detail string)
	// Allow, if set, is asked on the UI goroutine before a server is
	// started for a project. A server runs code that the project chooses
	// (build scripts, plugins), so a program that opens files from
	// strangers should not allow every one. It cannot wait for a dialog:
	// to ask the user, return false, and when they agree (Root.Confirm)
	// call Open again with Allow saying true. Nil allows every project.
	Allow func(cfg *lsp.ServerConfig, root string) bool
	// Configure, if set, changes a server's options before each start:
	// InitializationOptions, Settings, ClientName, OnMessage and so on.
	// Snippets and PullDiagnostics are set already, as the bindings handle
	// both; clear them to turn them off. Leave OnApplyEdit alone. It runs
	// off the UI goroutine, and for several servers at once.
	Configure func(cfg *lsp.ServerConfig, root string, opt *lsp.Options)
}

// Servers runs the language servers of a program from a table: one
// Workspace for each server and project root, started when the first file
// needs it. Its methods must be called on the UI goroutine.
//
// Workspaces run until Close, also after their last editor detaches, as
// servers are slow to start.
//
// Experimental: new in 0.4.
type Servers struct {
	r      *widget.Root
	table  []lsp.ServerConfig
	opt    ServersOptions
	spaces map[serverKey]*Workspace
	closed bool
}

type serverKey struct {
	config int
	root   string
}

// NewServers returns Servers for table. Where two configs take a file,
// the first one in the table gets it. No server starts yet.
//
// Experimental: new in 0.4.
func NewServers(r *widget.Root, table []lsp.ServerConfig, opt *ServersOptions) *Servers {
	s := &Servers{r: r, table: slices.Clone(table), spaces: map[serverKey]*Workspace{}}
	for i := range s.table {
		c := &s.table[i]
		c.Args = slices.Clone(c.Args)
		c.Languages = maps.Clone(c.Languages)
		c.RootMarkers = slices.Clone(c.RootMarkers)
	}
	if opt != nil {
		s.opt = *opt
	}
	return s
}

// Open binds ed, whose buffer holds the file at path, to the language
// server for that file, starting it if needed. The file need not exist
// yet. A binding of ed to one of these servers, from Open or
// Workspace.Attach, is detached first, whatever Open then returns. A file
// can be in one editor at a time: a second one gets an error. Use the
// binding's Workspace for the server's state.
//
// On an error the Binding is nil: ErrNoServer when no config takes the
// file, ErrNotAllowed when ServersOptions.Allow refused. A server that is
// not installed is not an error here: its workspace reports
// StatusNotInstalled, and the next Open looks for it again.
//
// The project root is found with lsp.FindRoot from the config's
// RootMarkers. Files outside any project share one server per config.
// The server's edits (rename, quick fixes) may change files under the
// root that no editor holds; with no project, or a root that is or holds
// the home folder, or is a file system root, only open files change.
//
// To follow Go to Definition into another file, attach that editor to
// this binding's Workspace (Workspace.Attach) rather than calling Open:
// a dependency has a project root of its own and would get a second
// server.
//
// Each binding has its own Actions; a program with tabs adds those of the
// shown editor (Root.AddActions) and removes the others
// (Root.RemoveActions).
//
// Open reads the file system on the UI goroutine, which can take a while
// on a network drive.
func (s *Servers) Open(ed *widget.CodeEditor, path string, opt *Options) (*Binding, error) {
	if s.closed {
		return nil, lsp.ErrClosed
	}
	s.detach(ed)
	path, err := realPath(path)
	if err != nil {
		return nil, fmt.Errorf("lspedit: %w", err)
	}
	i, lang := 0, ""
	for ; i < len(s.table); i++ {
		if id, ok := s.table[i].LanguageID(path); ok {
			lang = id
			break
		}
	}
	if i == len(s.table) {
		return nil, ErrNoServer
	}
	cfg := &s.table[i]
	root, ok := lsp.FindRoot(filepath.Dir(path), cfg.RootMarkers...)
	if !ok {
		root = ""
	}
	key := serverKey{i, root}
	w := s.spaces[key]
	switch {
	case w == nil || w.closed: // closed by the program: start anew
		if s.opt.Allow != nil && !s.opt.Allow(cfg, root) {
			return nil, ErrNotAllowed
		}
		if s.closed { // by Allow
			return nil, lsp.ErrClosed
		}
		// Known before its first OnStatus, which may call Open or Close.
		w = s.newSpace(cfg, root)
		s.spaces[key] = w
		w.launch()
	case w.state == StatusNotInstalled:
		w.rescan.Store(true) // the install may have added to the PATH
		w.Restart()
	}
	if s.closed { // by Allow or OnStatus
		return nil, lsp.ErrClosed
	}
	s.detach(ed) // again: OnStatus may have bound it
	b, err := w.Attach(ed, lsp.FileURI(path), lang, opt)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// detach ends ed's bindings to any of the servers.
func (s *Servers) detach(ed *widget.CodeEditor) {
	for _, w := range s.spaces {
		for _, b := range slices.Clone(w.bindings) {
			if b.ed == ed {
				b.Detach()
			}
		}
	}
}

// newSpace makes the workspace of cfg in root; the caller launches it.
func (s *Servers) newSpace(cfg *lsp.ServerConfig, root string) *Workspace {
	configure := s.opt.Configure
	wo := &WorkspaceOptions{EditFolders: editFolders(root)}
	if on := s.opt.OnStatus; on != nil {
		wo.OnStatus = func(st Status, detail string) { on(cfg, root, st, detail) }
	}
	var w *Workspace
	w = newWorkspace(s.r, func(ctx context.Context, o *lsp.Options) (*lsp.Client, error) {
		if w.rescan.Swap(false) {
			shellenv.Reset() // here, as it waits for a shell that is running
		}
		if configure != nil {
			configure(cfg, root, o)
		}
		return cfg.Start(ctx, root, o)
	}, wo)
	w.root = root // before the caller launches it
	return w
}

// Close stops every server, all at the same time, as Workspace.Close
// does. It blocks until they have stopped or ctx ends.
func (s *Servers) Close(ctx context.Context) error {
	if s.closed {
		return nil
	}
	s.closed = true
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		done []*Workspace
	)
	for _, w := range s.spaces {
		stop := w.shut()
		if stop == nil {
			continue // closed by the program
		}
		done = append(done, w)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := stop(ctx); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for _, w := range done {
		w.status(StatusStopped, "")
	}
	return errors.Join(errs...)
}

// realPath is path made absolute, with symbolic links resolved, as
// servers name files (on macOS /var is /private/var). Of a file that does
// not exist yet the folder is resolved.
func realPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p, nil
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path)), nil
	}
	return path, nil
}

// editFolders is root, unless there is no project, root is a file system
// root or is or holds the home folder, or the home folder is not known:
// then server edits may change no file that is not open. Folders are
// compared as files, not as names, for file systems that ignore case.
func editFolders(root string) []string {
	if root == "" || filepath.Dir(root) == root {
		return nil
	}
	ri, err := os.Stat(root)
	if err != nil {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	homes := []string{home}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		homes = append(homes, h)
	}
	for _, d := range homes {
		for {
			if fi, err := os.Stat(d); err == nil && os.SameFile(fi, ri) {
				return nil
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	return []string{root}
}
