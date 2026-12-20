package dtls

import (
	"crypto/hmac"
	"hash"
)

// pHash is P_hash from RFC 5246 section 5.
func pHash(h func() hash.Hash, secret, seed []byte, n int) []byte {
	out := make([]byte, 0, n+64)
	mac := hmac.New(h, secret)
	mac.Write(seed)
	a := mac.Sum(nil)
	for len(out) < n {
		mac.Reset()
		mac.Write(a)
		mac.Write(seed)
		out = mac.Sum(out)
		mac.Reset()
		mac.Write(a)
		a = mac.Sum(a[:0])
	}
	return out[:n]
}

// prf is the TLS 1.2 PRF: P_<hash>(secret, label + seed).
func prf(h func() hash.Hash, secret []byte, label string, seed []byte, n int) []byte {
	ls := make([]byte, 0, len(label)+len(seed))
	ls = append(ls, label...)
	ls = append(ls, seed...)
	return pHash(h, secret, ls, n)
}

const (
	masterSecretLen = 48
	verifyDataLen   = 12
)

// extendedMasterSecret is RFC 7627 section 4.
func extendedMasterSecret(h func() hash.Hash, pms, sessionHash []byte) []byte {
	return prf(h, pms, "extended master secret", sessionHash, masterSecretLen)
}

// masterSecret is RFC 5246 section 8.1 (used only when the peer does not
// negotiate extended_master_secret and Config allows it).
func masterSecret(h func() hash.Hash, pms, clientRandom, serverRandom []byte) []byte {
	seed := append(append([]byte(nil), clientRandom...), serverRandom...)
	return prf(h, pms, "master secret", seed, masterSecretLen)
}

// keyBlock is RFC 5246 section 6.3.
func keyBlock(h func() hash.Hash, ms, clientRandom, serverRandom []byte, n int) []byte {
	seed := append(append([]byte(nil), serverRandom...), clientRandom...)
	return prf(h, ms, "key expansion", seed, n)
}

func finishedData(h func() hash.Hash, ms []byte, client bool, transcript []byte) []byte {
	label := "server finished"
	if client {
		label = "client finished"
	}
	return prf(h, ms, label, transcript, verifyDataLen)
}
