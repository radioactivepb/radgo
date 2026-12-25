// Package jsonrpc implements JSON-RPC 2.0 (https://www.jsonrpc.org/specification)
// over any byte stream: a pipe to a child process, a Unix socket, a TCP
// connection or a net.Conn from a plugin host.
//
// A Conn is symmetric: both ends may send requests and notifications and
// both may answer them, as the Language Server Protocol needs (the server
// asks the editor for configuration while it answers a completion
// request). Messages are framed in one of two ways:
//
//   - HeaderFraming (the default): each message is preceded by a
//     Content-Length header block, as in the Language Server Protocol.
//   - LineFraming: one message per line, as most local daemons and
//     plugin hosts use.
//
// Conn supports calls (Call), calls answered later (Start, which returns
// once the request is written), notifications (Notify), batches in both
// directions (Batch, and incoming batch arrays), cancellation through
// ctx, and optionally a cancel notification such as LSP's
// "$/cancelRequest" (Options.CancelMethod).
//
// A minimal client and server over a pipe to a child process:
//
//	conn := jsonrpc.New(stdio, &jsonrpc.Options{
//		Handler: jsonrpc.HandlerFunc(func(ctx context.Context, req *jsonrpc.Request) (any, error) {
//			switch req.Method {
//			case "ping":
//				return "pong", nil
//			}
//			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "no such method"}
//		}),
//	})
//	defer conn.Close()
//	var sum int
//	err := conn.Call(ctx, "add", []int{1, 2}, &sum)
//
// # Limits
//
// Input from the peer is untrusted. A message larger than
// Options.MaxMessageSize (DefaultMaxMessageSize) ends the connection with
// an error wrapping ErrTooLarge, before the message is read into memory.
// A batch longer than Options.MaxBatch is answered with an Invalid
// Request error. At most Options.MaxConcurrent handlers run at once;
// further requests wait in arrival order in a queue bounded by
// Options.MaxQueuedBytes, and when the queue is full the connection
// stops reading until a handler finishes (back pressure). JSON nesting
// depth is bounded by encoding/json.
//
// # Goroutines
//
// New starts one goroutine that reads from the stream, and handlers run
// on goroutines of their own. All of them stop when the connection ends
// (Close, a read or write error, or the peer closing the stream); Done
// is closed once they have.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tested over in-memory pipes (with
// -race), against hand-written messages from the JSON-RPC 2.0
// specification's examples and by fuzzing the reader. CI's net/lsp tests
// run it against gopls and clangd.
package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Default limits, used when the matching Options field is zero.
const (
	// DefaultMaxMessageSize is the largest message read, in bytes
	// (16 MiB): large enough for an LSP didOpen of a big file.
	DefaultMaxMessageSize = 16 << 20
	// DefaultMaxBatch is the most elements an incoming batch may have.
	DefaultMaxBatch = 1000
	// DefaultMaxConcurrent is the most handlers that run at once.
	DefaultMaxConcurrent = 16
	// DefaultMaxQueuedBytes bounds the total size, in bytes, of requests
	// waiting for a handler (64 MiB).
	DefaultMaxQueuedBytes = 64 << 20
)

// Error codes defined by the JSON-RPC 2.0 specification. Codes from
// -32000 to -32099 are reserved for implementation-defined server
// errors.
const (
	CodeParseError     = -32700 // invalid JSON
	CodeInvalidRequest = -32600 // not a valid request object
	CodeMethodNotFound = -32601 // the method does not exist
	CodeInvalidParams  = -32602 // invalid method parameters
	CodeInternalError  = -32603 // internal error; also used for handler errors that are not *Error
)

// Sentinel errors.
var (
	// ErrClosed is returned by calls on a connection that has ended.
	// When the connection ended because of an error (not Close), the
	// returned error wraps that cause as well.
	ErrClosed = errors.New("jsonrpc: connection closed")
	// ErrTooLarge is the cause when an incoming message is larger than
	// Options.MaxMessageSize, or its header block is too long.
	ErrTooLarge = errors.New("jsonrpc: message too large")
)

// Framing selects how messages are delimited on the stream.
type Framing int

const (
	// HeaderFraming precedes each message with a header block ending in
	// an empty line, holding at least "Content-Length: <bytes>", as in
	// the Language Server Protocol. Other header fields (Content-Type)
	// are ignored when read and not written.
	HeaderFraming Framing = iota
	// LineFraming writes each message as one line of JSON ending in
	// "\n". Reading accepts "\r\n" too and skips empty lines.
	LineFraming
)

// Error is a JSON-RPC error object. A handler returns one to send a
// specific code to the peer; Call and Batch return one when the peer
// answered with an error.
type Error struct {
	// Code is the error code: one of the Code constants, or an
	// application-defined code.
	Code int64 `json:"code"`
	// Message is a short description.
	Message string `json:"message"`
	// Data is optional extra information, as raw JSON; nil means none.
	Data json.RawMessage `json:"data,omitempty"`
}

// Error returns "jsonrpc: <message> (code <code>)".
func (e *Error) Error() string {
	return fmt.Sprintf("jsonrpc: %s (code %d)", e.Message, e.Code)
}

// Request is an incoming request or notification, passed to a Handler.
type Request struct {
	// Method is the method name.
	Method string
	// Params is the raw "params" member: a JSON array or object, or nil
	// when the request had none or sent "params": null. The handler may
	// keep it.
	Params json.RawMessage
	// ID is the raw request ID (a JSON string, number or null), or nil
	// for a notification.
	ID json.RawMessage

	conn *Conn
}

// IsNotification reports whether the request is a notification, which
// gets no response.
func (r *Request) IsNotification() bool { return r.ID == nil }

// Conn returns the connection the request arrived on, so a handler can
// send requests of its own to the peer.
func (r *Request) Conn() *Conn { return r.conn }

// Handler answers incoming requests and notifications.
//
// Handle returns the result, which is encoded with encoding/json (nil is
// sent as null), or an error. An *Error (found with errors.As) is sent as
// it is; any other error is sent as CodeInternalError with the error's
// text as the message. For a notification the return values are ignored.
//
// Handle runs on a goroutine of its own and may call the peer through
// req.Conn(). ctx is cancelled when the connection ends, or when the peer
// cancels the request through Options.CancelMethod.
type Handler interface {
	// Handle answers req, a request or a notification.
	Handle(ctx context.Context, req *Request) (result any, err error)
}

// HandlerFunc adapts a function to a Handler.
type HandlerFunc func(ctx context.Context, req *Request) (any, error)

// Handle calls f(ctx, req).
func (f HandlerFunc) Handle(ctx context.Context, req *Request) (any, error) { return f(ctx, req) }

// Options configures a Conn. The zero value (or nil) gives header framing,
// no handler and the default limits.
//
// A limit (a Max field) of zero means its default, a negative one no
// limit, for a trusted peer only.
type Options struct {
	// Framing selects how messages are delimited. Zero means
	// HeaderFraming.
	Framing Framing

	// Handler answers incoming requests. Nil means every request is
	// answered with CodeMethodNotFound and notifications are ignored.
	Handler Handler

	// MaxMessageSize is the largest incoming message, in bytes. A larger
	// one ends the connection with an error wrapping ErrTooLarge. Zero
	// means DefaultMaxMessageSize. Outgoing messages are not limited.
	MaxMessageSize int

	// MaxBatch is the most elements an incoming batch may have; a longer
	// batch is answered with one CodeInvalidRequest error. Zero means
	// DefaultMaxBatch.
	MaxBatch int

	// MaxConcurrent is the most handlers that run at once. Handlers
	// start in arrival order, so 1 handles requests strictly one after
	// another (what an LSP server usually needs for text
	// synchronization). The requests of one incoming batch run one
	// after another on one goroutine. Zero means DefaultMaxConcurrent.
	MaxConcurrent int

	// MaxQueuedBytes bounds the total size, in bytes, of incoming
	// requests waiting for a handler: their JSON text and 512 bytes for
	// each, about what it takes in memory beside that. When it is reached the connection
	// stops reading (and so also stops receiving responses) until a
	// handler finishes; one request is always admitted. Zero means
	// DefaultMaxQueuedBytes. While reading is stopped, a handler that
	// calls the peer waits for a response that cannot be read: if every
	// running handler does so, the connection stays stuck until Close
	// (or those calls' contexts end), so handlers that call the peer
	// should use a context with a deadline.
	MaxQueuedBytes int

	// CancelMethod, when not empty, names a notification with params
	// {"id": <request id>} that cancels a request, as LSP's
	// "$/cancelRequest". Call and Batch send it when their ctx is done
	// before the response arrives, and an incoming one cancels the ctx
	// of the matching handler instead of reaching the Handler. If the
	// peer reuses the ID of a request still running, the cancel reaches
	// the first of them. IDs are compared as their JSON text. Empty
	// means requests are not cancelled across the connection.
	CancelMethod string
}

// BatchCall is one request or notification of an outgoing batch.
type BatchCall struct {
	// Method is the method name.
	Method string
	// Params is encoded with encoding/json; it must encode to a JSON
	// array or object. Nil means no params.
	Params any
	// Notify sends the element as a notification, which gets no
	// response.
	Notify bool
	// Result, when not nil, receives the decoded result.
	Result any
	// Err is set by Batch: the peer's *Error, an error decoding the
	// result, or ErrClosed-style errors when no response arrived.
	Err error
}
