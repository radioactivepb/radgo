package ssh

import (
	"errors"
	"testing"
)

type fakeKey string

func (k fakeKey) Type() string             { return string(k) }
func (k fakeKey) Marshal() []byte          { return []byte(k) }
func (k fakeKey) Verify(_, _ []byte) error { return errors.New("fake") }

func TestAuthMethodNames(t *testing.T) {
	tests := []struct {
		name string
		m    AuthMethod
		want string
	}{
		{"password", Password("x"), "password"},
		{"publickey", PublicKeys(), "publickey"},
		{"publickey callback", PublicKeysCallback(func() ([]Signer, error) { return nil, nil }), "publickey"},
		{"keyboard", KeyboardInteractive(nil), "keyboard-interactive"},
	}
	for _, tc := range tests {
		if got := tc.m.method(); got != tc.want {
			t.Errorf("%s: method() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPublicKeysCallbackLazy(t *testing.T) {
	want := errors.New("agent down")
	m := PublicKeysCallback(func() ([]Signer, error) { return nil, want })
	if _, err := m.(publicKeysAuth).signers(); err != want {
		t.Errorf("err = %v, want %v", err, want)
	}
	s, err := PublicKeys().(publicKeysAuth).signers()
	if err != nil || len(s) != 0 {
		t.Errorf("PublicKeys() signers = %v, %v", s, err)
	}
}

func TestAuthErrorMessage(t *testing.T) {
	tests := []struct {
		e    *AuthError
		want string
	}{
		{&AuthError{Tried: []string{"password"}, Allowed: []string{"publickey"}},
			"ssh: authentication failed (tried password; server allows publickey)"},
		{&AuthError{Tried: []string{"none", "password"}, Allowed: []string{"a", "b"}},
			"ssh: authentication failed (tried none,password; server allows a,b)"},
		{&AuthError{}, "ssh: authentication failed (tried ; server allows )"},
	}
	for _, tc := range tests {
		if got := tc.e.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
}

func TestSigAlgFor(t *testing.T) {
	tests := []struct {
		name    string
		keyType string
		server  []string
		want    string
	}{
		{"non-rsa passes through", "ssh-ed25519", nil, "ssh-ed25519"},
		{"rsa no ext-info", "ssh-rsa", nil, "rsa-sha2-512"},
		{"rsa prefers 512", "ssh-rsa", []string{"rsa-sha2-256", "rsa-sha2-512"}, "rsa-sha2-512"},
		{"rsa only 256", "ssh-rsa", []string{"rsa-sha2-256"}, "rsa-sha2-256"},
		{"rsa legacy only", "ssh-rsa", []string{"ssh-ed25519"}, "ssh-rsa"},
	}
	for _, tc := range tests {
		c := &Client{t: &transport{sigAlgs: tc.server}}
		if got := c.sigAlgFor(fakeKey(tc.keyType)); got != tc.want {
			t.Errorf("%s: sigAlgFor = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHostKeyMatchesAlg(t *testing.T) {
	tests := []struct {
		keyType, alg string
		want         bool
	}{
		{"ssh-rsa", "rsa-sha2-256", true},
		{"ssh-rsa", "rsa-sha2-512", true},
		{"ssh-rsa", "ssh-rsa", true},
		{"ssh-rsa", "ssh-ed25519", false},
		{"ssh-ed25519", "ssh-ed25519", true},
		{"ssh-ed25519", "rsa-sha2-256", false},
		{"ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", false},
	}
	for _, tc := range tests {
		if got := hostKeyMatchesAlg(fakeKey(tc.keyType), tc.alg); got != tc.want {
			t.Errorf("hostKeyMatchesAlg(%s,%s) = %v, want %v", tc.keyType, tc.alg, got, tc.want)
		}
	}
}
