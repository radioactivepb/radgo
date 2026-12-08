package dtls

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"io"
	"slices"
	"time"
)

func (c *Conn) serverHandshake() error {
	cfg := c.cfg
	if len(cfg.Certificates) == 0 {
		return localAlert(alertInternalError)
	}
	cert := &cfg.Certificates[0]
	var cookieKey [32]byte
	if _, err := io.ReadFull(cfg.rand(), cookieKey[:]); err != nil {
		return err
	}

	var ch *clientHello
	var chMsg *handshakeMessage
	for {
		m, err := c.nextMessage()
		if err != nil {
			return err
		}
		if m.typ != hsClientHello {
			return localAlert(alertUnexpectedMessage)
		}
		if ch, err = parseClientHello(m.body); err != nil {
			return err
		}
		// DTLS version codes count down: anything above 1.2's 0xfefd is
		// older (DTLS 1.0 is 0xfeff).
		if ch.version > versionDTLS12 {
			return localAlert(alertProtocolVersion)
		}
		if cfg.InsecureSkipHelloVerify {
			chMsg = m
			break
		}
		mac := hmac.New(sha256.New, cookieKey[:])
		mac.Write(ch.random)
		mac.Write(ch.sessionID)
		want := mac.Sum(nil)[:20]
		if hmac.Equal(ch.cookie, want) {
			chMsg = m
			break
		}
		// HelloVerifyRequest: stateless, not in the transcript, not
		// retransmitted (the client retransmits its ClientHello).
		hvr := appendVec8([]byte{0xfe, 0xff}, want)
		msg := &handshakeMessage{typ: hsHelloVerifyRequest, seq: m.seq, body: hvr}
		// Keep it as the "last flight" so a repeated ClientHello is
		// answered again, but never retransmit it on a timer.
		c.flight = []outgoing{{msg: msg}}
		c.rtoAt = time.Now().Add(24 * time.Hour)
		if err := c.transmitFlight(); err != nil {
			return err
		}
	}
	c.sendSeq = chMsg.seq
	c.transcript = append(c.transcript, chMsg.raw()...)
	c.clientRand = ch.random
	if !slices.Contains(ch.compression, 0) {
		return localAlert(alertIllegalParameter)
	}

	// Negotiate.
	var clientGroups, clientSchemes []uint16
	var clientProfiles []SRTPProtectionProfile
	var clientProtos []string
	ems, reneg := false, slices.Contains(ch.cipherSuites, 0x00ff)
	for _, e := range ch.exts {
		switch e.typ {
		case extSupportedGroups:
			clientGroups, _ = parseU16List(e.data)
		case extSignatureAlgorithms:
			clientSchemes, _ = parseU16List(e.data)
		case extUseSRTP:
			clientProfiles, _, _ = parseUseSRTP(e.data)
		case extALPN:
			var ok bool
			if clientProtos, ok = parseALPN(e.data); !ok {
				return localAlert(alertDecodeError)
			}
		case extExtendedMasterSecret:
			ems = len(e.data) == 0
		case extRenegotiationInfo:
			if !bytes.Equal(e.data, []byte{0}) {
				return localAlert(alertHandshakeFailure)
			}
			reneg = true
		}
	}
	if !ems && !cfg.AllowLegacyMasterSecret {
		return localAlert(alertHandshakeFailure)
	}
	if clientGroups == nil {
		clientGroups = []uint16{groupP256}
	}
	group := uint16(0)
	for _, g := range cfg.groups() {
		if slices.Contains(clientGroups, g) {
			group = g
			break
		}
	}
	if group == 0 {
		return localAlert(alertHandshakeFailure)
	}
	wantECDSA := keyIsECDSA(cert.PrivateKey)
	for _, id := range cfg.suites() {
		s := suiteByID(id)
		if s != nil && s.ecdsa == wantECDSA && slices.Contains(ch.cipherSuites, id) {
			c.suite = s
			break
		}
	}
	if c.suite == nil {
		return localAlert(alertHandshakeFailure)
	}
	scheme, err := chooseScheme(cert.PrivateKey, clientSchemes)
	if err != nil {
		return err
	}

	c.serverRand = make([]byte, 32)
	if _, err := io.ReadFull(cfg.rand(), c.serverRand); err != nil {
		return err
	}
	exts := []extension{{extECPointFormats, []byte{1, 0}}}
	if ems {
		exts = append(exts, extension{extExtendedMasterSecret, nil})
		c.state.ExtendedMasterSecret = true
	}
	if reneg {
		exts = append(exts, extension{extRenegotiationInfo, []byte{0}})
	}
	for _, p := range cfg.SRTPProtectionProfiles {
		if slices.Contains(clientProfiles, p) {
			c.state.SRTPProtectionProfile = p
			exts = append(exts, extension{extUseSRTP, marshalUseSRTP([]SRTPProtectionProfile{p}, nil)})
			break
		}
	}
	if len(clientProtos) > 0 && len(cfg.NextProtos) > 0 {
		for _, p := range cfg.NextProtos {
			if slices.Contains(clientProtos, p) {
				c.state.NegotiatedProtocol = p
				break
			}
		}
		if c.state.NegotiatedProtocol == "" {
			return localAlert(alertNoApplicationProtocol)
		}
		exts = append(exts, extension{extALPN, marshalALPN([]string{c.state.NegotiatedProtocol})})
	}
	sh := &serverHello{version: versionDTLS12, random: c.serverRand, cipherSuite: c.suite.id, exts: exts}

	curve := curveFor(group)
	priv, err := curve.GenerateKey(cfg.rand())
	if err != nil {
		return err
	}
	skx := &serverKeyExchange{group: group, public: priv.PublicKey().Bytes(), scheme: scheme}
	signed := append(append(append([]byte(nil), c.clientRand...), c.serverRand...), skx.params()...)
	if skx.sig, err = sign(cfg.rand(), cert.PrivateKey, scheme, signed); err != nil {
		return err
	}

	flight := []outgoing{
		{msg: c.newMessage(hsServerHello, sh.marshal())},
		{msg: c.newMessage(hsCertificate, marshalCertificate(cert.Certificate))},
		{msg: c.newMessage(hsServerKeyExchange, skx.marshal())},
	}
	askCert := cfg.ClientAuth != tls.NoClientCert
	if askCert {
		cr := &certificateRequest{certTypes: []byte{64, 1}, schemes: supportedSigSchemes}
		if cfg.ClientCAs != nil {
			//lint:ignore SA1019 Subjects is fine for a CA name hint list.
			cr.cas = cfg.ClientCAs.Subjects() //nolint:staticcheck
		}
		flight = append(flight, outgoing{msg: c.newMessage(hsCertificateRequest, cr.marshal())})
	}
	flight = append(flight, outgoing{msg: c.newMessage(hsServerHelloDone, nil)})
	if err := c.sendFlight(flight); err != nil {
		return err
	}

	// Flight 5.
	m, err := c.nextMessage()
	if err != nil {
		return err
	}
	var clientCerts [][]byte
	if askCert {
		if m.typ != hsCertificate {
			return localAlert(alertUnexpectedMessage)
		}
		c.transcript = append(c.transcript, m.raw()...)
		if clientCerts, err = parseCertificate(m.body); err != nil {
			return err
		}
		if len(clientCerts) == 0 {
			if cfg.ClientAuth == tls.RequireAnyClientCert || cfg.ClientAuth == tls.RequireAndVerifyClientCert {
				return localAlert(alertHandshakeFailure)
			}
		} else if err := c.verifyChain(clientCerts, false); err != nil {
			return err
		}
		if m, err = c.nextMessage(); err != nil {
			return err
		}
	}
	if m.typ != hsClientKeyExchange {
		return localAlert(alertUnexpectedMessage)
	}
	c.transcript = append(c.transcript, m.raw()...)
	r := reader{b: m.body}
	pubBytes := r.vec8()
	if !r.empty() {
		return localAlert(alertDecodeError)
	}
	peerPub, err := curve.NewPublicKey(pubBytes)
	if err != nil {
		return localAlert(alertIllegalParameter)
	}
	pms, err := priv.ECDH(peerPub)
	if err != nil {
		return localAlert(alertIllegalParameter)
	}
	if ems {
		c.ms = extendedMasterSecret(c.suite.hash, pms, c.transcriptHash())
	} else {
		c.ms = masterSecret(c.suite.hash, pms, c.clientRand, c.serverRand)
	}
	if err := c.establishKeys(); err != nil {
		return err
	}
	if len(clientCerts) > 0 {
		m, err := c.nextMessage()
		if err != nil {
			return err
		}
		if m.typ != hsCertificateVerify {
			return localAlert(alertUnexpectedMessage)
		}
		sch, sig, err := parseSignature(m.body)
		if err != nil {
			return err
		}
		if !slices.Contains(supportedSigSchemes, sch) {
			return localAlert(alertIllegalParameter)
		}
		if err := verify(c.state.PeerCertificates[0].PublicKey, sch, c.transcript, sig); err != nil {
			return err
		}
		c.transcript = append(c.transcript, m.raw()...)
	}
	m, err = c.nextMessage()
	if err != nil {
		return err
	}
	if m.typ != hsFinished {
		return localAlert(alertUnexpectedMessage)
	}
	want := finishedData(c.suite.hash, c.ms, true, c.transcriptHash())
	if !hmac.Equal(m.body, want) {
		return localAlert(alertDecryptError)
	}
	c.transcript = append(c.transcript, m.raw()...)

	// Flight 6.
	c.wmu.Lock()
	c.writeEpoch = 1
	c.wmu.Unlock()
	fin := c.newMessage(hsFinished, finishedData(c.suite.hash, c.ms, false, c.transcriptHash()))
	if err := c.sendFlight([]outgoing{{ccs: true}, {epoch: 1, msg: fin}}); err != nil {
		return err
	}
	c.finishState()
	return nil
}
