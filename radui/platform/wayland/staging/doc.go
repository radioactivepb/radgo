// Package staging has Wayland bindings for protocols that are still
// settling: ext-background-effect-v1 and xdg-session-management-v1 from the
// wayland-protocols staging/ directory, KDE's org_kde_kwin_blur from
// plasma-wayland-protocols, and wlr-layer-shell-unstable-v1 from
// wlr-protocols. Each binding is at version 1, that of layer-shell at 4.
//
// xdg-activation-v1, xdg-dialog-v1 and xdg-toplevel-icon-v1 have
// graduated: package wayland has them, and package window uses them. The
// toplevel icon names here stay for code written against them.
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
//	g, ok := reg.Find("org_kde_kwin_blur_manager")
//	if !ok {
//		return nil // the compositor does not have it
//	}
//	m := &staging.KWinBlurManager{}
//	if err := reg.Bind(g, 1, &m.Proxy, m); err != nil {
//		return err
//	}
//	blur, err := m.Create(surface)
//	if err != nil {
//		return err
//	}
//	blur.SetRegion(nil) // the whole surface
//	blur.Commit()
//	surface.Commit()
//
// Most apps do not need this package. It is there for a program that has its own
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
// the protocol XML, and RadTerm has used the same requests on KWin. From
// radui, session management and a window blur (through whichever of the
// two blur protocols was in use) have run against KWin of KDE Plasma 6.8;
// no other compositor has been tried. Layer surfaces have run on headless
// sway 1.9 and 1.12 and KWin 5.27 and 6.7. The staging protocols may
// still change upstream.
package staging
