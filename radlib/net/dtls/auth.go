package dtls

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"slices"
)

func schemeHash(s uint16) crypto.Hash {
	switch s {
	case sigRSAPKCS1SHA256, sigECDSAP256SHA256, sigRSAPSSRSAESHA256:
		return crypto.SHA256
	case sigRSAPKCS1SHA384, sigECDSAP384SHA384, sigRSAPSSRSAESHA384:
		return crypto.SHA384
	case sigRSAPKCS1SHA512, sigECDSAP521SHA512, sigRSAPSSRSAESHA512:
		return crypto.SHA512
	}
	return 0
}

func digest(h crypto.Hash, msg []byte) []byte {
	switch h {
	case crypto.SHA256:
		d := sha256.Sum256(msg)
		return d[:]
	case crypto.SHA384:
		d := sha512.Sum384(msg)
		return d[:]
	case crypto.SHA512:
		d := sha512.Sum512(msg)
		return d[:]
	}
	return msg
}

// chooseScheme picks a signature scheme for key that the peer accepts.
func chooseScheme(key crypto.PrivateKey, peer []uint16) (uint16, error) {
	var cands []uint16
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		switch k.Curve {
		case elliptic.P256():
			cands = []uint16{sigECDSAP256SHA256}
		case elliptic.P384():
			cands = []uint16{sigECDSAP384SHA384}
		case elliptic.P521():
			cands = []uint16{sigECDSAP521SHA512}
		}
	case ed25519.PrivateKey:
		cands = []uint16{sigEd25519}
	case *rsa.PrivateKey:
		cands = []uint16{sigRSAPSSRSAESHA256, sigRSAPKCS1SHA256, sigRSAPSSRSAESHA384, sigRSAPKCS1SHA384, sigRSAPSSRSAESHA512, sigRSAPKCS1SHA512}
	default:
		return 0, errors.New("dtls: unsupported private key type")
	}
	for _, s := range cands {
		// An absent list means the TLS 1.2 default (SHA-1 schemes), which
		// we never use; accept our first choice then.
		if len(peer) == 0 || slices.Contains(peer, s) {
			return s, nil
		}
	}
	return 0, localAlert(alertHandshakeFailure)
}

func sign(rnd io.Reader, key crypto.PrivateKey, scheme uint16, msg []byte) ([]byte, error) {
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("dtls: private key is not a crypto.Signer")
	}
	h := schemeHash(scheme)
	var opts crypto.SignerOpts = h
	switch scheme {
	case sigRSAPSSRSAESHA256, sigRSAPSSRSAESHA384, sigRSAPSSRSAESHA512:
		opts = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: h}
	case sigEd25519:
		opts = crypto.Hash(0)
	}
	return signer.Sign(rnd, digest(h, msg), opts)
}

func verify(pub crypto.PublicKey, scheme uint16, msg, sig []byte) error {
	h := schemeHash(scheme)
	bad := localAlert(alertDecryptError)
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		want := map[uint16]elliptic.Curve{sigECDSAP256SHA256: elliptic.P256(), sigECDSAP384SHA384: elliptic.P384(), sigECDSAP521SHA512: elliptic.P521()}[scheme]
		if want == nil || k.Curve != want {
			return localAlert(alertIllegalParameter)
		}
		if !ecdsa.VerifyASN1(k, digest(h, msg), sig) {
			return bad
		}
	case ed25519.PublicKey:
		if scheme != sigEd25519 {
			return localAlert(alertIllegalParameter)
		}
		if !ed25519.Verify(k, msg, sig) {
			return bad
		}
	case *rsa.PublicKey:
		// Verifying costs time quadratic in the modulus size and the
		// peer picks the key (#361); same cap as crypto/cose.MaxRSABits.
		if k.N.BitLen() > maxRSABits {
			return localAlert(alertBadCertificate)
		}
		switch scheme {
		case sigRSAPKCS1SHA256, sigRSAPKCS1SHA384, sigRSAPKCS1SHA512:
			if rsa.VerifyPKCS1v15(k, h, digest(h, msg), sig) != nil {
				return bad
			}
		case sigRSAPSSRSAESHA256, sigRSAPSSRSAESHA384, sigRSAPSSRSAESHA512:
			if rsa.VerifyPSS(k, h, digest(h, msg), sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) != nil {
				return bad
			}
		default:
			return localAlert(alertIllegalParameter)
		}
	default:
		return localAlert(alertUnsupportedCertificate)
	}
	return nil
}

// maxRSABits is the largest RSA modulus accepted in a peer certificate.
const maxRSABits = 16384

// checkRSASizes refuses a peer chain with an RSA key over maxRSABits in
// any certificate, before chain verification checks signatures made by
// intermediates the peer chose (#361 review: the cap in verify covered
// only the leaf's handshake signature).
func checkRSASizes(certs []*x509.Certificate) error {
	for _, x := range certs {
		if k, ok := x.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() > maxRSABits {
			return localAlert(alertBadCertificate)
		}
	}
	return nil
}

// keyIsECDSA reports whether a certificate key suits ECDSA cipher suites
// (ECDSA or Ed25519) rather than RSA ones.
func keyIsECDSA(key crypto.PrivateKey) bool {
	switch key.(type) {
	case *ecdsa.PrivateKey, ed25519.PrivateKey:
		return true
	}
	return false
}

func curveFor(g uint16) ecdh.Curve {
	switch g {
	case groupX25519:
		return ecdh.X25519()
	case groupP256:
		return ecdh.P256()
	case groupP384:
		return ecdh.P384()
	}
	return nil
}

// verifyChain checks the peer chain per cfg and records it in c.state. raw
// is empty when a client asked for a certificate sent none, which only
// VerifyPeerCertificate can refuse.
func (c *Conn) verifyChain(raw [][]byte, server bool) error {
	certs := make([]*x509.Certificate, len(raw))
	for i, r := range raw {
		x, err := x509.ParseCertificate(r)
		if err != nil {
			return localAlertCause(alertBadCertificate, err)
		}
		certs[i] = x
	}
	if err := checkRSASizes(certs); err != nil {
		return err
	}
	cfg := c.cfg
	var chains [][]*x509.Certificate
	verifyNeeded := false
	if server {
		verifyNeeded = !cfg.InsecureSkipVerify
	} else {
		verifyNeeded = cfg.ClientAuth == tls.VerifyClientCertIfGiven || cfg.ClientAuth == tls.RequireAndVerifyClientCert
	}
	if verifyNeeded && len(certs) > 0 {
		opts := x509.VerifyOptions{
			Intermediates: x509.NewCertPool(),
			CurrentTime:   cfg.time(),
		}
		for _, x := range certs[1:] {
			opts.Intermediates.AddCert(x)
		}
		if server {
			opts.Roots = cfg.RootCAs
			opts.DNSName = cfg.ServerName
		} else {
			opts.Roots = cfg.ClientCAs
			opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		var err error
		chains, err = certs[0].Verify(opts)
		if err != nil {
			return localAlertCause(alertBadCertificate, err)
		}
	}
	if cfg.VerifyPeerCertificate != nil {
		if err := cfg.VerifyPeerCertificate(raw, chains); err != nil {
			return localAlertCause(alertBadCertificate, err)
		}
	}
	if len(certs) > 0 {
		c.state.PeerCertificates = certs
		c.state.VerifiedChains = chains
	}
	return nil
}
