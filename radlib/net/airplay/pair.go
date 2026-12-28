package airplay

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
)

// NewIdentity makes what this computer is to paired speakers. Make it once
// and keep it, as speakers know it by its key, which is a secret. An Identity
// of homekit.NewIdentity does not do: this one has the form of a network
// address, which AirPlay wants.
func NewIdentity() *homekit.Identity {
	var b [6]byte
	rand.Read(b[:])
	b[0] = b[0]&^1 | 2 // as a made-up network address
	return homekit.NewIdentity(fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", b[0], b[1], b[2], b[3], b[4], b[5]))
}

// exchange sends pairing messages. Speakers want to know the kind: 3 for a
// PIN and for verifying, 4 for transient pairing.
func exchange(c *control, path string, kind int) homekit.Exchange {
	return func(ctx context.Context, msg []byte) ([]byte, error) {
		m, err := c.do(ctx, "POST", path, typeOctets, msg, fmt.Sprintf("X-Apple-HKP: %d", kind))
		if err != nil {
			return nil, err
		}
		return m.body, nil
	}
}

// getFlags asks for the speaker's status flags, which may be newer than the
// announced ones.
func getFlags(ctx context.Context, c *control) (uint64, error) {
	var m map[string]any
	if err := c.doPlist(ctx, "GET", "/info", nil, &m); err != nil {
		return 0, err
	}
	switch v := m["statusFlags"].(type) {
	case int64:
		return uint64(v), nil
	case uint64:
		return v, nil
	}
	return 0, nil
}

// authorize pairs for this connection or verifies an earlier pairing,
// whichever d wants, and encrypts c.
func authorize(ctx context.Context, c *control, d Device, id *homekit.Identity, peer *homekit.Peer) error {
	flags, err := getFlags(ctx, c)
	if err != nil {
		return err
	}
	if c.trace != nil {
		c.trace("%s: features %#x, flags %#x", d.Model, d.Features, flags)
	}
	pin := flags&(flagPIN|flagPassword|flagPairOnce) != 0
	if d.Kind() == Mac {
		// Macs have the flag too when they let anyone play without a PIN. If
		// this one does want a PIN, it says so.
		pin = flags&flagPassword != 0
	}
	var s *homekit.Session
	switch {
	case peer != nil:
		s, err = homekit.Verify(ctx, exchange(c, "/pair-verify", 3), id, peer)
	case pin:
		return ErrPairing
	default:
		s, err = homekit.SetupTransient(ctx, exchange(c, "/pair-setup", 4))
	}
	if err != nil {
		var se *statusError
		if peer == nil && errors.As(err, &se) && se.code == 403 {
			return fmt.Errorf("%w: %w", ErrRefused, err) // a PIN won't help
		}
		if errors.Is(err, homekit.ErrAuth) || errors.Is(err, ErrRefused) {
			return fmt.Errorf("%w (%w)", ErrPairing, err) // it may have forgotten us
		}
		return refused(err)
	}
	c.encrypt(s)
	return nil
}

// refused has homekit's ErrRefused match this package's too.
func refused(err error) error {
	if errors.Is(err, homekit.ErrRefused) {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return err
}

// Pairing is a pairing that waits for the PIN. Use it from one goroutine.
type Pairing struct {
	// Password is true when the speaker wants the password set on it, and
	// not a PIN that it shows now.
	Password bool

	c  *control
	id *homekit.Identity
}

// StartPairing has the speaker show a PIN. Pass it to Finish within about
// half a minute, or Close. The errors match ErrUnreachable or ErrRefused.
func StartPairing(ctx context.Context, d Device, id *homekit.Identity) (*Pairing, error) {
	c, err := dialControl(ctx, d, id.ID)
	if err != nil {
		return nil, err
	}
	p := &Pairing{c: c, id: id}
	flags, err := getFlags(ctx, c)
	if err == nil {
		p.Password = flags&flagPassword != 0 && flags&(flagPIN|flagPairOnce) == 0
		if !p.Password {
			_, err = c.do(ctx, "POST", "/pair-pin-start", "", nil, "X-Apple-HKP: 3")
		}
	}
	if err != nil {
		c.close()
		return nil, err
	}
	return p, nil
}

// Finish pairs with the PIN. The Pairing is closed after it, whether it
// worked or not. Keep the Peer, which is no secret, and pass it to Connect.
// The error matches ErrWrongPIN if that is it, and else mostly ErrRefused.
func (p *Pairing) Finish(ctx context.Context, pin string) (*homekit.Peer, error) {
	defer p.Close()
	peer, err := homekit.Setup(ctx, exchange(p.c, "/pair-setup", 3), pin, p.id)
	if errors.Is(err, homekit.ErrAuth) {
		return nil, ErrWrongPIN
	}
	if err != nil {
		return nil, refused(err)
	}
	return peer, nil
}

// Close gives up the pairing.
func (p *Pairing) Close() { p.c.close() }
