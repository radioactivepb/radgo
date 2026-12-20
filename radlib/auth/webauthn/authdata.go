package webauthn

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/crypto/cose"
	"git.radon.win/radon/radgo/radlib/encoding/cbor"
)

// Authenticator data flags.
const (
	FlagUserPresent    = 0x01 // UP
	FlagUserVerified   = 0x04 // UV
	FlagBackupEligible = 0x08 // BE
	FlagBackupState    = 0x10 // BS
	FlagAttestedData   = 0x40 // AT
	FlagExtensions     = 0x80 // ED
)

// AuthenticatorData is parsed authenticator data (WebAuthn section 6.1).
type AuthenticatorData struct {
	RPIDHash  [32]byte
	Flags     byte
	SignCount uint32

	// Present when FlagAttestedData is set.
	AAGUID       []byte
	CredentialID []byte
	PublicKey    []byte    // COSE_Key bytes
	Key          *cose.Key // parsed PublicKey

	// Extensions is the CBOR extension outputs map, when FlagExtensions is
	// set.
	Extensions cbor.RawMessage

	Raw []byte
}

// UserPresent reports the UP flag.
func (a *AuthenticatorData) UserPresent() bool { return a.Flags&FlagUserPresent != 0 }

// UserVerified reports the UV flag.
func (a *AuthenticatorData) UserVerified() bool { return a.Flags&FlagUserVerified != 0 }

// BackupEligible reports the BE flag.
func (a *AuthenticatorData) BackupEligible() bool { return a.Flags&FlagBackupEligible != 0 }

// BackedUp reports the BS flag.
func (a *AuthenticatorData) BackedUp() bool { return a.Flags&FlagBackupState != 0 }

// MaxCredentialIDLength is the largest credential ID accepted (WebAuthn
// section 5.8.3 limits IDs to 1023 bytes).
const MaxCredentialIDLength = 1023

// ParseAuthenticatorData parses authenticator data.
func ParseAuthenticatorData(b []byte) (*AuthenticatorData, error) {
	if len(b) < 37 {
		return nil, errors.New("webauthn: authenticator data too short")
	}
	a := &AuthenticatorData{Raw: b}
	copy(a.RPIDHash[:], b[:32])
	a.Flags = b[32]
	a.SignCount = binary.BigEndian.Uint32(b[33:37])
	if a.Flags&FlagBackupState != 0 && a.Flags&FlagBackupEligible == 0 {
		return nil, errors.New("webauthn: backup state set without backup eligibility")
	}
	rest := b[37:]
	if a.Flags&FlagAttestedData != 0 {
		if len(rest) < 18 {
			return nil, errors.New("webauthn: attested credential data too short")
		}
		a.AAGUID = append([]byte(nil), rest[:16]...)
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n > MaxCredentialIDLength {
			return nil, errors.New("webauthn: credential ID too long")
		}
		if len(rest) < n {
			return nil, errors.New("webauthn: credential ID truncated")
		}
		a.CredentialID = append([]byte(nil), rest[:n]...)
		rest = rest[n:]
		key, after, err := cose.ParseKeyPrefix(rest)
		if err != nil {
			return nil, fmt.Errorf("webauthn: credential public key: %w", err)
		}
		a.Key = key
		a.PublicKey = append([]byte(nil), rest[:len(rest)-len(after)]...)
		rest = after
	}
	if a.Flags&FlagExtensions != 0 {
		var m map[string]cbor.RawMessage
		after, err := cbor.DecOptions{}.UnmarshalFirst(rest, &m)
		if err != nil {
			return nil, fmt.Errorf("webauthn: extensions: %w", err)
		}
		a.Extensions = append(cbor.RawMessage(nil), rest[:len(rest)-len(after)]...)
		rest = after
	}
	if len(rest) != 0 {
		return nil, errors.New("webauthn: trailing bytes in authenticator data")
	}
	return a, nil
}

// ClientData is CollectedClientData (WebAuthn section 5.8.1).
type ClientData struct {
	Type         string `json:"type"`
	Challenge    string `json:"challenge"`
	Origin       string `json:"origin"`
	CrossOrigin  bool   `json:"crossOrigin,omitempty"`
	TopOrigin    string `json:"topOrigin,omitempty"`
	TokenBinding *struct {
		Status string `json:"status"`
		ID     string `json:"id,omitempty"`
	} `json:"tokenBinding,omitempty"`
}

// Bytes is a byte slice that marshals to JSON as unpadded base64url, the
// encoding WebAuthn's JSON forms use. It also accepts padded and standard
// base64 when unmarshalling, since some clients send those.
type Bytes []byte

// MarshalJSON implements json.Marshaler.
func (b Bytes) MarshalJSON() ([]byte, error) {
	return json.Marshal(base64.RawURLEncoding.EncodeToString(b))
}

// UnmarshalJSON implements json.Unmarshaler.
func (b *Bytes) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return errors.New("webauthn: expected a base64url string")
	}
	d, err := decodeB64(s)
	if err != nil {
		return err
	}
	*b = d
	return nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if strings.ContainsAny(s, "+/") {
		s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	}
	d, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("webauthn: invalid base64url")
	}
	return d, nil
}
