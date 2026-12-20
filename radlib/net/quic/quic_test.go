package quic

import (
	"bytes"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"math"
	"math/rand/v2"
	"net"
	"testing"
	"time"
)

func h(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestVarint(t *testing.T) {
	for _, tc := range []struct {
		enc string
		v   uint64
	}{{"c2197c5eff14e88c", 151288809941952652}, {"9d7f3e7d", 494878333}, {"7bbd", 15293}, {"25", 37}} {
		v, n, err := ReadVarint(h(tc.enc))
		if err != nil || v != tc.v || n != len(tc.enc)/2 {
			t.Fatalf("%s: got %d %d %v", tc.enc, v, n, err)
		}
		if got := hex.EncodeToString(AppendVarint(nil, tc.v)); got != tc.enc {
			t.Fatalf("encode %d: %s", tc.v, got)
		}
	}
}

func TestDecodePN(t *testing.T) {
	if got := decodePN(0xa82f30ea, 0x9b32, 16); got != 0xa82f9b32 {
		t.Fatalf("got %x", got)
	}
}

func TestInitialKeys(t *testing.T) {
	c, s := initialKeys(h("8394c8f03e515708"))
	if !bytes.Equal(c.iv, h("fa044b2f42a3fd3b46fb255c")) || !bytes.Equal(s.iv, h("0ac1493ca1905853b0bba03e")) {
		t.Fatal("initial IVs differ from RFC 9001 A.1")
	}
	// RFC 9001 A.2: header protection sample of the client Initial.
	mask := c.hp(h("d1b1c98dd7689fb8ec11d242b123dc9b"))
	if !bytes.Equal(mask[:], h("437b9aec36")) {
		t.Fatalf("hp mask %x", mask)
	}
}

func TestChaChaShortPacket(t *testing.T) {
	// RFC 9001 A.5.
	k, err := newKeys(tls.TLS_CHACHA20_POLY1305_SHA256, h("9ac312a7f877468ebe69422748ad00a15443f18203a07d6060f688f30f21632b"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k.iv, h("e0459b3474bdd0e44a41c144")) {
		t.Fatal("iv")
	}
	pn := uint64(654360564)
	hdr := h("4200bff4")
	pkt := k.aead.Seal(append([]byte(nil), hdr...), k.nonce(pn), []byte{0x01}, hdr)
	mask := k.hp(pkt[1+4 : 1+4+16])
	if !bytes.Equal(mask[:], h("aefefe7d03")) {
		t.Fatalf("mask %x", mask)
	}
	pkt[0] ^= mask[0] & 0x1f
	for i := 0; i < 3; i++ {
		pkt[1+i] ^= mask[1+i]
	}
	if !bytes.Equal(pkt, h("4cfe4189655e5cd55c41f69080575d7999c25a5bfb")) {
		t.Fatalf("packet %x", pkt)
	}
	nk := k.next()
	if !bytes.Equal(nk.secret, h("1223504755036d556342ee9361d253421a826c9ecdf3c7148684b36b714881f9")) {
		t.Fatal("key update secret")
	}
}

func TestRetryTag(t *testing.T) {
	// RFC 9001 A.4.
	pkt := h("ff000000010008f067a5502a4262b5746f6b656e04a265ba2eff4d829058fb3f0f2496ba")
	if !retryTagValid(h("8394c8f03e515708"), pkt) {
		t.Fatal("valid retry rejected")
	}
	pkt[len(pkt)-1] ^= 1
	if retryTagValid(h("8394c8f03e515708"), pkt) {
		t.Fatal("bad retry accepted")
	}
}

func TestRangeSet(t *testing.T) {
	var r rangeSet
	r.add(10, 20)
	r.add(30, 40)
	r.add(5, 12)
	r.add(18, 31)
	if len(r) != 1 || r[0] != (span{5, 40}) {
		t.Fatalf("%v", r)
	}
	r.add(50, 60)
	got := r.subtract(0, 70)
	want := []span{{0, 5}, {40, 50}, {60, 70}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
	r.removeBelow(55)
	if len(r) != 1 || r[0] != (span{55, 60}) {
		t.Fatalf("%v", r)
	}
}

func TestParamsRoundTrip(t *testing.T) {
	p := &transportParams{maxIdleTimeout: 30e9, maxUDPPayload: 65527, initialMaxData: 1 << 24,
		maxStreamDataBidiL: 1, maxStreamDataBidiR: 2, maxStreamDataUni: 3, maxStreamsBidi: 4,
		maxStreamsUni: 5, activeCIDLimit: 4, initialSCID: []byte{1, 2, 3}}
	q, err := parseParams(p.marshalClient())
	if err != nil {
		t.Fatal(err)
	}
	if q.initialMaxData != p.initialMaxData || q.maxStreamsUni != 5 || !bytes.Equal(q.initialSCID, p.initialSCID) || q.maxIdleTimeout != p.maxIdleTimeout {
		t.Fatalf("%+v", q)
	}
}

func TestInsertChunk(t *testing.T) {
	src := make([]byte, 4000)
	for i := range src {
		src[i] = byte(i*31 + i>>8)
	}
	var list []chunk
	ins := func(a, b int) { list = insertChunk(list, uint64(a), src[a:b]) }
	ins(1000, 1100)
	ins(1000, 1100) // exact duplicate
	ins(3000, 3500)
	ins(900, 1050)  // overlaps front
	ins(1050, 1300) // overlaps back, extends
	ins(2000, 2001)
	ins(800, 3600) // covers everything
	ins(100, 200)
	if len(list) != 2 || list[0].off != 100 || list[1].off != 800 {
		t.Fatalf("chunks: %d", len(list))
	}
	total := 0
	for _, c := range list {
		if !bytes.Equal(c.data, src[c.off:c.off+uint64(len(c.data))]) {
			t.Fatalf("chunk at %d corrupted", c.off)
		}
		total += len(c.data)
	}
	if total != 100+2800 {
		t.Fatalf("buffered %d bytes", total)
	}
	// Repeating the same data must not grow the buffer.
	for i := 0; i < 100; i++ {
		ins(1000, 2000)
	}
	if len(list) != 2 || len(list[1].data) != 2800 {
		t.Fatal("duplicates were buffered")
	}
}

func TestStreamReassembly(t *testing.T) {
	c := &Conn{streams: map[uint64]*Stream{}, wake: make(chan struct{}, 1), recvMaxData: connWindow}
	s := newStream(c, 3)
	src := make([]byte, 5000)
	for i := range src {
		src[i] = byte(i * 7)
	}
	for _, r := range [][2]int{{4000, 5000}, {1000, 2500}, {4000, 5000}, {2400, 4100}, {900, 1200}, {0, 950}} {
		if err := s.receive(uint64(r[0]), src[r[0]:r[1]], r[1] == 5000); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(s.recvBuf, src) || len(s.ooo) != 0 || s.finalSize != 5000 || c.recvData != 5000 {
		t.Fatalf("reassembly: %d bytes, %d chunks, final %d, conn %d", len(s.recvBuf), len(s.ooo), s.finalSize, c.recvData)
	}
	if err := s.receive(5000, []byte{1}, false); err == nil {
		t.Fatal("data past final size accepted")
	}
}

func TestNewConnectionIDLimit(t *testing.T) {
	c := &Conn{dcid: []byte{0}, peerCIDs: []peerCID{{seq: 0, cid: []byte{0}}}}
	tok := make([]byte, 16)
	for seq := uint64(1); seq <= 3; seq++ {
		if err := c.newConnectionID(seq, 0, []byte{byte(seq)}, tok); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.newConnectionID(2, 0, []byte{2}, tok); err != nil {
		t.Fatal("retransmitted frame rejected")
	}
	if err := c.newConnectionID(2, 0, []byte{9}, tok); err == nil {
		t.Fatal("reused sequence number accepted")
	}
	if err := c.newConnectionID(4, 0, []byte{4}, tok); err == nil {
		t.Fatal("active_connection_id_limit not enforced")
	}
	c = &Conn{dcid: []byte{0}, peerCIDs: []peerCID{{seq: 0, cid: []byte{0}}}}
	if err := c.newConnectionID(2, 2, []byte{2}, tok); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.dcid, []byte{2}) || len(c.retireQueue) != 1 || c.retireQueue[0] != 0 {
		t.Fatalf("retire prior to: dcid %x queue %v", c.dcid, c.retireQueue)
	}
	if err := c.newConnectionID(1, 0, []byte{1}, tok); err != nil || len(c.peerCIDs) != 1 || len(c.retireQueue) != 2 {
		t.Fatalf("late ID below Retire Prior To: %v %v", err, c.retireQueue)
	}
}

type nopConn struct{ net.Conn }

func (nopConn) Write(p []byte) (int, error) { return len(p), nil }
func (nopConn) Close() error                { return nil }
func (nopConn) RemoteAddr() net.Addr        { return &net.UDPAddr{} }

// testConn returns a connection in the established state without a peer.
func testConn() *Conn {
	c := &Conn{pc: nopConn{}, handshakeCh: make(chan struct{}), closed: make(chan struct{}),
		wake: make(chan struct{}, 1), streams: map[uint64]*Stream{},
		streamsNotify: make(chan struct{}, 1), acceptNotify: make(chan struct{}, 1),
		scid: []byte{1, 2, 3, 4, 5, 6, 7, 8}, dcid: []byte{8, 7, 6, 5, 4, 3, 2, 1},
		recvMaxData: connWindow, maxIncomingUni: 100, handshakeComplete: true, confirmed: true}
	c.cfg.MaxIncomingUniStreams = 100
	for i := range c.spaces {
		c.spaces[i] = newSpace(i)
	}
	c.rtt.init()
	c.cwnd, c.ssthresh = initialCwnd, math.MaxInt
	c.tls = tls.QUICClient(&tls.QUICConfig{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}})
	c.peer = &transportParams{ackDelayExponent: 3, maxStreamDataBidiR: 1 << 20}
	c.peerMaxBidi, c.peerMaxData = 10, 1<<20
	c.peerCIDs = []peerCID{{seq: 0, cid: c.dcid}}
	return c
}

func TestKeyUpdate(t *testing.T) {
	secret := h("9ac312a7f877468ebe69422748ad00a15443f18203a07d6060f688f30f21632b")
	for _, suite := range []uint16{tls.TLS_AES_128_GCM_SHA256, tls.TLS_CHACHA20_POLY1305_SHA256} {
		c := testConn()
		app := c.spaces[spaceApp]
		app.recvKeys, _ = newKeys(suite, secret)
		app.sendKeys, _ = newKeys(suite, secret)
		c.recvNext = app.recvKeys.next()
		// The peer: sends to our source connection ID with the same secret.
		srv := testConn()
		srv.dcid = c.scid
		sapp := srv.spaces[spaceApp]
		sapp.sendKeys, _ = newKeys(suite, secret)
		ping := []byte{0x01, 0, 0, 0}
		now := time.Now()
		p0 := srv.seal(nil, sapp, 1, ping)
		p1 := srv.seal(nil, sapp, 1, ping) // delivered late
		sapp.sendKeys = sapp.sendKeys.next()
		srv.sendPhase = true
		p2 := srv.seal(nil, sapp, 1, ping)
		for i, p := range [][]byte{p0, p2, p1, p2} {
			c.handleDatagram(p, now)
			if c.err != nil {
				t.Fatalf("suite %x packet %d: %v", suite, i, c.err)
			}
		}
		if !c.recvPhase || !c.sendPhase || c.phaseStart != 2 {
			t.Fatalf("suite %x: key update not applied", suite)
		}
		if len(app.recvd) != 1 || app.recvd[0] != (span{0, 3}) {
			t.Fatalf("suite %x: received %v", suite, app.recvd)
		}
		// Our next packet must use the new keys and phase.
		out := c.buildDatagram(now)
		srv.scid = c.dcid
		sapp.recvKeys, _ = newKeys(suite, secret)
		sapp.recvKeys = sapp.recvKeys.next()
		srv.recvPhase = true
		srv.handleDatagram(out, now)
		if srv.err != nil || sapp.largestRecv != 0 {
			t.Fatalf("suite %x: reply not readable with updated keys (%v)", suite, srv.err)
		}
	}
}

// TestFramesNoPanic feeds random and mutated frame sequences to the parser.
func TestFramesNoPanic(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	seeds := [][]byte{
		h("02050000020101"), h("0a000568656c6c6f"), h("0f0340020568656c6c6f"), h("040300c8"),
		h("0503010a"), h("06000401020304"), h("1004"), h("110010"), h("1220"), h("1a0102030405060708"),
		h("18010008aabbccddeeff001100112233445566778899aabbccddeeff"), h("1900"), h("1e"), h("0700"),
		h("03050000020101000000"), h("0e03c000000000100000"),
	}
	for i := 0; i < 20000; i++ {
		c := testConn()
		app := c.spaces[spaceApp]
		for pn := uint64(0); pn < 8; pn++ {
			app.sent[pn] = &sentPacket{pn: pn, t: time.Now(), size: 100, ackEliciting: true, inFlight: true}
			app.ackElicitingInFlight++
			c.bytesInFlight += 100
		}
		app.nextPN = 8
		s := newStream(c, 0)
		c.streams[0], c.nextBidi = s, 1
		var p []byte
		for n := 1 + rng.IntN(4); n > 0; n-- {
			if rng.IntN(4) == 0 {
				f := make([]byte, 1+rng.IntN(24))
				for j := range f {
					f[j] = byte(rng.Uint32())
				}
				f[0] &= 0x1f
				p = append(p, f...)
				continue
			}
			f := append([]byte(nil), seeds[rng.IntN(len(seeds))]...)
			for m := rng.IntN(3); m > 0; m-- {
				f[rng.IntN(len(f))] = byte(rng.Uint32())
			}
			p = append(p, f...)
		}
		c.handleFrames(app, p, time.Now())
		if c.err == nil {
			c.buildDatagram(time.Now())
		}
		// The same bytes as a raw datagram, long and short header.
		c = testConn()
		c.spaces[spaceInitial].sendKeys, c.spaces[spaceInitial].recvKeys = initialKeys(c.dcid)
		for _, first := range []byte{0xc0, 0xf0, 0xe0, 0x40} {
			d := append([]byte{first, 0, 0, 0, byte(rng.IntN(2))}, p...)
			c.handleDatagram(d, time.Now())
			d = append([]byte{first, 0, 0, 0, 1, 8, 1, 2, 3, 4, 5, 6, 7, 8, byte(rng.IntN(3))}, p...)
			c.handleDatagram(d, time.Now())
		}
	}
}

// TestResetPastStreamLimit: a RESET_STREAM final size counts against the
// stream's flow control limit (RFC 9000 4.5), not only the connection's.
func TestResetPastStreamLimit(t *testing.T) {
	c := testConn()
	s := newStream(c, 0)
	c.streams[0], c.nextBidi = s, 1
	f := AppendVarint([]byte{0x04, 0x00, 0x00}, streamWindow+1)
	_, err := c.handleFrames(c.spaces[spaceApp], f, time.Now())
	var te *TransportError
	if !errors.As(err, &te) || te.Code != FlowControlError {
		t.Fatalf("got %v, want FLOW_CONTROL_ERROR", err)
	}
}

// TestRetireQueueBounded: NEW_CONNECTION_ID frames that each retire the
// previous ID must not queue more than maxRetireQueue RETIRE_CONNECTION_ID
// frames (RFC 9000 5.1.2 lets us close with CONNECTION_ID_LIMIT_ERROR).
func TestRetireQueueBounded(t *testing.T) {
	c := testConn()
	var p []byte
	for seq := uint64(1); seq <= 200; seq++ {
		p = append(p, 0x18)
		p = AppendVarint(p, seq)
		p = AppendVarint(p, seq)
		p = append(p, 1, byte(seq))
		p = append(p, make([]byte, 16)...)
	}
	_, err := c.handleFrames(c.spaces[spaceApp], p, time.Now())
	var te *TransportError
	if !errors.As(err, &te) || te.Code != ConnectionIDLimitError || len(c.retireQueue) > maxRetireQueue+1 {
		t.Fatalf("got %v with %d queued retirements", err, len(c.retireQueue))
	}
}
