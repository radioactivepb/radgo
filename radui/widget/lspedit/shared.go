package lspedit

import (
	"maps"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
)

// shared is what the whole program has open: the files that bound editors
// hold and the language servers that run. An edit from one server must not
// write under another's editor, and every server whose workspace has a
// changed file must hear of it (radgo issue #299). The mutex is for
// programs whose windows do not share a UI goroutine.
var shared = struct {
	sync.Mutex
	// editors holds each bound editor's file: its latest binding's, as
	// a program may attach an editor again without a Detach.
	editors map[*widget.CodeEditor]editorFile
	// servers holds the folders of each running server's workspace, none
	// where they are not known.
	servers map[*lsp.Client][]string
}{editors: map[*widget.CodeEditor]editorFile{}, servers: map[*lsp.Client][]string{}}

type editorFile struct {
	b   *Binding
	uri lsp.URI
}

// shareEditor notes that b's editor holds b's file, until unshareEditor.
func shareEditor(b *Binding) {
	shared.Lock()
	defer shared.Unlock()
	shared.editors[b.ed] = editorFile{b, b.uri}
}

func unshareEditor(b *Binding) {
	shared.Lock()
	defer shared.Unlock()
	if shared.editors[b.ed].b == b { // not the editor's newer binding
		delete(shared.editors, b.ed)
	}
}

// shareServer notes that c runs for a workspace of folders, until it ends.
func shareServer(c *lsp.Client, folders []string) {
	shared.Lock()
	defer shared.Unlock()
	old, known := shared.servers[c]
	shared.servers[c] = append(old, folders...)
	if !known {
		go func() {
			<-c.Done()
			shared.Lock()
			defer shared.Unlock()
			delete(shared.servers, c)
		}()
	}
}

// heldFiles returns the files that bound editors hold, by fileKey.
func heldFiles() map[string]bool {
	shared.Lock()
	editors := slices.Collect(maps.Values(shared.editors))
	shared.Unlock()
	held := map[string]bool{}
	for _, e := range editors {
		held[fileKey(e.uri)] = true
	}
	return held
}

// tellServers tells own, and every other running server whose workspace
// has one of them, that the files were changed on disk: a server does not
// watch them itself and would go on with their old text.
func tellServers(own *lsp.Client, files []lsp.URI) {
	if len(files) == 0 {
		return
	}
	if own != nil {
		own.FilesChanged(files...) // an ended client has nothing to tell
	}
	shared.Lock()
	servers := maps.Clone(shared.servers)
	shared.Unlock()
	for c, folders := range servers {
		if c == own {
			continue
		}
		var theirs []lsp.URI
		for _, u := range files {
			p, err := localPath(u)
			if err != nil {
				continue
			}
			if len(folders) > 0 {
				if _, err := allowed(p, folders); err != nil {
					continue
				}
			}
			theirs = append(theirs, u)
		}
		c.FilesChanged(theirs...)
	}
}

// workspaceFolders returns the local folders of a server's workspace: the
// project root that Servers found, and what start put in its options.
func workspaceFolders(root string, opt *lsp.Options) []string {
	var folders []string
	if root != "" {
		folders = append(folders, root)
	}
	uris := []lsp.URI{opt.RootURI}
	for _, f := range opt.WorkspaceFolders {
		uris = append(uris, f.URI)
	}
	for _, u := range uris {
		if p, err := localPath(u); u != "" && err == nil {
			folders = append(folders, p)
		}
	}
	return folders
}
