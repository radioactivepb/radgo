// Package x11 is a small client for the X Window System protocol (X11
// core plus the BIG-REQUESTS, MIT-SHM, XKEYBOARD and XInput 2
// extensions, as far as package window needs them), written from the
// protocol specifications in pure Go: no Xlib, no xcb, no cgo.
//
// A Conn is used from one goroutine. Only Wake may be called from any
// goroutine. A reader goroutine owned by the Conn reads the socket and
// hands packets over a channel; replies are matched to requests by
// sequence number, and events and errors are queued until the owner asks
// for them.
//
// The client always sends little-endian requests ('l'); the server swaps
// when it is big-endian.
package x11
