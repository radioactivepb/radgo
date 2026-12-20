package dtls

import (
	"bytes"
	"crypto/hmac"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"slices"
)

func (c *Conn) clientHello(cookie []byte) *clientHello {
	cfg := c.cfg
	exts := []extension{
		{extSupportedGroups, marshalU16List(cfg.groups())},
		{extECPointFormats, []byte{1, 0}},
		{extSignatureAlgorithms, marshalU16List(supportedSigSchemes)},
		{extExtendedMasterSecret, nil},
		{extRenegotiationInfo, []byte{0}},
	}
	if len(cfg.SRTPProtectionProfiles) > 0 {
		exts = append(exts, extension{extUseSRTP, marshalUseSRTP(cfg.SRTPProtectionProfiles, nil)})
	}
	if len(cfg.NextProtos) > 0 {
		exts = append(exts, extension{extALPN, marshalALPN(cfg.NextProtos)})
	}
	if cfg.ServerName != "" && net.ParseIP(cfg.ServerName) == nil {
		name := []byte(cfg.ServerName)
		sni := appendVec16(nil, append([]byte{0}, appendVec16(nil, name)...))
		exts = append(exts, extension{extServerName, sni})
	}
	return &clientHello{
		version:      versionDTLS12,
		random:       c.clientRand,
		cookie:       cookie,
		cipherSuites: cfg.suites(),
		exts:         exts,
	}
}

func (c *Conn) clientHandshake() error {
	cfg := c.cfg
	if !cfg.InsecureSkipVerify && cfg.ServerName == "" {
		return errors.New("dtls: either ServerName or InsecureSkipVerify must be set")
	}
	c.clientRand = make([]byte, 32)
	if _, err := io.ReadFull(cfg.rand(), c.clientRand); err != nil {
		return err
	}

	// Flight 1 (and 3 after a HelloVerifyRequest).
	ch := c.clientHello(nil)
	first := &handshakeMessage{typ: hsClientHello, seq: c.sendSeq, body: ch.marshal()}
	c.sendSeq++
	if err := c.sendFlight([]outgoing{{msg: first}}); err != nil {
		return err
	}
	m, err := c.nextMessage()
	if err != nil {
		return err
	}
	if m.typ == hsHelloVerifyRequest {
		cookie, err := parseHelloVerifyRequest(m.body)
		if err != nil {
			return err
		}
		ch = c.clientHello(cookie)
		// The first ClientHello and the HelloVerifyRequest are not part
		// of the transcript (RFC 6347 section 4.2.1).
		second := c.newMessage(hsClientHello, ch.marshal())
		if err := c.sendFlight([]outgoing{{msg: second}}); err != nil {
			return err
		}
		if m, err = c.nextMessage(); err != nil {
			return err
		}
	} else {
		c.transcript = append(c.transcript, first.raw()...)
	}

	// Flight 4: ServerHello ... ServerHelloDone.
	if m.typ != hsServerHello {
		return localAlert(alertUnexpectedMessage)
	}
	c.transcript = append(c.transcript, m.raw()...)
	sh, err := parseServerHello(m.body)
	if err != nil {
		return err
	}
	if sh.version != versionDTLS12 {
		return localAlert(alertProtocolVersion)
	}
	if !slices.Contains(ch.cipherSuites, sh.cipherSuite) {
		return localAlert(alertIllegalParameter)
	}
	c.suite = suiteByID(sh.cipherSuite)
	c.serverRand = sh.random
	ems := false
	for _, e := range sh.exts {
		switch e.typ {
		case extExtendedMasterSecret:
			if len(e.data) != 0 {
				return localAlert(alertDecodeError)
			}
			ems = true
		case extRenegotiationInfo:
			if !bytes.Equal(e.data, []byte{0}) {
				return localAlert(alertHandshakeFailure)
			}
		case extUseSRTP:
			profiles, _, ok := parseUseSRTP(e.data)
			if !ok || len(profiles) != 1 || !slices.Contains(cfg.SRTPProtectionProfiles, profiles[0]) {
				return localAlert(alertIllegalParameter)
			}
			c.state.SRTPProtectionProfile = profiles[0]
		case extALPN:
			protos, ok := parseALPN(e.data)
			if !ok || len(protos) != 1 || !slices.Contains(cfg.NextProtos, protos[0]) {
				return localAlert(alertIllegalParameter)
			}
			c.state.NegotiatedProtocol = protos[0]
		case extECPointFormats, extServerName:
		default:
			// RFC 5246 7.4.1.4: a server may only echo what we sent.
			return localAlert(alertUnsupportedExtension)
		}
	}
	if !ems && !cfg.AllowLegacyMasterSecret {
		return localAlert(alertHandshakeFailure)
	}
	c.state.ExtendedMasterSecret = ems

	var skx *serverKeyExchange
	var certReq *certificateRequest
	var serverCerts [][]byte
	for done := false; !done; {
		m, err := c.nextMessage()
		if err != nil {
			return err
		}
		c.transcript = append(c.transcript, m.raw()...)
		switch m.typ {
		case hsCertificate:
			if serverCerts != nil || skx != nil {
				return localAlert(alertUnexpectedMessage)
			}
			if serverCerts, err = parseCertificate(m.body); err != nil {
				return err
			}
			if len(serverCerts) == 0 {
				return localAlert(alertBadCertificate)
			}
			if err := c.verifyChain(serverCerts, true); err != nil {
				return err
			}
		case hsServerKeyExchange:
			if serverCerts == nil || skx != nil {
				return localAlert(alertUnexpectedMessage)
			}
			if skx, err = parseServerKeyExchange(m.body); err != nil {
				return err
			}
		case hsCertificateRequest:
			if skx == nil || certReq != nil {
				return localAlert(alertUnexpectedMessage)
			}
			if certReq, err = parseCertificateRequest(m.body); err != nil {
				return err
			}
		case hsServerHelloDone:
			if skx == nil || len(m.body) != 0 {
				return localAlert(alertUnexpectedMessage)
			}
			done = true
		default:
			return localAlert(alertUnexpectedMessage)
		}
	}

	// Check the key exchange signature against the server certificate.
	leaf := c.state.PeerCertificates[0]
	if c.suite.ecdsa != (leaf.PublicKeyAlgorithm != x509.RSA) {
		return localAlert(alertIllegalParameter)
	}
	if !slices.Contains(supportedSigSchemes, skx.scheme) {
		return localAlert(alertIllegalParameter)
	}
	signed := append(append(append([]byte(nil), c.clientRand...), c.serverRand...), skx.params()...)
	if err := verify(leaf.PublicKey, skx.scheme, signed, skx.sig); err != nil {
		return err
	}
	curve := curveFor(skx.group)
	if curve == nil || !slices.Contains(cfg.groups(), skx.group) {
		return localAlert(alertIllegalParameter)
	}
	peerPub, err := curve.NewPublicKey(skx.public)
	if err != nil {
		return localAlert(alertIllegalParameter)
	}
	priv, err := curve.GenerateKey(cfg.rand())
	if err != nil {
		return err
	}
	pms, err := priv.ECDH(peerPub)
	if err != nil {
		return localAlert(alertIllegalParameter)
	}

	// Flight 5.
	var flight []outgoing
	var cert *tls.Certificate
	if certReq != nil {
		if len(cfg.Certificates) > 0 {
			cert = &cfg.Certificates[0]
		}
		var chain [][]byte
		if cert != nil {
			chain = cert.Certificate
		}
		flight = append(flight, outgoing{msg: c.newMessage(hsCertificate, marshalCertificate(chain))})
	}
	flight = append(flight, outgoing{msg: c.newMessage(hsClientKeyExchange, appendVec8(nil, priv.PublicKey().Bytes()))})
	if ems {
		c.ms = extendedMasterSecret(c.suite.hash, pms, c.transcriptHash())
	} else {
		c.ms = masterSecret(c.suite.hash, pms, c.clientRand, c.serverRand)
	}
	if cert != nil {
		scheme, err := chooseScheme(cert.PrivateKey, certReq.schemes)
		if err != nil {
			return err
		}
		sig, err := sign(cfg.rand(), cert.PrivateKey, scheme, c.transcript)
		if err != nil {
			return err
		}
		flight = append(flight, outgoing{msg: c.newMessage(hsCertificateVerify, marshalSignature(scheme, sig))})
	}
	if err := c.establishKeys(); err != nil {
		return err
	}
	verifyData := finishedData(c.suite.hash, c.ms, true, c.transcriptHash())
	c.wmu.Lock()
	c.writeEpoch = 1
	c.wmu.Unlock()
	flight = append(flight, outgoing{ccs: true}, outgoing{epoch: 1, msg: c.newMessage(hsFinished, verifyData)})
	if err := c.sendFlight(flight); err != nil {
		return err
	}

	// Flight 6: the server's Finished.
	m, err = c.nextMessage()
	if err != nil {
		return err
	}
	if m.typ != hsFinished {
		return localAlert(alertUnexpectedMessage)
	}
	want := finishedData(c.suite.hash, c.ms, false, c.transcriptHash())
	if !hmac.Equal(m.body, want) {
		return localAlert(alertDecryptError)
	}
	c.transcript = append(c.transcript, m.raw()...)
	c.finishState()
	c.flight = nil // the client's last flight needs no more retransmission
	return nil
}
