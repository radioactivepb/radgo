package quic

import (
	"context"
	"errors"
	"fmt"
)

// Transport error codes (RFC 9000 20.1).
const (
	NoError                 = 0x0
	InternalError           = 0x1
	ConnectionRefused       = 0x2
	FlowControlError        = 0x3
	StreamLimitError        = 0x4
	StreamStateError        = 0x5
	FinalSizeError          = 0x6
	FrameEncodingError      = 0x7
	TransportParameterError = 0x8
	ConnectionIDLimitError  = 0x9
	ProtocolViolation       = 0xa
	InvalidToken            = 0xb
	ApplicationErrorCode    = 0xc
	CryptoBufferExceeded    = 0xd
	KeyUpdateError          = 0xe
	AEADLimitReached        = 0xf
	NoViablePath            = 0x10
	CryptoErrorBase         = 0x100
)

// TransportError is a connection error carrying a transport error code.
type TransportError struct {
	Code   uint64
	Reason string
	Remote bool
	Err    error // underlying cause for locally detected TLS errors
}

// Unwrap returns the underlying TLS error, if any.
func (e *TransportError) Unwrap() error { return e.Err }

// Error returns the error message.
func (e *TransportError) Error() string {
	who := "local"
	if e.Remote {
		who = "peer"
	}
	name := fmt.Sprintf("0x%x", e.Code)
	if e.Code >= CryptoErrorBase && e.Code < CryptoErrorBase+256 {
		name = fmt.Sprintf("CRYPTO_ERROR (TLS alert %d)", e.Code-CryptoErrorBase)
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Reason != "" {
		return fmt.Sprintf("quic: %s transport error %s: %s", who, name, e.Reason)
	}
	return fmt.Sprintf("quic: %s transport error %s", who, name)
}

// ApplicationError is a connection closed by the application protocol.
type ApplicationError struct {
	Code   uint64
	Reason string
	Remote bool
}

// Error returns the error message.
func (e *ApplicationError) Error() string {
	who := "local"
	if e.Remote {
		who = "peer"
	}
	if e.Reason != "" {
		return fmt.Sprintf("quic: %s application error 0x%x: %s", who, e.Code, e.Reason)
	}
	return fmt.Sprintf("quic: %s application error 0x%x", who, e.Code)
}

// StreamError reports that a stream was reset or stopped by the peer.
type StreamError struct {
	StreamID uint64
	Code     uint64
	Remote   bool
}

// Error returns the error message.
func (e *StreamError) Error() string {
	if e.Remote {
		return fmt.Sprintf("quic: stream %d reset by peer with error 0x%x", e.StreamID, e.Code)
	}
	return fmt.Sprintf("quic: stream %d canceled with error 0x%x", e.StreamID, e.Code)
}

// ErrIdleTimeout means the connection was idle for longer than the idle timeout.
var ErrIdleTimeout = errors.New("quic: idle timeout")

// ErrHandshakeTimeout means the handshake did not complete in time. Dial
// returns it itself when ctx's deadline passes first, so err ==
// ErrHandshakeTimeout holds; errors.Is(err, context.DeadlineExceeded)
// also holds for it.
var ErrHandshakeTimeout error = handshakeTimeout{}

type handshakeTimeout struct{}

func (handshakeTimeout) Error() string { return "quic: handshake timeout" }

// Is makes ErrHandshakeTimeout match context.DeadlineExceeded too.
func (handshakeTimeout) Is(target error) bool { return target == context.DeadlineExceeded }

// errNilTLSConfig is returned by Dial when its tlsConf argument is nil.
// Dial closes pc before returning it, as on every other error. It is
// unexported because a nil argument is a programming error, not a
// condition callers branch on.
var errNilTLSConfig = errors.New("quic: Dial with a nil tls.Config")

// ErrVersionNegotiation means the server does not support QUIC version 1.
var ErrVersionNegotiation = errors.New("quic: server does not support QUIC version 1")

// ErrStatelessReset means the peer reset the connection statelessly.
var ErrStatelessReset = errors.New("quic: connection reset by peer (stateless reset)")
