package lspedit

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
)

// Symbol is a symbol of a binding's file, such as a type or a function
// (Binding.Symbols).
//
// Experimental: new in 0.6.
type Symbol struct {
	Name string
	// Detail says more, such as a signature. It may be empty.
	Detail     string
	Kind       lsp.SymbolKind
	Deprecated bool
	// Container names the symbols around this one, such as "point" for
	// a field of it, outermost first with dots between; empty at the top.
	// A very long one is cut.
	Container string
	// Depth is how many symbols are around this one.
	Depth int
	// Start and End are byte offsets of the symbol's name in the text as
	// it was when the list was made. Binding.GoToSymbol follows the edits
	// made since.
	Start, End int

	doc     *lsp.Document
	version int32
}

// maxContainer bounds Symbol.Container, which would grow with each level
// of a tree of long names.
const maxContainer = 1000

// Symbols asks the server for the symbols of the file and calls done with
// them on the UI goroutine, in the server's order with those inside a
// symbol after it (a tree, flattened). The error matches lsp.ErrUnsupported
// when the server cannot list symbols, and lsp.ErrClosed while it is not
// running. done is not called when the binding is detached, or its server
// stops, before the answer.
//
// Experimental: new in 0.6.
func (b *Binding) Symbols(done func([]Symbol, error)) {
	b.symbols(done)
}

// symbols is Symbols, and returns what cancels the request.
func (b *Binding) symbols(done func([]Symbol, error)) (cancel func()) {
	if b.closed {
		return func() {}
	}
	doc := b.doc
	if doc == nil {
		b.r.Post(func() {
			if !b.closed {
				done(nil, lsp.ErrClosed)
			}
		})
		return func() {}
	}
	p := doc.Symbols()
	wait(b, p, func(list []lsp.DocumentSymbol, err error) {
		if err != nil {
			done(nil, err)
			return
		}
		v := doc.Version()
		var out []Symbol
		var add func(list []lsp.DocumentSymbol, container string, depth int)
		add = func(list []lsp.DocumentSymbol, container string, depth int) {
			for i := range list {
				s := &list[i]
				start, end, ok := b.span(p.Version(), s.SelectionSpan)
				if !ok {
					continue
				}
				in := container
				if in == "" {
					in = s.ContainerName // a server with a flat list
				}
				out = append(out, Symbol{Name: s.Name, Detail: s.Detail, Kind: s.Kind, Deprecated: s.Deprecated,
					Container: in, Depth: depth, Start: start, End: end, doc: doc, version: v})
				if len(s.Children) == 0 {
					continue
				}
				name := cutText(s.Name, maxContainer)
				if container != "" {
					name = cutText(container+"."+name, maxContainer)
				}
				add(s.Children, name, depth+1)
			}
		}
		add(list, "", 0)
		done(out, nil)
	})
	return p.Cancel
}

// GoToSymbol selects the name of s, a symbol that Symbols gave, and gives
// the editor the keyboard. It reports false, and does nothing, when the
// symbol can no longer be placed: the binding is detached, its server has
// started again, or too much has been edited since.
//
// Experimental: new in 0.6.
func (b *Binding) GoToSymbol(s Symbol) bool {
	if b.closed || b.doc == nil || s.doc != b.doc {
		return false
	}
	start, ok1 := b.doc.MapOffset(s.version, s.Start, buffer.After)
	end, ok2 := b.doc.MapOffset(s.version, s.End, buffer.Before)
	if !ok1 || !ok2 {
		return false
	}
	b.ed.Select(max(start, end), start)
	b.ed.Focus()
	return true
}

// showSymbols is the Go to Symbol action: a list to search the file's
// symbols in. Using it again before the answer replaces the first ask, and
// an answer that comes after the user has typed or moved on shows nothing,
// as the list would take the keys.
func (b *Binding) showSymbols() {
	b.symSeq++
	seq, asked, stayed := b.symSeq, b.doc.Version(), b.stayed()
	replace(&b.symCancel, b.symbols(func(syms []Symbol, err error) {
		if seq != b.symSeq {
			return
		}
		b.symCancel = nil
		switch {
		case b.doc.Version() != asked || !stayed():
			return
		case err != nil:
			b.toast("Go to Symbol: " + errText(err))
			return
		case len(syms) == 0:
			b.toast("No symbols found.")
			return
		}
		snap := b.ed.Buffer().Snapshot()
		cmds := make([]widget.Command, len(syms))
		for i, s := range syms {
			title := s.Name
			if s.Container != "" {
				title = s.Container + "." + title
			}
			cmds[i] = widget.Command{
				Title:    cutText(title, 200),
				Shortcut: fmt.Sprintf("line %d", snap.LineOf(s.Start)+1),
				Run:      func() { b.GoToSymbol(s) },
			}
		}
		p := widget.NewCommandPalette(cmds)
		p.Placeholder = "Go to symbol"
		if b.symPalette != nil {
			b.symPalette.Close()
		}
		b.symPalette = p
		p.OnClose = func() { b.symPalette = nil }
		b.ui().ShowCommandPalette(p)
	}))
}
