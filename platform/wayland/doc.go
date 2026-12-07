// Package wayland is a Wayland client that speaks the wire protocol directly
// over a Unix socket, using only the Go standard library.
//
// The package is split in two layers. The wire layer (Conn, Encoder, Decoder,
// Proxy) moves messages and file descriptors. The protocol layer (Display,
// Registry, Compositor, Surface and friends) gives typed requests and events
// for the core protocol and xdg-shell.
package wayland
