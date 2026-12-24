//go:build unix

package wayland

// Bindings for xdg-activation-v1 and xdg-dialog-v1, both version 1
// (graduated from package staging, same API).

// Activation is xdg_activation_v1. It passes focus between surfaces with
// a token: an app asks for a token, hands it to the surface that should
// get focus (its own, or another client's through XDG_ACTIVATION_TOKEN),
// and that surface calls Activate. A token made without an input serial
// usually can't raise a window; compositors then mark the window as
// wanting attention instead.
type Activation struct{ Proxy }

// Dispatch decodes event op for the Activation (Object).
func (*Activation) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the activation object. Tokens already made stay valid.
func (a *Activation) Destroy() error { return a.destroy(0) }

// GetActivationToken creates a token object. Set what is known with its
// Set methods, then Commit; the token arrives in ActivationToken.OnDone.
func (a *Activation) GetActivationToken() (*ActivationToken, error) {
	o := &ActivationToken{}
	a.NewChild(&o.Proxy, o)
	return o, a.Send(1, func(e *Encoder) { e.Uint(o.ID()) })
}

// Activate asks the compositor to give focus to s, with a token from
// ActivationToken.OnDone or from XDG_ACTIVATION_TOKEN. The compositor may
// ignore it, or only mark s as wanting attention.
func (a *Activation) Activate(token string, s *Surface) error {
	return a.Send(2, func(e *Encoder) { e.String(token); e.Uint(s.ID()) })
}

// ActivationToken is xdg_activation_token_v1. Each token object can be
// committed only once.
type ActivationToken struct {
	Proxy
	// Token is the token from the done event, "" until it arrives.
	Token string
	// OnDone gives the token after Commit.
	OnDone func(token string)
}

// Dispatch decodes event op for the ActivationToken (Object).
func (t *ActivationToken) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		t.Token = m.String()
		if m.Err == nil && t.OnDone != nil {
			t.OnDone(t.Token)
		}
	}
	return nil
}

// SetSerial gives the serial of the input event that caused the request
// and the seat it came from. Without one, the compositor will likely not
// move focus.
func (t *ActivationToken) SetSerial(serial uint32, seat *Seat) error {
	return t.Send(0, func(e *Encoder) { e.Uint(serial); e.Uint(seat.ID()) })
}

// SetAppID names the application that will be activated, when known.
func (t *ActivationToken) SetAppID(appID string) error {
	return t.Send(1, func(e *Encoder) { e.String(appID) })
}

// SetSurface gives the surface asking for the token; compositors usually
// require it to have focus.
func (t *ActivationToken) SetSurface(s *Surface) error {
	return t.Send(2, func(e *Encoder) { e.Uint(s.ID()) })
}

// Commit asks for the token. It may be sent once per token object.
func (t *ActivationToken) Commit() error { return t.Send(3, nil) }

// Destroy destroys the token object. The token string stays valid.
func (t *ActivationToken) Destroy() error { return t.destroy(4) }

// WmDialog is xdg_wm_dialog_v1 (staging/xdg-dialog): it marks toplevels
// as dialogs, so the compositor can place them over their parent and
// keep the parent from being used while a modal dialog is open. Set the
// parent with Toplevel.SetParent; this protocol only adds the
// dialog and modal hints.
type WmDialog struct{ Proxy }

// Dispatch decodes event op for the WmDialog (Object). It has no events.
func (*WmDialog) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager. Dialog objects made from it stay valid.
func (m *WmDialog) Destroy() error { return m.destroy(0) }

// GetDialog makes t a dialog and returns its xdg_dialog_v1 object. A
// toplevel can have only one: a second one is a protocol error
// (already_used). Destroy the Dialog before t.
func (m *WmDialog) GetDialog(t *Toplevel) (*Dialog, error) {
	o := &Dialog{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *Encoder) { e.Uint(o.ID()); e.Uint(t.ID()) })
}

// Dialog is xdg_dialog_v1, the dialog hints of one toplevel.
type Dialog struct{ Proxy }

// Dispatch decodes event op for the Dialog (Object). It has no events.
func (*Dialog) Dispatch(uint16, *Decoder) error { return nil }

// Destroy removes the dialog hints from the toplevel, modal included.
func (d *Dialog) Destroy() error { return d.destroy(0) }

// SetModal asks the compositor to treat the toplevel as modal to its
// parent: the parent may not take input while it is open. The toplevel
// should have a parent (Toplevel.SetParent); without one the
// compositor may make it modal to the whole app or ignore it.
func (d *Dialog) SetModal() error { return d.Send(1, nil) }

// UnsetModal undoes SetModal.
func (d *Dialog) UnsetModal() error { return d.Send(2, nil) }
