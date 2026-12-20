//go:build unix

package staging

import "git.radon.win/radon/radgo/radui/platform/wayland"

// WmDialog is xdg_wm_dialog_v1 (staging/xdg-dialog): it marks toplevels
// as dialogs, so the compositor can place them over their parent and
// keep the parent from being used while a modal dialog is open. Set the
// parent with wayland.Toplevel.SetParent; this protocol only adds the
// dialog and modal hints.
type WmDialog struct{ wayland.Proxy }

// Dispatch decodes event op for the WmDialog (Object). It has no events.
func (*WmDialog) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy destroys the manager. Dialog objects made from it stay valid.
func (m *WmDialog) Destroy() error { return m.SendDestructor(0, nil) }

// GetDialog makes t a dialog and returns its xdg_dialog_v1 object. A
// toplevel can have only one: a second one is a protocol error
// (already_used). Destroy the Dialog before t.
func (m *WmDialog) GetDialog(t *wayland.Toplevel) (*Dialog, error) {
	o := &Dialog{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *wayland.Encoder) { e.Uint(o.ID()); e.Uint(t.ID()) })
}

// Dialog is xdg_dialog_v1, the dialog hints of one toplevel.
type Dialog struct{ wayland.Proxy }

// Dispatch decodes event op for the Dialog (Object). It has no events.
func (*Dialog) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy removes the dialog hints from the toplevel, modal included.
func (d *Dialog) Destroy() error { return d.SendDestructor(0, nil) }

// SetModal asks the compositor to treat the toplevel as modal to its
// parent: the parent may not take input while it is open. The toplevel
// should have a parent (wayland.Toplevel.SetParent); without one the
// compositor may make it modal to the whole app or ignore it.
func (d *Dialog) SetModal() error { return d.Send(1, nil) }

// UnsetModal undoes SetModal.
func (d *Dialog) UnsetModal() error { return d.Send(2, nil) }
