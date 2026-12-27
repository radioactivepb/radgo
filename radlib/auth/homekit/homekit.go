// Package homekit pairs with HomeKit accessories and AirPlay 2 receivers,
// and encrypts the connection to them. It is the controller's side, the
// one of the phone or computer, of Pair-Setup, Pair-Verify and the session
// encryption of the HomeKit Accessory Protocol (HAP), and of the transient
// pairing that AirPlay 2 adds to it.
//
// The package does not know how the messages travel. An accessory takes
// them as HTTP requests, an AirPlay receiver as RTSP requests, both with
// POST to /pair-setup and /pair-verify; the caller does that in an
// [Exchange]. AirPlay receivers also want the header "X-Apple-HKP: 3", or 4
// for transient pairing, and show their PIN after a POST to
// /pair-pin-start.
//
// # Quick start
//
// Pair once, with the PIN that the device shows or has printed on it, and
// keep both the Identity and the Peer:
//
//	id := homekit.NewIdentity("")
//	peer, err := homekit.Setup(ctx, postSetup, "123-45-678", id)
//
// From then on, start each connection with Verify and talk through a Conn:
//
//	s, err := homekit.Verify(ctx, postVerify, id, peer)
//	if err != nil {
//		return err
//	}
//	conn := s.Conn(tcp, homekit.Control)
//
// AirPlay receivers that anyone on the network may use need no PIN and keep
// nothing: SetupTransient takes the place of both steps.
//
//	s, err := homekit.SetupTransient(ctx, postSetup)
//
// # Security
//
// An accessory is untrusted until it has proved that it knows the PIN
// (Setup) or has the paired key (Verify). A transient pairing uses a PIN
// that is public, so its session is encrypted but not authenticated: whoever
// is between the two sides can read and change it, and can pose as the
// receiver. Session.Transient tells the two kinds apart. The PIN is short;
// its arithmetic uses math/big, which does not run in constant time, as is
// usual for SRP clients. Identity.Key is a secret that opens every device
// paired with it.
//
// # Not supported
//
// The accessory's side, proof by Apple's authentication coprocessor or
// certificate (MFi), software authentication, split pair-setup, resuming a
// session, and managing the pairings of an accessory (/pairings). AirPlay's
// older "fruit" pairing for third-generation Apple TVs is a different
// protocol.
//
// # Status
//
// Experimental: checked against pair_ap and HAP-python. SetupTransient and
// the encrypted connection also work with a HomePod mini and a Mac as
// AirPlay receivers. Setup and Verify, the pairing with a PIN, have not been
// tried with a device made by Apple yet.
package homekit

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
	"git.radon.win/radon/radgo/radlib/encoding/uuid"
)

// transientPIN is the PIN of every AirPlay 2 receiver that lets everyone on
// the network play.
const transientPIN = "3939"

// Errors of Setup, SetupTransient and Verify.
var (
	// ErrAuth means that the PIN is wrong, or that the two sides are not,
	// or no longer, paired with each other. The error answers of an
	// accessory are not authenticated, so anyone on the network can cause
	// it: do not delete a Peer or pair again because of it without asking
	// the user.
	ErrAuth = errors.New("homekit: wrong PIN or not paired")
	// ErrRefused means that the accessory does not pair now. The
	// four errors below wrap it; an error with only ErrRefused has another or
	// an unknown code.
	ErrRefused = errors.New("homekit: the accessory refused to pair")
	// ErrTooManyTries means that there were too many wrong PINs. Accessories
	// want some time to pass, or to be restarted.
	ErrTooManyTries = fmt.Errorf("%w: too many tries", ErrRefused)
	// ErrTooManyPeers means that the accessory can remember no more
	// controllers.
	ErrTooManyPeers = fmt.Errorf("%w: it has too many pairings", ErrRefused)
	// ErrBusy means that the accessory is pairing with someone else.
	ErrBusy = fmt.Errorf("%w: it is busy", ErrRefused)
	// ErrUnavailable means that the accessory can't be paired with, mostly
	// because it already is, with someone else.
	ErrUnavailable = fmt.Errorf("%w: it is not available, or already paired", ErrRefused)
	// ErrProtocol means that an answer makes no sense: it is cut off, out
	// of order, too large, or has a wrong signature or encryption.
	ErrProtocol = errors.New("homekit: invalid message")
)

// Identity is a controller, such as an app on one computer, to the
// accessories it is paired with. Make it once with NewIdentity and keep it.
// It can be stored as JSON. It is not changed by this package and is safe
// for concurrent use. Printing it does not show the key.
type Identity struct {
	// ID is the controller's name to accessories, at most 255 bytes.
	ID string `json:"id"`
	// Key is the long-term key. It is secret.
	Key ed25519.PrivateKey `json:"key"`
}

// NewIdentity makes an Identity with a new random key. Empty means a random
// UUID as the ID, as Apple's Home app has it.
func NewIdentity(id string) *Identity {
	if id == "" {
		id = uuid.NewV4().String()
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // crypto/rand does not fail
	}
	return &Identity{ID: id, Key: key}
}

// Format prints the ID and not the key, for all verbs.
func (id Identity) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "homekit.Identity(%q)", id.ID)
}

func (id *Identity) check() error {
	if id == nil || len(id.Key) != ed25519.PrivateKeySize || id.ID == "" || len(id.ID) > 255 ||
		!bytes.Equal(ed25519.NewKeyFromSeed(id.Key.Seed()), id.Key) { // the public half fits
		return errors.New("homekit: invalid Identity")
	}
	return nil
}

// Peer is an accessory that Setup paired with. It can be stored as JSON.
type Peer struct {
	// ID is the accessory's name, such as "AA:BB:CC:DD:EE:FF". It is the
	// accessory's own text, only checked to be 1 to 255 bytes of UTF-8, so
	// do not print it to a terminal unescaped.
	ID string `json:"id"`
	// Key is its long-term key.
	Key ed25519.PublicKey `json:"key"`
}

// Exchange sends one pairing message to the accessory and returns the body
// of its answer. All messages of one Setup, SetupTransient or Verify must go
// over the same connection. An error ends the pairing and comes back
// wrapped.
//
// Limit how much of an answer is read. Answers are under 1 KB, and the
// package refuses those over 16 KB, but only once it has the whole answer.
type Exchange func(ctx context.Context, message []byte) (answer []byte, err error)

// Setup pairs with an accessory for good, by the PIN. HomeKit PINs are
// passed with their dashes, "123-45-678"; AirPlay ones are four digits, or
// the password set on the receiver. The accessory remembers id, and the
// caller keeps the Peer.
//
// The connection can't be used for anything else afterwards: start another
// one with Verify.
func Setup(ctx context.Context, post Exchange, pin string, id *Identity) (*Peer, error) {
	return setup(ctx, post, pin, id, rand.Reader)
}

func setup(ctx context.Context, post Exchange, pin string, id *Identity, random io.Reader) (*Peer, error) {
	if err := id.check(); err != nil {
		return nil, err
	}
	secret, err := setupSRP(ctx, post, pin, false, random)
	if err != nil {
		return nil, err
	}
	s := &Session{secret: secret}
	// M5 and M6: both sides show their long-term keys.
	mine := s.Key("Pair-Setup-Controller-Sign-Salt", "Pair-Setup-Controller-Sign-Info")
	pub := id.Key.Public().(ed25519.PublicKey)
	box := s.aead("Pair-Setup-Encrypt-Salt", "Pair-Setup-Encrypt-Info")
	inner := tlvEncode(
		tlvItem{tlvIdentifier, []byte(id.ID)},
		tlvItem{tlvPublicKey, pub},
		tlvItem{tlvSignature, ed25519.Sign(id.Key, slices.Concat(mine, []byte(id.ID), pub))})
	m6, err := step(ctx, post, 6,
		tlvItem{tlvState, []byte{5}},
		tlvItem{tlvEncrypted, box.Seal(nil, textNonce("PS-Msg05"), inner, nil)})
	if err != nil {
		return nil, err
	}
	in, err := openTLV(box, "PS-Msg06", m6)
	if err != nil {
		return nil, err
	}
	name := in[tlvIdentifier]
	if len(name) == 0 || len(name) > 255 || !utf8.Valid(name) {
		return nil, fmt.Errorf("%w: the accessory's identifier is not 1 to 255 bytes of UTF-8", ErrProtocol)
	}
	key := in[tlvPublicKey]
	theirs := s.Key("Pair-Setup-Accessory-Sign-Salt", "Pair-Setup-Accessory-Sign-Info")
	if len(key) != ed25519.PublicKeySize ||
		!ed25519.Verify(key, slices.Concat(theirs, name, key), in[tlvSignature]) {
		return nil, fmt.Errorf("%w: the accessory's signature is wrong", ErrProtocol)
	}
	return &Peer{ID: string(name), Key: key}, nil
}

// SetupTransient pairs with an AirPlay 2 receiver for this connection only.
// Neither side keeps anything. There is no PIN to enter, as the receivers
// that allow this all have the same. The connection is encrypted from the
// next byte on, but not authenticated: whoever is between
// the two sides can read and change it, and can pose as the receiver.
func SetupTransient(ctx context.Context, post Exchange) (*Session, error) {
	return setupTransient(ctx, post, transientPIN, rand.Reader)
}

func setupTransient(ctx context.Context, post Exchange, pin string, random io.Reader) (*Session, error) {
	secret, err := setupSRP(ctx, post, pin, true, random)
	if err != nil {
		return nil, err
	}
	return &Session{secret: secret, transient: true}, nil
}

// setupSRP is the steps M1 to M4: SRP with the PIN as the password.
func setupSRP(ctx context.Context, post Exchange, pin string, transient bool, random io.Reader) ([]byte, error) {
	m1 := []tlvItem{{tlvState, []byte{1}}, {tlvMethod, []byte{0}}}
	if transient {
		m1 = append(m1, tlvItem{tlvFlags, []byte{0x10}})
	}
	m2, err := step(ctx, post, 2, m1...)
	if err != nil {
		return nil, err
	}
	c, err := newSRP(srpUser, pin, m2[tlvSalt], m2[tlvPublicKey], random)
	if err != nil {
		return nil, err
	}
	m4, err := step(ctx, post, 4,
		tlvItem{tlvState, []byte{3}},
		tlvItem{tlvPublicKey, c.public},
		tlvItem{tlvProof, c.proof})
	if err != nil {
		return nil, err
	}
	if !c.verify(m4[tlvProof]) {
		return nil, fmt.Errorf("%w: the accessory does not know the PIN", ErrAuth)
	}
	return c.key, nil
}

// Verify starts an encrypted connection with an accessory that Setup paired
// with. The connection is encrypted from the next byte on. An error that
// matches ErrAuth means that one side is not the one that was paired, for
// example because the accessory was reset. But the error answers of an
// accessory are not authenticated, so anyone on the network can cause it: do
// not delete the Peer or pair again because of it without asking the user.
//
// Only peer.Key is trusted. The name that the accessory gives is covered by
// its signature, but not compared with peer.ID.
func Verify(ctx context.Context, post Exchange, id *Identity, peer *Peer) (*Session, error) {
	return verify(ctx, post, id, peer, rand.Reader)
}

func verify(ctx context.Context, post Exchange, id *Identity, peer *Peer, random io.Reader) (*Session, error) {
	if err := id.check(); err != nil {
		return nil, err
	}
	if peer == nil || len(peer.Key) != ed25519.PublicKeySize {
		return nil, errors.New("homekit: invalid Peer")
	}
	var b [32]byte
	if _, err := io.ReadFull(random, b[:]); err != nil {
		return nil, err
	}
	eph, err := ecdh.X25519().NewPrivateKey(b[:])
	if err != nil {
		return nil, err
	}
	pub := eph.PublicKey().Bytes()
	m2, err := step(ctx, post, 2, tlvItem{tlvState, []byte{1}}, tlvItem{tlvPublicKey, pub})
	if err != nil {
		return nil, err
	}
	other, err := ecdh.X25519().NewPublicKey(m2[tlvPublicKey])
	if err != nil {
		return nil, fmt.Errorf("%w: the accessory's key: %w", ErrProtocol, err)
	}
	secret, err := eph.ECDH(other)
	if err != nil {
		return nil, fmt.Errorf("%w: the accessory's key: %w", ErrProtocol, err)
	}
	s := &Session{secret: secret}
	box := s.aead("Pair-Verify-Encrypt-Salt", "Pair-Verify-Encrypt-Info")
	in, err := openTLV(box, "PV-Msg02", m2)
	if err != nil {
		return nil, err
	}
	// The key is what counts. An accessory may name itself differently here.
	if !ed25519.Verify(peer.Key, slices.Concat(other.Bytes(), in[tlvIdentifier], pub), in[tlvSignature]) {
		return nil, fmt.Errorf("%w: it is another accessory, or it was reset", ErrAuth)
	}
	inner := tlvEncode(
		tlvItem{tlvIdentifier, []byte(id.ID)},
		tlvItem{tlvSignature, ed25519.Sign(id.Key, slices.Concat(pub, []byte(id.ID), other.Bytes()))})
	if _, err = step(ctx, post, 4,
		tlvItem{tlvState, []byte{3}},
		tlvItem{tlvEncrypted, box.Seal(nil, textNonce("PV-Msg03"), inner, nil)}); err != nil {
		return nil, err
	}
	return s, nil
}

// textNonce is the nonce of an encrypted pairing message.
func textNonce(s string) []byte {
	return append(make([]byte, chacha20poly1305.NonceSize-len(s)), s...)
}
