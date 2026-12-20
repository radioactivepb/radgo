// Package fakeserver is a small language server for net/lsp's tests. It
// answers initialize with the capabilities it is given, records every
// message it receives, and answers other requests through handlers the
// test sets.
package fakeserver

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
)

// Msg is one message the server received.
type Msg struct {
	Method string
	Params json.RawMessage
}

// Handler answers one request. A nil result answers null.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Server is a fake language server.
type Server struct {
	Conn *jsonrpc.Conn
	// OnExit, if set, runs when exit arrives (the process mode exits).
	OnExit func()

	caps string
	mu   sync.Mutex
	cond *sync.Cond
	msgs []Msg
	h    map[string]Handler
	docs *docs
}

// New serves on rwc. caps is the capabilities object as JSON text.
func New(rwc io.ReadWriteCloser, caps string) *Server {
	s := &Server{caps: caps, h: map[string]Handler{}}
	s.cond = sync.NewCond(&s.mu)
	s.Conn = jsonrpc.New(rwc, &jsonrpc.Options{
		Handler:       jsonrpc.HandlerFunc(s.handle),
		MaxConcurrent: 1,
		CancelMethod:  "$/cancelRequest",
	})
	return s
}

// Handle sets the handler for method.
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	s.h[method] = h
	s.mu.Unlock()
}

func (s *Server) handle(ctx context.Context, req *jsonrpc.Request) (any, error) {
	s.mu.Lock()
	s.msgs = append(s.msgs, Msg{req.Method, append(json.RawMessage(nil), req.Params...)})
	s.cond.Broadcast()
	h := s.h[req.Method]
	s.mu.Unlock()
	if h != nil {
		return h(ctx, req.Params)
	}
	switch req.Method {
	case "initialize":
		return map[string]any{
			"capabilities": json.RawMessage(s.caps),
			"serverInfo":   map[string]string{"name": "fake", "version": "1"},
		}, nil
	case "shutdown":
		return nil, nil
	case "exit":
		if s.OnExit != nil {
			s.OnExit()
		}
		s.Conn.Close()
		return nil, nil
	}
	if req.IsNotification() {
		return nil, nil
	}
	return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "fake: " + req.Method}
}

// Messages returns the messages received so far.
func (s *Server) Messages() []Msg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Msg(nil), s.msgs...)
}

// Methods returns the methods received so far, in order.
func (s *Server) Methods() []string {
	var out []string
	for _, m := range s.Messages() {
		out = append(out, m.Method)
	}
	return out
}

// Wait waits until a message with method has arrived count times in all,
// and returns the last of them; ok is false after the timeout.
func (s *Server) Wait(method string, count int, timeout time.Duration) (m Msg, ok bool) {
	deadline := time.Now().Add(timeout)
	t := time.AfterFunc(timeout, func() {
		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	defer t.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		n := 0
		for _, x := range s.msgs {
			if x.Method == method {
				n++
				m = x
			}
		}
		if n >= count {
			return m, true
		}
		if !time.Now().Before(deadline) {
			return Msg{}, false
		}
		s.cond.Wait()
	}
}

// docs keeps the text of open documents as the server sees them.
type docs struct {
	mu   sync.Mutex
	text map[string][]uint16
	ver  map[string]int32
}

// TrackDocs makes the server keep the text of open documents from
// didOpen and didChange, applying changes as LSP says (UTF-16 positions,
// LF, CRLF and CR line ends). Read it with Text.
func (s *Server) TrackDocs() {
	d := &docs{text: map[string][]uint16{}, ver: map[string]int32{}}
	s.docs = d
	type item struct {
		URI     string `json:"uri"`
		Text    string `json:"text"`
		Version int32  `json:"version"`
	}
	s.Handle("textDocument/didOpen", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct{ TextDocument item }
		json.Unmarshal(p, &o)
		d.mu.Lock()
		d.text[o.TextDocument.URI] = utf16.Encode([]rune(o.TextDocument.Text))
		d.ver[o.TextDocument.URI] = o.TextDocument.Version
		d.mu.Unlock()
		return nil, nil
	})
	s.Handle("textDocument/didChange", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct {
			TextDocument   item
			ContentChanges []struct {
				Range *struct {
					Start, End struct{ Line, Character int }
				}
				Text string
			}
		}
		json.Unmarshal(p, &o)
		d.mu.Lock()
		defer d.mu.Unlock()
		u := o.TextDocument.URI
		t := d.text[u]
		for _, c := range o.ContentChanges {
			nt := utf16.Encode([]rune(c.Text))
			if c.Range == nil {
				t = nt
				continue
			}
			a := index(t, c.Range.Start.Line, c.Range.Start.Character)
			b := index(t, c.Range.End.Line, c.Range.End.Character)
			t = append(append(append([]uint16(nil), t[:a]...), nt...), t[b:]...)
		}
		d.text[u] = t
		d.ver[u] = o.TextDocument.Version
		return nil, nil
	})
}

// Text returns the server's copy of a document and its version.
func (s *Server) Text(uri string) (string, int32) {
	d := s.docs
	d.mu.Lock()
	defer d.mu.Unlock()
	return string(utf16.Decode(d.text[uri])), d.ver[uri]
}

// index finds a position in UTF-16 text.
func index(t []uint16, line, char int) int {
	i := 0
	for l := 0; l < line; l++ {
		for i < len(t) && t[i] != '\n' && t[i] != '\r' {
			i++
		}
		if i == len(t) {
			return len(t)
		}
		if t[i] == '\r' && i+1 < len(t) && t[i+1] == '\n' {
			i++
		}
		i++
	}
	end := i
	for end < len(t) && t[end] != '\n' && t[end] != '\r' {
		end++
	}
	return min(i+char, end)
}
