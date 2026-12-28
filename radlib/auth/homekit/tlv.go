package homekit

import (
	"context"
	"crypto/cipher"
	"fmt"
)

// Pairing messages are TLV8: type, length, value, where a value over 255
// bytes goes on in the next item, of the same type.

const (
	tlvMethod     = 0x00
	tlvIdentifier = 0x01
	tlvSalt       = 0x02
	tlvPublicKey  = 0x03
	tlvProof      = 0x04
	tlvEncrypted  = 0x05
	tlvState      = 0x06
	tlvError      = 0x07
	tlvSignature  = 0x0a
	tlvFlags      = 0x13
)

// maxMessage bounds an answer. The longest one, M2, is about 420 bytes.
const maxMessage = 16 << 10

type tlvItem struct {
	t byte
	v []byte
}

func tlvEncode(items ...tlvItem) []byte {
	var b []byte
	for _, it := range items {
		v := it.v
		for {
			n := min(len(v), 255)
			b = append(b, it.t, byte(n))
			b = append(b, v[:n]...)
			if v = v[n:]; len(v) == 0 {
				break
			}
		}
	}
	return b
}

func tlvDecode(b []byte) (map[byte][]byte, error) {
	if len(b) > maxMessage {
		return nil, fmt.Errorf("%w: %d bytes", ErrProtocol, len(b))
	}
	m := map[byte][]byte{}
	more := -1 // the type that the next item can go on with
	for len(b) > 0 {
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			return nil, fmt.Errorf("%w: cut off", ErrProtocol)
		}
		t, v := b[0], b[2:2+int(b[1])]
		if _, dup := m[t]; dup && more != int(t) {
			return nil, fmt.Errorf("%w: item %d twice", ErrProtocol, t)
		}
		m[t] = append(m[t], v...)
		if more = -1; len(v) == 255 {
			more = int(t)
		}
		b = b[2+len(v):]
	}
	return m, nil
}

// step sends a message and decodes the answer, which has to be the given
// state. The accessory's error codes become this package's errors.
func step(ctx context.Context, post Exchange, state byte, items ...tlvItem) (map[byte][]byte, error) {
	b, err := post(ctx, tlvEncode(items...))
	if err != nil {
		return nil, fmt.Errorf("homekit: pairing step %d: %w", state-1, err)
	}
	m, err := tlvDecode(b)
	if err != nil {
		return nil, err
	}
	if e, ok := m[tlvError]; ok {
		if len(e) != 1 {
			return nil, fmt.Errorf("%w: error code of %d bytes", ErrProtocol, len(e))
		}
		switch e[0] {
		case 2:
			return nil, ErrAuth
		case 3, 5:
			return nil, ErrTooManyTries
		case 4:
			return nil, ErrTooManyPeers
		case 6:
			return nil, ErrUnavailable
		case 7:
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("%w: code %d", ErrRefused, e[0])
	}
	s := m[tlvState]
	if len(s) != 1 {
		return nil, fmt.Errorf("%w: state of %d bytes at step %d", ErrProtocol, len(s), state)
	}
	if s[0] != state {
		return nil, fmt.Errorf("%w: at step %d instead of %d", ErrProtocol, s[0], state)
	}
	return m, nil
}

// openTLV decrypts the message inside a message.
func openTLV(box cipher.AEAD, nonce string, m map[byte][]byte) (map[byte][]byte, error) {
	b, err := box.Open(nil, textNonce(nonce), m[tlvEncrypted], nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return tlvDecode(b)
}
