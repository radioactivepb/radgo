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
