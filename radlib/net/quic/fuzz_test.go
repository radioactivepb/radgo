package quic

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"
)

// FuzzVarint checks that ReadVarint never reads past its input and that
// every value it returns re-encodes, in its shortest form, to a prefix
// that decodes to the same value.
func FuzzVarint(f *testing.F) {
	for _, s := range []string{"c2197c5eff14e88c", "9d7f3e7d", "7bbd", "25", "", "40", "ffffffffffffffff", "4025"} {
		f.Add(h(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		v, n, err := ReadVarint(b)
		if err != nil {
			if n != 0 {
				t.Fatalf("error with n=%d", n)
			}
			return
		}
		if n < 1 || n > len(b) || n > 8 || v > MaxVarint {
			t.Fatalf("ReadVarint(%x) = %d, %d", b, v, n)
		}
		enc := AppendVarint(nil, v)
		if len(enc) != VarintLen(v) || len(enc) > n {
			t.Fatalf("re-encoding %d: %x (read %d bytes)", v, enc, n)
		}
		w, m, err := ReadVarint(enc)
		if err != nil || w != v || m != len(enc) {
			t.Fatalf("round trip %d: %d %d %v", v, w, m, err)
		}
	})
}

// FuzzParams parses peer transport parameters. Accepted parameters must
// respect the RFC 9000 18.2 limits the parser enforces, and the client
// subset must survive marshalClient and parseParams unchanged.
func FuzzParams(f *testing.F) {
	p := &transportParams{maxIdleTimeout: 30e9, maxUDPPayload: 65527, initialMaxData: 1 << 24,
		maxStreamDataBidiL: 1, maxStreamDataBidiR: 2, maxStreamDataUni: 3, maxStreamsBidi: 4,
		maxStreamsUni: 5, activeCIDLimit: 4, initialSCID: []byte{1, 2, 3}}
	f.Add(p.marshalClient())
	srv := appendParamBytes(p.marshalClient(), tpOriginalDCID, []byte{9, 9, 9, 9})
	srv = appendParamBytes(srv, tpStatelessReset, make([]byte, 16))
	srv = appendParam(srv, tpAckDelayExponent, 20)
	srv = appendParam(srv, tpMaxAckDelay, 1<<14-1)
	srv = appendParamBytes(srv, tpDisableMigration, nil)
	srv = appendParamBytes(srv, tpRetrySCID, []byte{7})
	srv = appendParamBytes(srv, tpPreferredAddress, make([]byte, 41))
	srv = appendParamBytes(srv, 0x1f*7+0x21, []byte("grease"))
	f.Add(srv)
	f.Add([]byte{})
	f.Add(h("0104c0000000"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := parseParams(b)
		if err != nil {
			return
		}
		if p.maxUDPPayload < 1200 || p.ackDelayExponent > 20 || p.maxAckDelay >= 1<<14*time.Millisecond ||
			p.activeCIDLimit < 2 || p.maxStreamsBidi > 1<<60 || p.maxStreamsUni > 1<<60 ||
			(p.statelessReset != nil && len(p.statelessReset) != 16) {
			t.Fatalf("accepted out-of-range parameters: %+v", p)
		}
		if p.maxIdleTimeout < 0 {
			t.Fatalf("negative idle timeout %v", p.maxIdleTimeout)
		}
		if !p.hasInitialSCID || p.maxIdleTimeout%time.Millisecond != 0 {
			return
		}
		q, err := parseParams(p.marshalClient())
		if err != nil {
			t.Fatalf("re-parse of marshalClient: %v", err)
		}
		if q.maxIdleTimeout != p.maxIdleTimeout || q.maxUDPPayload != p.maxUDPPayload ||
			q.initialMaxData != p.initialMaxData || q.maxStreamDataBidiL != p.maxStreamDataBidiL ||
			q.maxStreamDataBidiR != p.maxStreamDataBidiR || q.maxStreamDataUni != p.maxStreamDataUni ||
			q.maxStreamsBidi != p.maxStreamsBidi || q.maxStreamsUni != p.maxStreamsUni ||
			q.activeCIDLimit != p.activeCIDLimit || !bytes.Equal(q.initialSCID, p.initialSCID) {
			t.Fatalf("round trip:\n%+v\n%+v", p, q)
		}
	})
}

// fuzzConn is testConn with packets in flight in every space and one
// open local bidirectional stream holding unsent data.
// Its TLS client has been started, as Dial does, so CRYPTO frames reach
// crypto/tls; the caller must Close c.tls.
func fuzzConn() *Conn {
	c := testConn()
	c.tls = tls.QUICClient(&tls.QUICConfig{TLSConfig: &tls.Config{ServerName: "example.com",
		NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13}})
	c.tls.SetTransportParameters(nil)
	if err := c.tls.Start(context.Background()); err != nil {
		panic(err)
	}
	if err := c.processTLS(); err != nil {
		panic(err)
	}
	now := time.Now()
	for _, sp := range c.spaces {
		for pn := uint64(0); pn < 8; pn++ {
			sp.sent[pn] = &sentPacket{pn: pn, t: now, size: 100, ackEliciting: true, inFlight: true,
				frames: []sentFrame{{kind: sfStream, id: 0, off: pn * 10, n: 10}, {kind: sfRetireCID, id: pn}}}
			sp.ackElicitingInFlight++
			c.bytesInFlight += 100
		}
		sp.nextPN = 8
	}
	s := newStream(c, 0)
	s.sendBuf = make([]byte, 80)
	s.sendNext = 80
	c.streams[0], c.nextBidi = s, 1
	return c
}

// checkConn checks invariants that must hold however hostile the input.
func checkConn(t *testing.T, c *Conn) {
	t.Helper()
	if c.bytesInFlight < 0 {
		t.Fatalf("bytesInFlight %d", c.bytesInFlight)
	}
	for _, sp := range c.spaces {
		if sp.ackElicitingInFlight < 0 {
			t.Fatalf("space %d: ackElicitingInFlight %d", sp.id, sp.ackElicitingInFlight)
		}
		if len(sp.recvd) > 64 {
			t.Fatalf("space %d: %d received ranges", sp.id, len(sp.recvd))
		}
		if len(sp.cryptoRecv) > maxChunks {
			t.Fatalf("space %d: %d crypto chunks", sp.id, len(sp.cryptoRecv))
		}
	}
	if c.err != nil {
		return
	}
	if len(c.peerCIDs) > activeCIDLimit {
		t.Fatalf("%d active peer connection IDs", len(c.peerCIDs))
	}
	if len(c.retireQueue) > maxRetireQueue {
		t.Fatalf("%d queued RETIRE_CONNECTION_ID frames", len(c.retireQueue))
	}
	if len(c.pathResp) > 16 {
		t.Fatalf("%d queued PATH_RESPONSE frames", len(c.pathResp))
	}
	if c.recvData > c.recvMaxData {
		t.Fatalf("received %d bytes past the %d limit", c.recvData, c.recvMaxData)
	}
	if n := uint64(len(c.streams)); n > c.maxIncomingUni+c.nextBidi+c.nextUni {
		t.Fatalf("%d streams", n)
	}
	for _, s := range c.streams {
		held := uint64(len(s.recvBuf))
		for _, ch := range s.ooo {
			held += uint64(len(ch.data))
		}
		if s.recvHighest > s.recvMax {
			t.Fatalf("stream %d: final size or data to %d past its %d limit", s.id, s.recvHighest, s.recvMax)
		}
		if held > s.recvMax || len(s.ooo) > maxChunks {
			t.Fatalf("stream %d holds %d bytes in %d chunks", s.id, held, len(s.ooo))
		}
	}
}

// fuzzFrames runs the frame parser and, as handlePacket does, closes the
// connection when it fails.
func fuzzFrames(c *Conn, sp *pnSpace, p []byte, now time.Time) {
	if _, err := c.handleFrames(sp, p, now); err != nil {
		var te *TransportError
		if !errors.As(err, &te) {
			te = &TransportError{Code: InternalError, Reason: err.Error()}
		}
		c.closeWithTransportError(te)
	}
}

// FuzzFrames feeds one decrypted 1-RTT payload to the frame parser of an
// established connection, then builds the reply.
func FuzzFrames(f *testing.F) {
	for _, s := range []string{
		"02050000020101", "0a000568656c6c6f", "0f0340020568656c6c6f", "040300c8",
		"0503010a", "06000401020304", "1004", "110010", "1220", "1a0102030405060708",
		"18010008aabbccddeeff001100112233445566778899aabbccddeeff", "1900", "1e", "0700",
		"03050000020101000000", "0e03c000000000100000", "1c0a0003616263", "1d0a03616263",
		"0b03000568656c6c6f", "1302", "01", "0000000001",
		"18010108aabbccddeeff001100112233445566778899aabbccddeeff" +
			"18020208aabbccddeeff001200112233445566778899aabbccddeeff",
	} {
		f.Add(h(s))
	}
	f.Fuzz(func(t *testing.T, p []byte) {
		c := fuzzConn()
		defer c.tls.Close()
		app := c.spaces[spaceApp]
		now := time.Now()
		fuzzFrames(c, app, p, now)
		checkConn(t, c)
		if c.err == nil {
			for i := 0; i < 4 && c.buildDatagram(now) != nil; i++ {
			}
			checkConn(t, c)
		}
		// The handshake spaces allow only a few frame types.
		c2 := fuzzConn()
		defer c2.tls.Close()
		fuzzFrames(c2, c2.spaces[spaceHandshake], p, now)
		checkConn(t, c2)
	})
}

// FuzzDatagram protects the input as a packet from the server (Initial,
// Handshake and 1-RTT), so that it decrypts, and also feeds it raw.
func FuzzDatagram(f *testing.F) {
	f.Add([]byte{0x01}, uint8(0))
	f.Add(h("02050000020101"), uint8(1))
	f.Add(h("0a000568656c6c6f"), uint8(2))
	f.Add(h("06000401020304"), uint8(0))
	f.Add(h("c00000000108010203040506070800"), uint8(3))
	secret := h("9ac312a7f877468ebe69422748ad00a15443f18203a07d6060f688f30f21632b")
	f.Fuzz(func(t *testing.T, p []byte, mode uint8) {
		c := fuzzConn()
		defer c.tls.Close()
		now := time.Now()
		if mode%4 == 3 {
			c.handleDatagram(p, now)
			checkConn(t, c)
			return
		}
		srv := testConn()
		srv.dcid, srv.scid = c.scid, []byte{5, 5, 5, 5}
		spID := int(mode % 4)
		c.dcid = srv.scid
		ssp, csp := srv.spaces[spID], c.spaces[spID]
		if spID == spaceInitial {
			ck, sk := initialKeys(c.odcid)
			csp.sendKeys, csp.recvKeys = ck, sk
			ssp.sendKeys = sk
		} else {
			csp.recvKeys, _ = newKeys(tls.TLS_AES_128_GCM_SHA256, secret)
			ssp.sendKeys, _ = newKeys(tls.TLS_AES_128_GCM_SHA256, secret)
			if spID == spaceApp {
				c.recvNext = csp.recvKeys.next()
			}
		}
		payload := p
		if len(payload) < 4 {
			payload = append(append([]byte(nil), p...), make([]byte, 4-len(p))...)
		}
		pkt := srv.seal(nil, ssp, 1, payload)
		if spID != spaceApp {
			// A second, raw packet coalesced after the protected one.
			pkt = append(pkt, p...)
		}
		c.handleDatagram(pkt, now)
		checkConn(t, c)
		if c.err == nil {
			c.buildDatagram(now)
			checkConn(t, c)
		}
	})
}
