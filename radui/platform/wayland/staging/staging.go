//go:build unix

package staging

import (
	"errors"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// errTooLong reports a string argument too long for one request.
var errTooLong = errors.New("staging: string too long for a Wayland request")

// checkNewString refuses a string that would make a request of a header,
// two uint/object/new_id words and the string itself longer than the
// 4096 bytes wayland.Conn sends. It runs before NewChild: a request
// refused after its new object was registered would leave that id
// registered but never sent, and the compositor kills a client whose
// next new id skips one (#211).
func checkNewString(s string) error {
	const maxRequest = 4096 // wayland's maxRequest (libwayland-server's buffer)
	if 8+4+4+4+(len(s)+1+3)&^3 > maxRequest {
		return errTooLong
	}
	return nil
}

// Activation is xdg_activation_v1. It passes focus between surfaces with
// a token: an app asks for a token, hands it to the surface that should
// get focus (its own, or another client's through XDG_ACTIVATION_TOKEN),
// and that surface calls Activate. A token made without an input serial
// usually can't raise a window; compositors then mark the window as
// wanting attention instead.
type Activation struct{ wayland.Proxy }

// Dispatch decodes event op for the Activation (Object).
func (*Activation) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy destroys the activation object. Tokens already made stay valid.
func (a *Activation) Destroy() error { return a.SendDestructor(0, nil) }

// GetActivationToken creates a token object. Set what is known with its
// Set methods, then Commit; the token arrives in ActivationToken.OnDone.
func (a *Activation) GetActivationToken() (*ActivationToken, error) {
	o := &ActivationToken{}
	a.NewChild(&o.Proxy, o)
	return o, a.Send(1, func(e *wayland.Encoder) { e.Uint(o.ID()) })
}

// Activate asks the compositor to give focus to s, with a token from
// ActivationToken.OnDone or from XDG_ACTIVATION_TOKEN. The compositor may
// ignore it, or only mark s as wanting attention.
func (a *Activation) Activate(token string, s *wayland.Surface) error {
	return a.Send(2, func(e *wayland.Encoder) { e.String(token); e.Uint(s.ID()) })
}

// ActivationToken is xdg_activation_token_v1. Each token object can be
// committed only once.
type ActivationToken struct {
	wayland.Proxy
	// Token is the token from the done event, "" until it arrives.
	Token string
	// OnDone gives the token after Commit.
	OnDone func(token string)
}

// Dispatch decodes event op for the ActivationToken (Object).
func (t *ActivationToken) Dispatch(op uint16, m *wayland.Decoder) error {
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
func (t *ActivationToken) SetSerial(serial uint32, seat *wayland.Seat) error {
	return t.Send(0, func(e *wayland.Encoder) { e.Uint(serial); e.Uint(seat.ID()) })
}

// SetAppID names the application that will be activated, when known.
func (t *ActivationToken) SetAppID(appID string) error {
	return t.Send(1, func(e *wayland.Encoder) { e.String(appID) })
}

// SetSurface gives the surface asking for the token; compositors usually
// require it to have focus.
func (t *ActivationToken) SetSurface(s *wayland.Surface) error {
	return t.Send(2, func(e *wayland.Encoder) { e.Uint(s.ID()) })
}

// Commit asks for the token. It may be sent once per token object.
func (t *ActivationToken) Commit() error { return t.Send(3, nil) }

// Destroy destroys the token object. The token string stays valid.
func (t *ActivationToken) Destroy() error { return t.SendDestructor(4, nil) }

// ToplevelIconManager is xdg_toplevel_icon_manager_v1: it sets a
// toplevel's icon from pixel buffers or an icon name, so the title bar and
// task switcher show it without an installed desktop file.
type ToplevelIconManager struct {
	wayland.Proxy
	// Sizes lists the icon sizes the compositor prefers, in surface-local
	// units, from the latest icon_size events. It may stay empty.
	Sizes []int32
	// OnIconSize reports one preferred size; OnDone follows the last one.
	OnIconSize func(size int32)
	// OnDone ends a list of sizes (possibly empty).
	OnDone func()

	done bool // the last event was done; a new icon_size starts a new list
}

// Dispatch decodes event op for the ToplevelIconManager (Object).
func (m *ToplevelIconManager) Dispatch(op uint16, d *wayland.Decoder) error {
	switch op {
	case 0: // icon_size
		v := d.Int()
		if d.Err != nil {
			return nil
		}
		if m.done {
			// A fresh slice: a caller may still hold the old list.
			m.Sizes, m.done = nil, false
		}
		m.Sizes = append(m.Sizes, v)
		if m.OnIconSize != nil {
			m.OnIconSize(v)
		}
	case 1: // done
		m.done = true
		if m.OnDone != nil {
			m.OnDone()
		}
	}
	return nil
}

// Destroy destroys the manager. Icons already set stay.
func (m *ToplevelIconManager) Destroy() error { return m.SendDestructor(0, nil) }

// CreateIcon creates an empty icon. Give it buffers and/or a name, then
// pass it to SetIcon.
func (m *ToplevelIconManager) CreateIcon() (*ToplevelIcon, error) {
	o := &ToplevelIcon{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *wayland.Encoder) { e.Uint(o.ID()) })
}

// SetIcon sets t's icon from the next commit of t's surface. A nil icon
// resets it to the default. After this the icon is immutable and can be
// destroyed without t losing it.
func (m *ToplevelIconManager) SetIcon(t *wayland.Toplevel, icon *ToplevelIcon) error {
	return m.Send(2, func(e *wayland.Encoder) {
		e.Uint(t.ID())
		if icon == nil {
			e.Uint(0)
		} else {
			e.Uint(icon.ID())
		}
	})
}

// ToplevelIcon is xdg_toplevel_icon_v1.
type ToplevelIcon struct{ wayland.Proxy }

// Dispatch decodes event op for the ToplevelIcon (Object).
func (*ToplevelIcon) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy destroys the icon. A toplevel it was set on keeps it.
func (i *ToplevelIcon) Destroy() error { return i.SendDestructor(0, nil) }

// SetName sets an XDG icon theme name; the compositor falls back to the
// buffers if it can't resolve it.
func (i *ToplevelIcon) SetName(name string) error {
	return i.Send(1, func(e *wayland.Encoder) { e.String(name) })
}

// AddBuffer adds pixels for one size and scale. b must be a square wl_shm
// buffer, kept alive and unchanged while the icon exists.
func (i *ToplevelIcon) AddBuffer(b *wayland.Buffer, scale int32) error {
	return i.Send(2, func(e *wayland.Encoder) { e.Uint(b.ID()); e.Int(scale) })
}

// BackgroundEffectBlur is the blur bit of
// ext_background_effect_manager_v1.capabilities.
const BackgroundEffectBlur = 1

// BackgroundEffectManager is ext_background_effect_manager_v1: effects,
// such as blur, applied to what is behind a translucent surface.
type BackgroundEffectManager struct {
	wayland.Proxy
	// Capabilities holds the latest capability bits (BackgroundEffectBlur).
	// They can change at any time.
	Capabilities uint32
	// OnCapabilities reports new capability bits.
	OnCapabilities func(flags uint32)
}

// Dispatch decodes event op for the BackgroundEffectManager (Object).
func (m *BackgroundEffectManager) Dispatch(op uint16, d *wayland.Decoder) error {
	if op == 0 {
		v := d.Uint()
		if d.Err != nil {
			return nil
		}
		m.Capabilities = v
		if m.OnCapabilities != nil {
			m.OnCapabilities(v)
		}
	}
	return nil
}

// Destroy destroys the manager. Effect objects already made keep working.
func (m *BackgroundEffectManager) Destroy() error { return m.SendDestructor(0, nil) }

// GetBackgroundEffect creates the effect object for s. A surface may have
// only one.
func (m *BackgroundEffectManager) GetBackgroundEffect(s *wayland.Surface) (*BackgroundEffect, error) {
	o := &BackgroundEffect{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *wayland.Encoder) { e.Uint(o.ID()); e.Uint(s.ID()) })
}

// BackgroundEffect is ext_background_effect_surface_v1.
type BackgroundEffect struct{ wayland.Proxy }

// Dispatch decodes event op for the BackgroundEffect (Object).
func (*BackgroundEffect) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy removes the effects from the next commit.
func (b *BackgroundEffect) Destroy() error { return b.SendDestructor(0, nil) }

// SetBlurRegion blurs behind r, in surface-local units, from the next
// commit; nil blurs nothing. The region can be destroyed right after.
func (b *BackgroundEffect) SetBlurRegion(r *wayland.Region) error {
	return b.Send(1, func(e *wayland.Encoder) {
		if r == nil {
			e.Uint(0)
		} else {
			e.Uint(r.ID())
		}
	})
}

// KWinBlurManager is org_kde_kwin_blur_manager (KDE): blur behind a
// surface on KWin, which predates ext-background-effect-v1. It has no
// destructor request.
type KWinBlurManager struct{ wayland.Proxy }

// Dispatch decodes event op for the KWinBlurManager (Object).
func (*KWinBlurManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Create creates the blur object for s. Nothing changes until its Commit
// and the surface's next commit.
func (m *KWinBlurManager) Create(s *wayland.Surface) (*KWinBlur, error) {
	o := &KWinBlur{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(0, func(e *wayland.Encoder) { e.Uint(o.ID()); e.Uint(s.ID()) })
}

// Unset removes the blur from s.
func (m *KWinBlurManager) Unset(s *wayland.Surface) error {
	return m.Send(1, func(e *wayland.Encoder) { e.Uint(s.ID()) })
}

// KWinBlur is org_kde_kwin_blur.
type KWinBlur struct{ wayland.Proxy }

// Dispatch decodes event op for the KWinBlur (Object).
func (*KWinBlur) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Commit applies the pending region.
func (k *KWinBlur) Commit() error { return k.Send(0, nil) }

// SetRegion sets the blurred region in surface-local units; nil (the
// default) blurs the whole surface. It takes effect at Commit.
func (k *KWinBlur) SetRegion(r *wayland.Region) error {
	return k.Send(1, func(e *wayland.Encoder) {
		if r == nil {
			e.Uint(0)
		} else {
			e.Uint(r.ID())
		}
	})
}

// Release destroys the blur object. The blur stays on the surface until
// KWinBlurManager.Unset.
func (k *KWinBlur) Release() error { return k.SendDestructor(2, nil) }

// Reasons for SessionManager.GetSession.
const (
	SessionReasonLaunch  = 1 // the user launched the app
	SessionReasonRecover = 2 // restarting after a crash
	SessionReasonRestore = 3 // restoring a saved desktop session
)

// SessionManager is xdg_session_manager_v1: the compositor stores where
// an app's toplevels were and puts them back when the app asks with the
// same session id.
type SessionManager struct{ wayland.Proxy }

// Dispatch decodes event op for the SessionManager (Object).
func (*SessionManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Destroy destroys the manager. Sessions already made stay.
func (m *SessionManager) Destroy() error { return m.SendDestructor(0, nil) }

// GetSession opens the session named id, or a new one when id is "" (sent
// as a null string). An unknown id also gives a new session. reason is a
// SessionReason constant. The outcome arrives in Session.OnCreated or
// Session.OnRestored. An id too long for one request gives an error and
// a nil Session, and uses up no object id.
func (m *SessionManager) GetSession(reason uint32, id string) (*Session, error) {
	if err := checkNewString(id); err != nil {
		return nil, err
	}
	o := &Session{SessionID: id}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *wayland.Encoder) {
		e.Uint(o.ID())
		e.Uint(reason)
		if id == "" {
			e.NullString()
		} else {
			e.String(id)
		}
	})
}

// Session is xdg_session_v1.
type Session struct {
	wayland.Proxy
	// SessionID is the id asked for in GetSession ("" for a new
	// session), replaced by the id from the created event when the
	// compositor makes a new session.
	SessionID string
	// OnCreated gives the id of a new session, to store for next time.
	OnCreated func(id string)
	// OnRestored says the session asked for was found.
	OnRestored func()
	// OnReplaced says another client took the session over; the session
	// and its toplevel sessions are inert and should be destroyed.
	OnReplaced func()
}

// Dispatch decodes event op for the Session (Object).
func (s *Session) Dispatch(op uint16, m *wayland.Decoder) error {
	switch op {
	case 0: // created
		id := m.String()
		if m.Err != nil {
			return nil
		}
		s.SessionID = id
		if s.OnCreated != nil {
			s.OnCreated(id)
		}
	case 1: // restored
		if s.OnRestored != nil {
			s.OnRestored()
		}
	case 2: // replaced
		if s.OnReplaced != nil {
			s.OnReplaced()
		}
	}
	return nil
}

// Destroy stops using the session; the compositor keeps what it stored.
func (s *Session) Destroy() error { return s.SendDestructor(0, nil) }

// Remove destroys the session and asks the compositor to forget it.
func (s *Session) Remove() error { return s.SendDestructor(1, nil) }

// AddToplevel adds t to the session as name, starting from empty state.
// name must be new in the session. A name too long for one request gives
// an error and a nil ToplevelSession, and uses up no object id.
func (s *Session) AddToplevel(t *wayland.Toplevel, name string) (*ToplevelSession, error) {
	if err := checkNewString(name); err != nil {
		return nil, err
	}
	o := &ToplevelSession{}
	s.NewChild(&o.Proxy, o)
	return o, s.Send(2, func(e *wayland.Encoder) { e.Uint(o.ID()); e.Uint(t.ID()); e.String(name) })
}

// RestoreToplevel adds t to the session as name and asks for its stored
// state. It must come before the first commit of t's surface; when state
// is restored, ToplevelSession.OnRestored runs before the first configure.
// A name too long for one request fails as in AddToplevel.
func (s *Session) RestoreToplevel(t *wayland.Toplevel, name string) (*ToplevelSession, error) {
	if err := checkNewString(name); err != nil {
		return nil, err
	}
	o := &ToplevelSession{}
	s.NewChild(&o.Proxy, o)
	return o, s.Send(3, func(e *wayland.Encoder) { e.Uint(o.ID()); e.Uint(t.ID()); e.String(name) })
}

// RemoveToplevel drops the toplevel called name from the session.
func (s *Session) RemoveToplevel(name string) error {
	return s.Send(4, func(e *wayland.Encoder) { e.String(name) })
}

// ToplevelSession is xdg_toplevel_session_v1.
type ToplevelSession struct {
	wayland.Proxy
	// Restored is set when the compositor restored the toplevel's state.
	Restored bool
	// OnRestored runs before the toplevel's first configure when its
	// state is being restored.
	OnRestored func()
}

// Dispatch decodes event op for the ToplevelSession (Object).
func (t *ToplevelSession) Dispatch(op uint16, m *wayland.Decoder) error {
	if op == 0 {
		t.Restored = true
		if t.OnRestored != nil {
			t.OnRestored()
		}
	}
	return nil
}

// Destroy destroys the object; the toplevel's window management is not
// affected.
func (t *ToplevelSession) Destroy() error { return t.SendDestructor(0, nil) }

// Rename gives the toplevel a new name in the session, keeping its state.
func (t *ToplevelSession) Rename(name string) error {
	return t.Send(1, func(e *wayland.Encoder) { e.String(name) })
}
