package ntlm

import (
	"encoding/base64"
	"encoding/hex"
	"testing"
	"time"
)

func hx(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// Test vectors from MS-NLMP 4.2.
func TestHashes(t *testing.T) {
	if got := hex.EncodeToString(LMHash("Password")); got != "e52cac67419a9a224a3b108f3fa6cb6d" {
		t.Errorf("LMOWFv1 %s", got)
	}
	if got := hex.EncodeToString(NTHash("Password")); got != "a4f49c406510bdcab6824ee7c30fd852" {
		t.Errorf("NTOWFv1 %s", got)
	}
	var nonce [8]byte
	copy(nonce[:], hx("0123456789abcdef"))
	if got := hex.EncodeToString(v1Response(NTHash("Password"), nonce)); got != "67c43011f30298a2ad35ece64f16331c44bdbed927841f94" {
		t.Errorf("NTLMv1 response %s", got)
	}
	if got := hex.EncodeToString(v1Response(LMHash("Password"), nonce)); got != "98def7b87f88aa5dafe2df779688a172def11c7d5ccdef13" {
		t.Errorf("LMv1 response %s", got)
	}
	if got := hex.EncodeToString(NTLMv2Hash("User", "Domain", "Password")); got != "0c868a403bfd7a93a3001ef22ef02e3f" {
		t.Errorf("NTOWFv2 %s", got)
	}
}

func TestV2(t *testing.T) {
	ch := &Challenge{TargetInfo: hx("02000c0044006f006d00610069006e0001000c005300650072007600650072000000000000000000")[:36]}
	copy(ch.Nonce[:], hx("0123456789abcdef"))
	var cc [8]byte
	copy(cc[:], hx("aaaaaaaaaaaaaaaa"))
	lm, nt := v2Responses(ch, Credentials{User: "User", Domain: "Domain", Password: "Password"}, cc, time.Unix(-11644473600, 0))
	if got := hex.EncodeToString(lm); got != "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa" {
		t.Errorf("LMv2 %s", got)
	}
	if got := hex.EncodeToString(nt[:16]); got != "68cd0ab851e51c96aabc927bebef6a1c" {
		t.Errorf("NTProofStr %s", got)
	}
}

func TestNegotiateMatchesCurl(t *testing.T) {
	if got := base64.StdEncoding.EncodeToString(Negotiate()); got != "TlRMTVNTUAABAAAABoIIAAAAAAAAAAAAAAAAAAAAAAA=" {
		t.Errorf("type 1 %s", got)
	}
}

func TestRoundTrip(t *testing.T) {
	// A challenge with target info, then parse our own type 3 headers.
	msg := []byte(signature)
	msg = append(msg, 2, 0, 0, 0, 0, 0, 0, 0, 48, 0, 0, 0)
	msg = append(msg, 0x05, 0x02, 0x81, 0x00) // unicode, request target, ntlm, target info
	msg = append(msg, hx("0123456789abcdef")...)
	msg = append(msg, make([]byte, 8)...)
	ti := hx("02000c0044006f006d00610069006e000000000000")
	msg = append(msg, byte(len(ti)), 0, byte(len(ti)), 0, 48, 0, 0, 0)
	msg = append(msg, ti...)
	ch, err := ParseChallenge(msg)
	if err != nil || len(ch.TargetInfo) != len(ti) {
		t.Fatal(err, ch)
	}
	a := Authenticate(ch, Credentials{User: "u", Domain: "D", Password: "p", Workstation: "WORKSTATION"})
	if string(a[:8]) != signature || a[8] != 3 {
		t.Fatal("bad type 3")
	}
}

// curl picks NTLMv2 only when the server negotiates extended session
// security, and echoes the server's flags in the type-3 message.
func TestVersionSelection(t *testing.T) {
	ch := &Challenge{Flags: FlagUnicode | FlagNTLM | FlagTargetInfo, TargetInfo: hx("02000c0044006f006d00610069006e0000000000")}
	copy(ch.Nonce[:], hx("0123456789abcdef"))
	cr := Credentials{User: "User", Domain: "Domain", Password: "Password"}
	a := Authenticate(ch, cr)
	if l := int(a[20]) | int(a[21])<<8; l != 24 {
		t.Errorf("NT response length %d without NTLM2 key, want 24 (NTLMv1)", l)
	}
	if got := hex.EncodeToString(a[64+24 : 64+48]); got != "67c43011f30298a2ad35ece64f16331c44bdbed927841f94" {
		t.Errorf("NTLMv1 response %s", got)
	}
	ch.Flags |= FlagNTLM2Key
	a = Authenticate(ch, cr)
	if l := int(a[20]) | int(a[21])<<8; l != 16+28+len(ch.TargetInfo)+4 {
		t.Errorf("NT response length %d with NTLM2 key", l)
	}
	if f := uint32(a[60]) | uint32(a[61])<<8 | uint32(a[62])<<16 | uint32(a[63])<<24; f != ch.Flags {
		t.Errorf("flags %08x, want %08x", f, ch.Flags)
	}
}

func TestSplitUser(t *testing.T) {
	for in, want := range map[string][2]string{`D\u`: {"D", "u"}, "D/u": {"D", "u"}, `a/b\c`: {"a/b", "c"}, "u": {"", "u"}} {
		if d, u := SplitUser(in); d != want[0] || u != want[1] {
			t.Errorf("%q: %q %q", in, d, u)
		}
	}
}
