package lspedit

import (
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
)

// An edit that names no version of a document is for a text the server
// had, and the protocol does not say which. A map[*lsp.Document]int32
// says what is known of that for a request: it holds the documents that
// were open when the server was asked, each with the version the edit is
// for, or unknown (radgo issue #470).
const unknown = 0 // versions start at 1

// versions returns the documents open with c and their versions now, for
// a request made next: the server gets these texts before it.
func versions(c *lsp.Client) map[*lsp.Document]int32 {
	m := map[*lsp.Document]int32{}
	for _, d := range c.Documents() {
		m[d] = d.Version()
	}
	return m
}

// settle is for when the answer to the request has arrived: a document
// that changed since versions is marked unknown. Servers may read other
// documents than the request's own at any time before they answer
// (clangd does), so there is no telling whether the server saw the
// change.
func settle(asked map[*lsp.Document]int32) map[*lsp.Document]int32 {
	for d, v := range asked {
		if d.Version() != v {
			asked[d] = unknown
		}
	}
	return asked
}

// serverVersions returns the versions c's server has now, which is what
// an edit it sends on its own is for.
func serverVersions(c *lsp.Client) map[*lsp.Document]int32 {
	m := map[*lsp.Document]int32{}
	if c != nil {
		for _, d := range c.Documents() {
			m[d] = d.ServerVersion()
		}
	}
	return m
}

// commandGrace is how long a command still counts as running after its
// answer. A server need not wait for the answer to its edit before it
// answers the command (pylsp does not), and the answer can then overtake
// the edit on its way to askedBy.
const commandGrace = 500 * time.Millisecond

// commands are the server commands of a Workspace that run now, or were
// answered less than commandGrace ago. A server may send edits while it
// runs one (workspace/applyEdit), which are for the texts it had when the
// command reached it, or later ones.
type commands struct {
	mu      sync.Mutex
	running []*runningCommand
}

type runningCommand struct {
	c     *lsp.Client
	asked map[*lsp.Document]int32 // versions when it was run
}

func (cs *commands) add(c *lsp.Client) *runningCommand {
	x := &runningCommand{c, versions(c)}
	cs.mu.Lock()
	cs.running = append(cs.running, x)
	cs.mu.Unlock()
	return x
}

// answered forgets x after commandGrace.
func (cs *commands) answered(x *runningCommand) {
	time.AfterFunc(commandGrace, func() {
		cs.mu.Lock()
		cs.running = slices.DeleteFunc(cs.running, func(y *runningCommand) bool { return y == x })
		cs.mu.Unlock()
	})
}

// applied moves the commands' versions past an edit of the server's own
// that was just made to documents with the versions before, so that a
// further one, which is for the text with it, is taken. A version that
// was behind already stays.
func (cs *commands) applied(before map[*lsp.Document]int32) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, x := range cs.running {
		for d, v := range before {
			if x.asked[d] == v {
				x.asked[d] = d.Version()
			}
		}
	}
}

// askedBy is what is known of an edit that c's server sends on its own.
// While commands run, it may be for one of them: a document's version is
// known only if it was the same for each of them and still is. With none
// running the edit is for what the server has.
func (cs *commands) askedBy(c *lsp.Client) map[*lsp.Document]int32 {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	var all []map[*lsp.Document]int32
	for _, x := range cs.running {
		if x.c == c {
			all = append(all, x.asked)
		}
	}
	if len(all) == 0 {
		return serverVersions(c)
	}
	out := map[*lsp.Document]int32{}
	for _, a := range all {
		for d := range a {
			v := d.Version()
			for _, b := range all {
				if b[d] != v {
					v = unknown
				}
			}
			out[d] = v
		}
	}
	return out
}
