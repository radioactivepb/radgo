package homekit

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"slices"
)

// accessory is the other side, as far as the tests need it: a device that
// shows pin, or a receiver for transient pairing.
type accessory struct {
	pin    string
	id     string
	key    ed25519.PrivateKey
	paired map[string]ed25519.PublicKey

	// change, if set, alters an answer; state is the answer's.
	change func(state byte, answer []byte) []byte
	// inner is the same for the decrypted part.
	inner func(state byte, items []tlvItem) []tlvItem

	transient bool
	salt      []byte
	b, v, B   *big.Int
	session   *Session
	verified  *Session

	mine, theirs []byte // of the running Verify
}

func newAccessory(pin string) *accessory {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	return &accessory{pin: pin, id: "02:00:00:00:00:01", key: key, paired: map[string]ed25519.PublicKey{}}
}

func fail(state, code byte) []byte {
	return tlvEncode(tlvItem{tlvState, []byte{state}}, tlvItem{tlvError, []byte{code}})
}

func (a *accessory) answer(state byte, items ...tlvItem) []byte {
	b := tlvEncode(append([]tlvItem{{tlvState, []byte{state}}}, items...)...)
	if a.change != nil {
		b = a.change(state, b)
	}
	return b
}

func (a *accessory) seal(s *Session, name, nonce string, state byte, items ...tlvItem) []byte {
	if a.inner != nil {
		items = a.inner(state, items)
	}
	box := s.aead(name+"-Encrypt-Salt", name+"-Encrypt-Info").Seal(nil, textNonce(nonce), tlvEncode(items...), nil)
	return a.answer(state, tlvItem{tlvEncrypted, box})
}

// setup is the Exchange for /pair-setup.
func (a *accessory) setup(_ context.Context, msg []byte) ([]byte, error) {
	m, err := tlvDecode(msg)
	if err != nil {
		return nil, err
	}
	mod := func(v *big.Int) *big.Int { return v.Mod(v, srpN) }
	switch m[tlvState][0] {
	case 1:
		a.transient = len(m[tlvFlags]) == 1 && m[tlvFlags][0] == 0x10
		a.salt = make([]byte, 16)
		b := make([]byte, 32)
		_, _ = rand.Read(a.salt)
		_, _ = rand.Read(b)
		a.b = number(b)
		x := number(hash512(a.salt, hash512([]byte("Pair-Setup:"+a.pin))))
		a.v = new(big.Int).Exp(srpG, x, srpN)
		k := number(hash512(srpN.Bytes(), srpPad(srpG)))
		a.B = mod(k.Mul(k, a.v).Add(k, new(big.Int).Exp(srpG, a.b, srpN)))
		return a.answer(2, tlvItem{tlvSalt, a.salt}, tlvItem{tlvPublicKey, a.B.Bytes()}), nil
	case 3:
		A := number(m[tlvPublicKey])
		u := number(hash512(srpPad(A), srpPad(a.B)))
		s := new(big.Int).Exp(a.v, u, srpN)
		s.Exp(mod(s.Mul(s, A)), a.b, srpN)
		key := hash512(s.Bytes())
		group := hash512(srpN.Bytes())
		subtle.XORBytes(group, group, hash512(srpG.Bytes()))
		proof := hash512(group, hash512([]byte("Pair-Setup")), a.salt, A.Bytes(), a.B.Bytes(), key)
		if !bytes.Equal(proof, m[tlvProof]) {
			return fail(4, 2), nil
		}
		a.session = &Session{secret: key}
		return a.answer(4, tlvItem{tlvProof, hash512(srpPad(A), proof, key)}), nil
	case 5:
		in, err := openTLV(a.session.aead("Pair-Setup-Encrypt-Salt", "Pair-Setup-Encrypt-Info"), "PS-Msg05", m)
		if err != nil {
			return nil, err
		}
		signed := slices.Concat(a.session.Key("Pair-Setup-Controller-Sign-Salt", "Pair-Setup-Controller-Sign-Info"), in[tlvIdentifier], in[tlvPublicKey])
		if !ed25519.Verify(in[tlvPublicKey], signed, in[tlvSignature]) {
			return fail(6, 2), nil
		}
		a.paired[string(in[tlvIdentifier])] = in[tlvPublicKey]
		pub := a.key.Public().(ed25519.PublicKey)
		signed = slices.Concat(a.session.Key("Pair-Setup-Accessory-Sign-Salt", "Pair-Setup-Accessory-Sign-Info"), []byte(a.id), pub)
		return a.seal(a.session, "Pair-Setup", "PS-Msg06", 6,
			tlvItem{tlvIdentifier, []byte(a.id)}, tlvItem{tlvPublicKey, pub}, tlvItem{tlvSignature, ed25519.Sign(a.key, signed)}), nil
	}
	return fail(m[tlvState][0]+1, 1), nil
}

// verify is the Exchange for /pair-verify.
func (a *accessory) verify(_ context.Context, msg []byte) ([]byte, error) {
	m, err := tlvDecode(msg)
	if err != nil {
		return nil, err
	}
	const name = "Pair-Verify"
	switch m[tlvState][0] {
	case 1:
		eph, _ := ecdh.X25519().GenerateKey(rand.Reader)
		other, err := ecdh.X25519().NewPublicKey(m[tlvPublicKey])
		if err != nil {
			return nil, err
		}
		secret, err := eph.ECDH(other)
		if err != nil {
			return nil, err
		}
		a.session, a.verified = &Session{secret: secret}, nil
		a.mine, a.theirs = eph.PublicKey().Bytes(), other.Bytes()
		items := []tlvItem{{tlvIdentifier, []byte(a.id)}, {tlvSignature, ed25519.Sign(a.key, slices.Concat(a.mine, []byte(a.id), a.theirs))}}
		if a.inner != nil {
			items = a.inner(2, items)
		}
		box := a.session.aead(name+"-Encrypt-Salt", name+"-Encrypt-Info").Seal(nil, textNonce("PV-Msg02"), tlvEncode(items...), nil)
		return a.answer(2, tlvItem{tlvPublicKey, a.mine}, tlvItem{tlvEncrypted, box}), nil
	case 3:
		in, err := openTLV(a.session.aead(name+"-Encrypt-Salt", name+"-Encrypt-Info"), "PV-Msg03", m)
		if err != nil {
			return nil, err
		}
		key := a.paired[string(in[tlvIdentifier])]
		if key == nil || !ed25519.Verify(key, slices.Concat(a.theirs, in[tlvIdentifier], a.mine), in[tlvSignature]) {
			return fail(4, 2), nil
		}
		a.verified = a.session
		return a.answer(4), nil
	}
	return fail(m[tlvState][0]+1, 1), nil
}

// other is a Channel from the other side.
func other(ch Channel) Channel { return Channel{ch.Salt, ch.Read, ch.Write} }
