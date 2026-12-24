// Package staging has Wayland bindings for protocols that are still
// settling: xdg-activation-v1, xdg-toplevel-icon-v1,
// ext-background-effect-v1, xdg-session-management-v1 and xdg-dialog-v1
// from the wayland-protocols staging/ directory, and KDE's org_kde_kwin_blur from
// plasma-wayland-protocols. Each binding is at version 1.
//
// xdg-toplevel-icon-v1 has graduated: package wayland has the same
// ToplevelIconManager and ToplevelIcon, which package window uses. The
// copies here stay for code written against them.
//
// The bindings are written by hand on the exported raw layer of package
// wayland (Proxy.NewChild, Proxy.SendDestructor, Encoder.NullString), so
// they show how to bind a protocol that package has no bindings for.
// Objects made by a request take their parent's version, and destroying
// one drops the events the compositor sent before it saw the request.
//
// # Quick start
//
// Bind a global from the registry as with package wayland, then use its
// methods:
//
//	g, ok := reg.Find("xdg_activation_v1")
//	if !ok {
//		return // the compositor does not have it
//	}
//	a := &staging.Activation{}
//	if err := reg.Bind(g, 1, &a.Proxy, a); err != nil {
//		return err
//	}
//	tok, _ := a.GetActivationToken()
//	tok.OnDone = func(t string) { a.Activate(t, surface); tok.Destroy() }
//	tok.SetSurface(surface)
//	tok.Commit()
//
// Most apps do not need this package: package window asks for
// activation and dialogs itself. It is there for a program that has its own
// Wayland windows on package wayland, as a terminal may, and wants these
// protocols too. Like package wayland it is a client only and needs Unix
// sockets.
//
// The opcodes, argument types, nullability and enum values follow the
// protocol XML; see the NOTICE file at the root of the module for where
// each file came from and its licence.
//
// # Status
//
// Experimental: the messages are checked byte for byte in tests against
// the protocol XML, and RadTerm has used the same requests on KWin, but
// these types have not been run from radui against a real compositor,
// and the staging protocols may still change upstream.
package staging
