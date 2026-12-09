// Package server is a hermetic Go stand-in for wptserve, the
// web-platform-tests HTTP server, plus a way to use the real wptserve
// when one is running. Tests reach either through a Target: a
// DialContext that sends every WPT host name to the loopback listeners,
// URLs built from the host and port names WPT uses, and the CA that
// signed the TLS certificate.
//
// The shim serves files from a vendored subset (see package wpt) with
// the parts of wptserve that tests without Python rely on: ".headers"
// sidecar files, ".sub." substitution of {{host}}, {{domains[...]}} and
// {{ports[...][...]}}, the pipes header, status, sub, trickle and slice,
// and Go handlers registered at the paths of WPT's Python handlers
// ("/fetch/api/resources/inspect-headers.py"). It is not a general
// wptserve: unknown .py paths return 501 so a missing handler is loud.
//
// # Status
//
// Experimental: an API sketch. Functions panic with "unimplemented".
package server

import (
	"context"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"testing"
)

const unimplemented = "unimplemented"

// ExternalEnv names a running real wptserve: RADLIB_WPTSERVE=127.0.0.1
// means one started with "./wpt serve" in a WPT checkout at the pinned
// commit, listening on its default ports on that address. Tests that use
// Connect run against it instead of the shim when it is set.
const ExternalEnv = "RADLIB_WPTSERVE"

// ExternalCAEnv is the PEM file of the CA the real wptserve uses,
// normally <wpt>/tools/certs/cacert.pem. Required with ExternalEnv for
// https; without it Connect fails the test rather than skip verification.
const ExternalCAEnv = "RADLIB_WPTSERVE_CA"

var (
	// ErrUnknownHost is returned by DialContext for a host that is not
	// one of the Target's hosts. Nothing ever reaches the real network.
	ErrUnknownHost = errors.New("server: host is not a WPT test host")

	// ErrClosed is returned by DialContext after Close.
	ErrClosed = errors.New("server: closed")
)

// Port names, as in wptserve's config ("http", "https", ...). Each has
// two ports: index 0 and 1, as {{ports[http][1]}} expects.
const (
	PortHTTP  = "http"
	PortHTTPS = "https"
	PortWS    = "ws"
	PortWSS   = "wss"
)

// DefaultHosts are the host names a Target answers for: WPT's default
// domain, its subdomains, the alternate (cross-site) domain, and the
// plain loopback names. "127.0.0.1" and "localhost" are distinct origins
// to the fetch code under test, so same-site, cross-origin and cross-site
// cases need no DNS.
var DefaultHosts = []string{
	"web-platform.test",
	"www.web-platform.test",
	"www1.web-platform.test",
	"www2.web-platform.test",
	"xn--n8j6ds53lwwkrqhv28a.web-platform.test",
	"xn--lve-6lad.web-platform.test",
	"not-web-platform.test",
	"www.not-web-platform.test",
	"www1.not-web-platform.test",
	"www2.not-web-platform.test",
	"127.0.0.1",
	"localhost",
}

// Target is a WPT server as seen by a test: the shim or a real wptserve.
type Target interface {
	// DialContext connects to host:port as if DNS mapped every test host
	// to the server. Use it as the dialer of the client under test.
	// It returns ErrUnknownHost for other hosts, so a test cannot leak
	// requests to the network.
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	// URL builds an absolute URL: scheme "http" or "https" (also "ws",
	// "wss"), a host from Hosts, port index 0 or 1, and a path starting
	// with "/". It panics on a scheme, host or index the Target lacks.
	URL(scheme, host string, port int, path string) string
	// Port returns the port number for a port name and index.
	Port(name string, index int) int
	// Hosts returns the host names DialContext accepts.
	Hosts() []string
	// RootCAs returns a pool holding the CA that signed the https
	// certificate, for the client under test.
	RootCAs() *x509.CertPool
}

// Handler is a Go replacement for one of WPT's Python handlers. It
// receives the request as wptserve would and may use the Stash.
type Handler func(w http.ResponseWriter, r *http.Request, st *Stash)

// Config configures Start. The zero Config is not valid: Root is
// required.
type Config struct {
	// Root is the vendored subset root that files are served from.
	Root fs.FS
	// Hosts defaults to DefaultHosts when nil.
	Hosts []string
	// Handlers adds or replaces handlers by WPT path, on top of
	// DefaultHandlers.
	Handlers map[string]Handler
	// MaxBodyBytes bounds request bodies the handlers read; default 16 MiB.
	MaxBodyBytes int64
	// MaxStashEntries bounds the stash; default 10,000. Put fails over it.
	MaxStashEntries int
}

// Server is the running shim. It implements Target.
type Server struct {
	cfg Config
}

// Start starts the shim: two HTTP and two HTTPS listeners on 127.0.0.1
// with ephemeral ports (and WS/WSS on the same listeners), and a fresh
// in-memory ECDSA P-256 CA whose leaf certificate covers every host. It
// returns an error if Root is nil or a listener cannot be opened.
func Start(cfg Config) (*Server, error) {
	panic(unimplemented)
}

// Close stops the listeners and waits for handlers to return. Later
// DialContext calls return ErrClosed.
func (s *Server) Close() error { panic(unimplemented) }

// DialContext implements Target.
func (s *Server) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	panic(unimplemented)
}

// URL implements Target.
func (s *Server) URL(scheme, host string, port int, path string) string {
	panic(unimplemented)
}

// Port implements Target.
func (s *Server) Port(name string, index int) int { panic(unimplemented) }

// Hosts implements Target.
func (s *Server) Hosts() []string { panic(unimplemented) }

// RootCAs implements Target.
func (s *Server) RootCAs() *x509.CertPool { panic(unimplemented) }

// Stash returns the server's stash, so a test can inspect what a handler
// stored.
func (s *Server) Stash() *Stash { panic(unimplemented) }

// Connect returns the Target for a test: the real wptserve named by
// ExternalEnv when set, else a shim started on root and closed by
// t.Cleanup. It calls t.Fatal if the shim cannot start, or if ExternalEnv
// is set without a readable ExternalCAEnv.
func Connect(t testing.TB, root fs.FS) Target {
	panic(unimplemented)
}

// DefaultHandlers returns the built-in Go handlers keyed by WPT path. The
// first set is what web/fetch's conformance plan needs:
//
//	/fetch/api/resources/inspect-headers.py  echoes chosen request headers as x-request-* response headers
//	/fetch/api/resources/redirect.py         redirect_status, location, count and CORS options
//	/fetch/api/resources/preflight.py        CORS preflight checks with stash-recorded results
//	/fetch/api/resources/stash-put.py        stores a value under a key
//	/fetch/api/resources/stash-take.py       takes it once
//	/common/redirect.py                      the shared redirect handler
//
// More are added as consumers need them (web/csp report collectors,
// image trickling). The map is a fresh copy on each call.
func DefaultHandlers() map[string]Handler {
	panic(unimplemented)
}

// Stash is wptserve's stash: values shared across hosts and requests,
// keyed by (path, key), each taken at most once. It is safe for
// concurrent use. The zero Stash is empty and ready to use.
type Stash struct{}

// Put stores value under (path, key). It returns an error if the key is
// already present (wptserve raises) or the stash is full.
func (s *Stash) Put(path, key string, value []byte) error { panic(unimplemented) }

// Take removes and returns the value under (path, key), or nil and false.
func (s *Stash) Take(path, key string) ([]byte, bool) { panic(unimplemented) }
