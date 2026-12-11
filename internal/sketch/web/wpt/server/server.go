// Package server gives tests a web-platform-tests server: the real
// wptserve when one is running, or (milestone W4) a hermetic Go stand-in
// for it. It is for tests only: do not import it from production code.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// WPT tests that make network requests (fetch, CSP, mixed content,
// incremental image loading) expect wptserve: fixed host names such as
// web-platform.test and www1.not-web-platform.test, two ports per
// scheme, a test CA, static files with per-file headers, and Python
// handlers. A Target hides which server is behind it. It maps every WPT
// host to the server through a DialContext (no DNS or /etc/hosts edits,
// and nothing reaches the real network), builds URLs, and hands out the
// CA. A Target satisfies wpt.Network, so it can be passed straight to a
// wpt.Renderer or wpt.Engine.
//
// Use it when a WPT test needs HTTP. Do not use it for tests that read
// WPT data files only (use wpt.Suite) or for your own HTTP unit tests
// (use net/http/httptest).
//
// # Quick start
//
//  1. Vendor the tests and their handlers' resources with
//     web/wpt/cmd/wptimport (see package wpt).
//  2. In the test: tgt := server.Connect(t, suite.FS). The server is
//     closed when the test ends.
//  3. Give the client under test tgt.DialContext as its dialer and
//     tgt.RootCAs() as its CA pool; request
//     tgt.URL("https", "www1.web-platform.test", 0, "/fetch/...").
//  4. To check against the real server: run "./wpt serve" in a WPT
//     checkout at the pinned commit and set RADLIB_WPTSERVE=127.0.0.1
//     and RADLIB_WPTSERVE_CA=<wpt>/tools/certs/cacert.pem.
//
// Only Target and Connect are part of this sketch. The shim's own API
// (Start, Config, Go handlers at the WPT .py paths, the stash, pipes and
// substitutions) is described in ../DESIGN.md and comes with W4.
//
// # Status
//
// Experimental: an API sketch. Connect panics with "unimplemented".
package server

import (
	"context"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"testing"
)

const unimplemented = "unimplemented"

// ExternalEnv names a running real wptserve: RADLIB_WPTSERVE=127.0.0.1
// means one started with "./wpt serve" in a WPT checkout at the pinned
// commit, listening on its default ports on that address. Connect uses it
// instead of the shim when it is set.
const ExternalEnv = "RADLIB_WPTSERVE"

// ExternalCAEnv is the PEM file of the CA the real wptserve uses,
// normally <wpt>/tools/certs/cacert.pem. Required with ExternalEnv;
// without it Connect fails the test rather than skip verification.
const ExternalCAEnv = "RADLIB_WPTSERVE_CA"

// ErrUnknownHost is returned by DialContext for a host that is not one of
// the Target's hosts. Nothing ever reaches the real network.
var ErrUnknownHost = errors.New("server: host is not a WPT test host")

// Port names, as in wptserve's config. Each has two ports, index 0 and 1,
// as {{ports[http][1]}} expects. ws and wss have their own ports, as in
// wptserve (8888 and 8889 by default on the real server); the shim opens
// them only once it has a WebSocket handler, and until then Port returns
// 0 for them.
const (
	PortHTTP  = "http"
	PortHTTPS = "https"
	PortWS    = "ws"
	PortWSS   = "wss"
)

// DefaultHosts are the host names a Target answers for: WPT's two
// domains (web-platform.test and the cross-site alternate
// not-web-platform.test), each with the subdomains www, www1, www2,
// xn--n8j6ds53lwwkrqhv28a (天気の良い日) and xn--lve-6lad (élève), plus
// the plain loopback names, which are distinct origins to the code under
// test. Treat it as a constant.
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
	"xn--n8j6ds53lwwkrqhv28a.not-web-platform.test",
	"xn--lve-6lad.not-web-platform.test",
	"127.0.0.1",
	"localhost",
}

// NonexistentHosts are WPT's "not_subdomains": names tests expect not to
// resolve. DialContext fails for them with a *net.DNSError whose
// IsNotFound is true, rather than ErrUnknownHost. Treat it as a constant.
var NonexistentHosts = []string{
	"nonexistent.web-platform.test",
	"nonexistent.not-web-platform.test",
}

// Target is a WPT server as seen by a test: the shim or a real wptserve.
// Its methods are safe for concurrent use. A Target from Connect is valid
// until the test that created it ends; after that DialContext fails.
type Target interface {
	// DialContext connects to host:port as if DNS mapped every host in
	// Hosts to the server. Use it as the dialer of the client under test.
	// It returns ErrUnknownHost for other hosts, so a test cannot leak
	// requests to the network.
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	// URL builds an absolute URL: scheme "http", "https", "ws" or "wss",
	// a host from Hosts, port index 0 or 1, and a path starting with "/".
	// It panics on a scheme, host or index the Target lacks.
	URL(scheme, host string, port int, path string) string
	// Port returns the port number for a port name and index, or 0 when
	// the Target does not serve it.
	Port(name string, index int) int
	// Hosts returns the host names DialContext accepts.
	Hosts() []string
	// RootCAs returns a pool holding the CA that signed the https
	// certificate, for the client under test.
	RootCAs() *x509.CertPool
}

// Connect returns the Target for a test: the real wptserve named by
// ExternalEnv when set, else the shim started on root and closed by
// t.Cleanup. Until the shim lands (W4) it calls t.Skip when ExternalEnv
// is unset. It calls t.Fatal if ExternalEnv is set without a readable
// ExternalCAEnv, or if the shim cannot start.
func Connect(t testing.TB, root fs.FS) Target {
	panic(unimplemented)
}
