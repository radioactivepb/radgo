package lsp

import (
	"context"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
)

var (
	// ErrClosed is returned after Shutdown or Close, and by requests made
	// on a document after its Close.
	ErrClosed = errors.New("lsp: client closed")
	// ErrUnsupported is returned when the server lacks the capability a
	// request needs, for a URI that is not a file: URI, or for an edit that
	// creates, renames or deletes files. It wraps errors.ErrUnsupported (see
	// WorkspaceEdit for decoding one directly).
	ErrUnsupported = fmt.Errorf("lsp: %w", errors.ErrUnsupported)
	// ErrContentModified is returned when the server answered
	// ContentModified (-32801): the text changed while it worked.
	ErrContentModified = errors.New("lsp: content modified")
	// ErrCancelled is returned when a request was cancelled, by its ctx
	// or by the server (RequestCancelled, -32800, or ServerCancelled,
	// -32802).
	ErrCancelled = errors.New("lsp: request cancelled")
	// ErrTooLarge is returned when a message or an answer is over a
	// limit (Options.MaxMessageSize, Options.MaxItems). It wraps
	// jsonrpc.ErrTooLarge.
	ErrTooLarge = fmt.Errorf("lsp: %w", jsonrpc.ErrTooLarge)
)

// LSP error codes the client maps to its own errors.
const (
	codeRequestCancelled = -32800
	codeContentModified  = -32801
	codeServerCancelled  = -32802
)

// ExitError is the client's error when the server process ended on its
// own, before Shutdown or Close.
type ExitError struct {
	// Code is the exit code, or -1 when the process was ended by a
	// signal or the code is not known.
	Code int
	// Stderr is the kept tail of the server's standard error.
	Stderr []byte
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("lsp: server exited with code %d", e.Code)
}

// InitError is returned by Start and NewClient when the server refused
// initialize or answered it with something the client cannot use.
type InitError struct {
	// Err is the server's *jsonrpc.Error, or the decoding or I/O error.
	Err error
	// Retry is the server's initialize error data "retry" flag.
	Retry bool
}

func (e *InitError) Error() string { return "lsp: initialize: " + e.Err.Error() }

// Unwrap returns Err.
func (e *InitError) Unwrap() error { return e.Err }

// mapErr turns a jsonrpc error into the package's own errors where one
// fits, keeping the original in the chain.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var je *jsonrpc.Error
	switch {
	case errors.As(err, &je) && je.Code == codeContentModified:
		return fmt.Errorf("%w: %w", ErrContentModified, err)
	case errors.As(err, &je) && (je.Code == codeRequestCancelled || je.Code == codeServerCancelled),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrCancelled, err)
	case errors.Is(err, jsonrpc.ErrClosed):
		return fmt.Errorf("%w: %w", ErrClosed, err)
	case errors.Is(err, jsonrpc.ErrTooLarge):
		return fmt.Errorf("%w: %w", ErrTooLarge, err)
	}
	return err
}
