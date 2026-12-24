package lspedit

import (
	"maps"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/net/lsp"
)

// shared is what the whole program has open: the files that bound editors
// hold and the language servers that run. An edit from one server must not
// write under another's editor, and every server whose workspace has a
// changed file must hear of it (radgo issue #299). The mutex is for
// programs whose windows do not share a UI goroutine.
var shared = struct {
	sync.Mutex
	editors map[*Binding]lsp.URI
	// servers holds the folders of each server's workspace, none where
	// they are not known. Ended clients are dropped on the next use.
	servers map[*lsp.Client][]string
}{editors: map[*Binding]lsp.URI{}, servers: map[*lsp.Client][]string{}}

// shareEditor notes that b's editor holds its file, until unshareEditor.
func shareEditor(b *Binding) {
	shared.Lock()
	defer shared.Unlock()
	shared.editors[b] = b.uri
}

func unshareEditor(b *Binding) {
	shared.Lock()
	defer shared.Unlock()
	delete(shared.editors, b)
}

// shareServer notes that c runs for a workspace of folders.
func shareServer(c *lsp.Client, folders []string) {
	shared.Lock()
	defer shared.Unlock()
	dropEnded()
	shared.servers[c] = append(shared.servers[c], folders...)
}

// dropEnded forgets the servers that have ended. shared is locked.
func dropEnded() {
	maps.DeleteFunc(shared.servers, func(c *lsp.Client, _ []string) bool {
		select {
		case <-c.Done():
			return true
		default:
			return false
		}
	})
}

// editorFiles returns how many bound editors hold each file, by fileKey.
func editorFiles() map[string]int {
	shared.Lock()
	uris := slices.Collect(maps.Values(shared.editors))
	shared.Unlock()
	n := map[string]int{}
	for _, u := range uris {
		n[fileKey(u)]++
	}
	return n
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
	dropEnded()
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
