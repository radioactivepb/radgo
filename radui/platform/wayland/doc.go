// Package wayland is a Wayland client that speaks the wire protocol directly
// over a Unix socket, using only the Go standard library.
//
// The package is split in two layers. The wire layer (Conn, Encoder, Decoder,
// Proxy) moves messages and file descriptors. The protocol layer (Display,
// Registry, Compositor, Surface and friends) gives typed requests and events
// for the core protocol and xdg-shell, and for the extensions radui uses
// (see the type list for which).
//
// # When to use it
//
// Apps should not import this package: package window opens windows, takes
// input and draws through it, and package widget builds on window. Use it
// when working on the Linux backend of window, or for a small Wayland tool
// of your own (a clipboard helper, a compositor probe) that needs only a few
// protocol objects. It is a client only, written by hand for the protocols
// radui needs; it is not a general binding generator and has no bindings for
// protocols that are not listed. It needs Unix sockets and file descriptor
// passing.
//
// # Quick start
//
// Connect, ask for the registry, wait for the compositor to announce its
// globals, and look one up (Example has the same code):
//
//	d, err := wayland.Dial() // $WAYLAND_DISPLAY in $XDG_RUNTIME_DIR
//	if err != nil {
//		return err // no compositor
//	}
//	defer d.Conn().Close()
//	reg, err := d.GetRegistry()
//	if err != nil {
//		return err
//	}
//	if err := d.Conn().Roundtrip(); err != nil { // wait for the globals
//		return err
//	}
//	if g, ok := reg.Find("wl_compositor"); ok {
//		fmt.Println("compositor version", g.Version)
//	}
//
// # Model
//
// Every protocol object is a struct that embeds a Proxy, which holds its id.
// A request is a method that writes one message to the socket; an event is a
// field of the form OnXxx, a func the application sets, which runs while
// Conn.Dispatch (or DispatchTimeout or Roundtrip) reads the socket. Handlers
// run on the goroutine that called Dispatch. Sizes and positions are in
// the units the Wayland protocol gives for each request (surface-local
// units, or buffer pixels where the request says so), and Fixed is 24.8
// fixed point (FixedFrom, Fixed.Float).
//
// # Other protocols
//
// A protocol this package has no bindings for can be bound with the wire
// layer: a struct that embeds Proxy and has a Dispatch method, bound with
// Registry.Bind. Requests are Proxy.Send with the protocol's opcode and an
// Encoder for the arguments (Encoder.NullString for a null string);
// events are decoded with the Decoder passed to Dispatch. Register an
// object a request creates with Proxy.NewChild, so it gets its parent's
// version, and send a destructor request with Proxy.SendDestructor, so
// events that cross it on the wire are dropped. ExampleProxy_SendDestructor
// shows a whole binding.
//
// # Errors and concurrency
//
// A request returns an error only when it could not be written (a closed or
// broken socket, or a request over the 4096 bytes a compositor takes); the compositor's complaints about
// a request arrive later, from Dispatch, as a *ProtocolError, which is
// fatal. After Dispatch fails once, every later Dispatch returns the same
// error. Methods that create an object (such as Compositor.CreateSurface)
// return the new object registered on the connection; destructor requests
// (Destroy, Release) stop events for the object from reaching its handlers
// and free the id once the compositor confirms it.
//
// A Conn is not safe for concurrent use. Create objects, send requests and
// dispatch on one goroutine. Only Conn.Wake, which makes a waiting
// DispatchTimeout return, and Proxy.Send may be called from other
// goroutines. Objects belong to the Conn that made them; closing the Conn
// invalidates all of them.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what a symbol's documentation
// marks experimental.
package wayland
