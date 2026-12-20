// Package quic is a QUIC version 1 client (RFC 9000, 9001, 9002) built on
// the standard library's crypto/tls QUIC support.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package quic

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"math"
	"net"
	"sync"
	"time"
)

// Config tunes a connection. The zero value is usable.
type Config struct {
	// MaxIdleTimeout closes the connection after this much inactivity.
	// Default 30s.
	MaxIdleTimeout time.Duration
	// MaxIncomingUniStreams limits concurrent peer-initiated
	// unidirectional streams, counting those not yet accepted.
	// Default 100.
	MaxIncomingUniStreams uint64
	// MaxIncomingStreams limits concurrent peer-initiated bidirectional
	// streams. Default 0. Conn has no way to accept such streams yet and
	// treats one as a STREAM_STATE_ERROR, so leave it 0.
	MaxIncomingStreams uint64
}

// maxCloseReason bounds the reason phrase sent in CONNECTION_CLOSE so the
// frame always fits in one datagram.
const maxCloseReason = 512

// activeCIDLimit is the active_connection_id_limit we advertise;
// maxRetireQueue bounds RETIRE_CONNECTION_ID frames waiting to be sent.
const (
	activeCIDLimit = 4
	maxRetireQueue = 64
)

const (
	spaceInitial = iota
	spaceHandshake
	spaceApp
)

type pnSpace struct {
	id                   int
	nextPN               uint64
	sent                 map[uint64]*sentPacket
	largestAcked         int64
	lossTime             time.Time
	lastAckEliciting     time.Time
	ackElicitingInFlight int
	probes               int

	recvd           rangeSet
	recvFloor       uint64 // packets below this are treated as duplicates
	largestRecv     int64
	largestRecvTime time.Time
	ackPending      bool
	unackedElicit   int
	ackDeadline     time.Time

	cryptoSend  []byte
	cryptoNext  uint64
	cryptoLost  []span
	cryptoAcked rangeSet
	cryptoRecv  []chunk
	cryptoOff   uint64

	sendKeys, recvKeys *keys
	discarded          bool
}

func newSpace(id int) *pnSpace {
	return &pnSpace{id: id, sent: map[uint64]*sentPacket{}, largestAcked: -1, largestRecv: -1}
}

type peerCID struct {
	seq   uint64
	cid   []byte
	token []byte
}

// Conn is a client QUIC connection. Its methods are safe for concurrent
// use; each Stream follows its own rules (see Stream).
type Conn struct {
	mu  sync.Mutex
	pc  net.Conn
	cfg Config
	tls *tls.QUICConn

	spaces [3]*pnSpace
	scid   []byte
	dcid   []byte
	odcid  []byte
	token  []byte

	gotServerPacket bool
	gotRetry        bool
	retrySCID       []byte
	peer            *transportParams

	handshakeComplete bool
	confirmed         bool
	handshakeCh       chan struct{}

	sendPhase   bool
	recvPhase   bool
	recvPrev    *keys
	recvNext    *keys
	phaseStart  uint64
	peerCIDs    []peerCID
	dcidSeq     uint64
	retirePrior uint64 // largest Retire Prior To received
	retireQueue []uint64
	resetTokens [][]byte
	pathResp    [][8]byte

	streams         map[uint64]*Stream
	nextBidi        uint64
	nextUni         uint64
	peerMaxBidi     uint64
	peerMaxUni      uint64
	streamsNotify   chan struct{}
	incomingUni     uint64 // count opened by peer
	incomingUniDone uint64
	maxIncomingUni  uint64
	acceptQ         []*Stream
	acceptNotify    chan struct{}

	recvData          uint64
	readData          uint64
	recvMaxData       uint64
	maxDataPending    bool
	maxStreamsPending bool
	peerMaxData       uint64
	sentData          uint64

	rtt                  rttState
	ptoCount             int
	cwnd                 int
	ssthresh             int
	bytesInFlight        int
	recoveryStart        time.Time
	lastAckEliciting     time.Time
	lastAckElicitingSent time.Time

	idleTimeout   time.Duration
	lastActivity  time.Time
	elicitedSince bool

	closeFrame []byte // CONNECTION_CLOSE to send
	closeApp   bool
	err        error
	closed     chan struct{}
	wake       chan struct{}
	rcv        chan []byte
	loopDone   chan struct{}
}

// Dial performs a QUIC handshake over pc, a connected UDP socket, and
// returns once the handshake is complete. tlsConf must set ServerName (or
// InsecureSkipVerify) and NextProtos. A nil pc or a nil tlsConf makes
// Dial return a descriptive error instead of panicking.
//
// Dial takes ownership of pc: the returned Conn closes it, and Dial
// closes it itself when it returns an error. If ctx's deadline passes
// first, the error is ErrHandshakeTimeout, which also matches
// context.DeadlineExceeded; if ctx is cancelled, it matches
// context.Canceled.
func Dial(ctx context.Context, pc net.Conn, tlsConf *tls.Config, cfg *Config) (*Conn, error) {
	if pc == nil {
		return nil, errors.New("quic: Dial with a nil net.Conn")
	}
	if tlsConf == nil {
		pc.Close()
		return nil, errNilTLSConfig
	}
	c := &Conn{pc: pc, handshakeCh: make(chan struct{}), closed: make(chan struct{}),
		wake: make(chan struct{}, 1), rcv: make(chan []byte, 128), loopDone: make(chan struct{}),
		streams: map[uint64]*Stream{}, streamsNotify: make(chan struct{}, 1), acceptNotify: make(chan struct{}, 1)}
	if cfg != nil {
		c.cfg = *cfg
	}
	if c.cfg.MaxIdleTimeout == 0 {
		c.cfg.MaxIdleTimeout = 30 * time.Second
	}
	if c.cfg.MaxIncomingUniStreams == 0 {
		c.cfg.MaxIncomingUniStreams = 100
	}
	for i := range c.spaces {
		c.spaces[i] = newSpace(i)
	}
	c.scid = make([]byte, 8)
	c.odcid = make([]byte, 8)
	rand.Read(c.scid)
	rand.Read(c.odcid)
	c.dcid = c.odcid
	ck, sk := initialKeys(c.odcid)
	c.spaces[spaceInitial].sendKeys, c.spaces[spaceInitial].recvKeys = ck, sk
	c.rtt.init()
	c.cwnd, c.ssthresh = initialCwnd, math.MaxInt
	c.recvMaxData = connWindow
	c.maxIncomingUni = c.cfg.MaxIncomingUniStreams
	c.idleTimeout = c.cfg.MaxIdleTimeout

	conf := tlsConf.Clone()
	conf.MinVersion = tls.VersionTLS13
	conf.ClientSessionCache = nil
	c.tls = tls.QUICClient(&tls.QUICConfig{TLSConfig: conf})
	tp := &transportParams{
		maxIdleTimeout:     c.cfg.MaxIdleTimeout,
		maxUDPPayload:      65527,
		initialMaxData:     connWindow,
		maxStreamDataBidiL: streamWindow,
		maxStreamDataBidiR: streamWindow,
		maxStreamDataUni:   streamWindow,
		maxStreamsBidi:     c.cfg.MaxIncomingStreams,
		maxStreamsUni:      c.cfg.MaxIncomingUniStreams,
		activeCIDLimit:     activeCIDLimit,
		initialSCID:        c.scid,
	}
	c.tls.SetTransportParameters(tp.marshalClient())
	c.mu.Lock()
	err := c.tls.Start(context.Background())
	if err == nil {
		err = c.processTLS()
	}
	c.mu.Unlock()
	if err != nil {
		c.tls.Close()
		pc.Close()
		return nil, err
	}
	go c.readLoop()
	go c.run()
	select {
	case <-c.handshakeCh:
		return c, nil
	case <-c.closed:
		c.mu.Lock()
		err := c.err
		c.mu.Unlock()
		return nil, err
	case <-ctx.Done():
		err := ctx.Err()
		if errors.Is(err, context.DeadlineExceeded) {
			err = ErrHandshakeTimeout // matches context.DeadlineExceeded too
		}
		c.CloseWithError(0, "")
		return nil, err
	}
}

// processTLS drains crypto/tls events. Called with c.mu held.
func (c *Conn) processTLS() error {
	for {
		e := c.tls.NextEvent()
		switch e.Kind {
		case tls.QUICNoEvent:
			return nil
		case tls.QUICSetReadSecret, tls.QUICSetWriteSecret:
			k, err := newKeys(e.Suite, append([]byte(nil), e.Data...))
			if err != nil {
				return err
			}
			sp := c.spaceFor(e.Level)
			if sp == nil {
				return errors.New("quic: unexpected encryption level")
			}
			if e.Kind == tls.QUICSetReadSecret {
				sp.recvKeys = k
				if sp.id == spaceApp {
					c.recvNext = k.next()
				}
			} else {
				sp.sendKeys = k
			}
		case tls.QUICWriteData:
			if sp := c.spaceFor(e.Level); sp != nil {
				sp.cryptoSend = append(sp.cryptoSend, e.Data...)
			}
		case tls.QUICTransportParameters:
			if err := c.setPeerParams(e.Data); err != nil {
				return err
			}
		case tls.QUICHandshakeDone:
			if !c.handshakeComplete {
				c.handshakeComplete = true
				close(c.handshakeCh)
			}
		}
	}
}

func (c *Conn) spaceFor(l tls.QUICEncryptionLevel) *pnSpace {
	switch l {
	case tls.QUICEncryptionLevelInitial:
		return c.spaces[spaceInitial]
	case tls.QUICEncryptionLevelHandshake:
		return c.spaces[spaceHandshake]
	case tls.QUICEncryptionLevelApplication:
		return c.spaces[spaceApp]
	}
	return nil
}

func (c *Conn) setPeerParams(b []byte) error {
	p, err := parseParams(b)
	if err != nil {
		return &TransportError{Code: TransportParameterError, Reason: err.Error()}
	}
	bad := func(r string) error { return &TransportError{Code: TransportParameterError, Reason: r} }
	if !p.hasOriginalDCID || !bytes.Equal(p.originalDCID, c.odcid) {
		return bad("original_destination_connection_id mismatch")
	}
	if !p.hasInitialSCID || !bytes.Equal(p.initialSCID, c.dcid) {
		return bad("initial_source_connection_id mismatch")
	}
	if c.gotRetry != p.hasRetrySCID || (c.gotRetry && !bytes.Equal(p.retrySCID, c.retrySCID)) {
		return bad("retry_source_connection_id mismatch")
	}
	c.peer = p
	c.peerMaxData = p.initialMaxData
	c.peerMaxBidi = p.maxStreamsBidi
	c.peerMaxUni = p.maxStreamsUni
	if p.maxIdleTimeout > 0 && p.maxIdleTimeout < c.idleTimeout {
		c.idleTimeout = p.maxIdleTimeout
	}
	if p.statelessReset != nil {
		c.resetTokens = append(c.resetTokens, p.statelessReset)
	}
	c.peerCIDs = append(c.peerCIDs, peerCID{seq: 0, cid: c.dcid, token: p.statelessReset})
	return nil
}

func (c *Conn) readLoop() {
	for {
		buf := make([]byte, 65536)
		n, err := c.pc.Read(buf)
		if err != nil {
			select {
			case <-c.closed:
			default:
				c.mu.Lock()
				c.closeLocked(&net.OpError{Op: "read", Net: "udp", Addr: c.pc.RemoteAddr(), Err: unwrapOp(err)}, false)
				c.mu.Unlock()
			}
			return
		}
		select {
		case c.rcv <- buf[:n]:
		case <-c.closed:
			return
		}
	}
}

func unwrapOp(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) {
		return oe.Err
	}
	return err
}

func (c *Conn) kick() { signal(c.wake) }

func (c *Conn) run() {
	defer close(c.loopDone)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		c.mu.Lock()
		if c.err != nil {
			c.mu.Unlock()
			return
		}
		now := time.Now()
		c.sendPackets(now)
		d := c.nextTimeout(now)
		c.mu.Unlock()
		timer.Reset(max(time.Until(d), 0))
		select {
		case b := <-c.rcv:
			c.mu.Lock()
			now = time.Now()
			c.handleDatagram(b, now)
			for i := 0; i < 32 && c.err == nil; i++ {
				select {
				case b = <-c.rcv:
					c.handleDatagram(b, now)
					continue
				default:
				}
				break
			}
			c.mu.Unlock()
		case <-c.wake:
		case <-timer.C:
			c.mu.Lock()
			c.onTimer(time.Now())
			c.mu.Unlock()
		case <-c.closed:
			return
		}
	}
}

func (c *Conn) nextTimeout(now time.Time) time.Time {
	d := c.lastActivity.Add(c.idleWindow())
	if c.lastActivity.IsZero() {
		d = now.Add(c.idleWindow())
	}
	if t, sp := c.lossTimer(now); sp != nil && t.Before(d) {
		d = t
	}
	if a := c.spaces[spaceApp]; a.ackPending && !a.ackDeadline.IsZero() && a.ackDeadline.Before(d) {
		d = a.ackDeadline
	}
	return d
}

func (c *Conn) idleWindow() time.Duration {
	return max(c.idleTimeout, 3*c.rtt.pto())
}

func (c *Conn) onTimer(now time.Time) {
	if c.err != nil {
		return
	}
	if !c.lastActivity.IsZero() && !now.Before(c.lastActivity.Add(c.idleWindow())) {
		c.closeLocked(ErrIdleTimeout, false)
		return
	}
	c.onLossTimer(now)
}

// closeLocked tears the connection down. If send is set, a CONNECTION_CLOSE
// built from c.closeFrame is sent first.
func (c *Conn) closeLocked(err error, send bool) {
	if c.err != nil {
		return
	}
	if send {
		c.sendClose()
	}
	c.err = err
	close(c.closed)
	for _, s := range c.streams {
		signal(s.rnotify)
		signal(s.wnotify)
	}
	c.tls.Close()
	c.pc.Close()
}

func (c *Conn) closeWithTransportError(e *TransportError) {
	reason := e.Reason
	if len(reason) > maxCloseReason {
		reason = reason[:maxCloseReason] // must fit one datagram
	}
	f := AppendVarint(nil, 0x1c)
	f = AppendVarint(f, e.Code)
	f = AppendVarint(f, 0)
	f = AppendVarint(f, uint64(len(reason)))
	f = append(f, reason...)
	c.closeFrame = f
	c.closeLocked(e, true)
}

// Close closes the connection with no error (CloseWithError(NoError, "")).
// It makes Conn an io.Closer.
func (c *Conn) Close() error { return c.CloseWithError(NoError, "") }

// CloseWithError closes the connection with an application error code.
func (c *Conn) CloseWithError(code uint64, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil
	}
	if c.handshakeComplete {
		wire := reason
		if len(wire) > maxCloseReason {
			wire = wire[:maxCloseReason] // must fit one datagram
		}
		f := AppendVarint(nil, 0x1d)
		f = AppendVarint(f, code)
		f = AppendVarint(f, uint64(len(wire)))
		c.closeFrame = append(f, wire...)
		c.closeApp = true
	} else {
		f := AppendVarint(nil, 0x1c)
		f = AppendVarint(f, ApplicationErrorCode)
		c.closeFrame = append(AppendVarint(f, 0), 0)
	}
	c.closeLocked(&ApplicationError{Code: code, Reason: reason}, true)
	return nil
}

// Done is closed when the connection is closed.
func (c *Conn) Done() <-chan struct{} { return c.closed }

// Err returns why the connection closed, or nil.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// ConnectionState returns the TLS state.
func (c *Conn) ConnectionState() tls.ConnectionState { return c.tls.ConnectionState() }

// LocalAddr returns the local UDP address.
func (c *Conn) LocalAddr() net.Addr { return c.pc.LocalAddr() }

// RemoteAddr returns the peer's UDP address.
func (c *Conn) RemoteAddr() net.Addr { return c.pc.RemoteAddr() }

// OpenStream opens a bidirectional stream, waiting for stream credit.
func (c *Conn) OpenStream(ctx context.Context) (*Stream, error) { return c.open(ctx, false) }

// OpenUniStream opens a unidirectional stream, waiting for stream credit.
func (c *Conn) OpenUniStream(ctx context.Context) (*Stream, error) { return c.open(ctx, true) }

func (c *Conn) open(ctx context.Context, uni bool) (*Stream, error) {
	for {
		c.mu.Lock()
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return nil, err
		}
		next, limit := &c.nextBidi, c.peerMaxBidi
		typ := uint64(0)
		if uni {
			next, limit, typ = &c.nextUni, c.peerMaxUni, 2
		}
		if *next < limit {
			s := newStream(c, *next*4+typ)
			*next++
			c.streams[s.id] = s
			c.mu.Unlock()
			signal(c.streamsNotify) // let another waiter recheck the limit
			return s, nil
		}
		c.mu.Unlock()
		select {
		case <-c.streamsNotify:
		case <-c.closed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// AcceptUniStream waits for the peer to open a unidirectional stream.
func (c *Conn) AcceptUniStream(ctx context.Context) (*Stream, error) {
	for {
		c.mu.Lock()
		if len(c.acceptQ) > 0 {
			s := c.acceptQ[0]
			c.acceptQ[0] = nil
			c.acceptQ = c.acceptQ[1:]
			more := len(c.acceptQ) > 0
			s.accepted = true
			pending := false
			if s.removed {
				c.incomingUniFinished()
				pending = c.maxStreamsPending
			}
			c.mu.Unlock()
			if more {
				signal(c.acceptNotify)
			}
			if pending {
				c.kick()
			}
			return s, nil
		}
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return nil, err
		}
		c.mu.Unlock()
		select {
		case <-c.acceptNotify:
		case <-c.closed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// onConsumed updates flow control after the application consumed n bytes.
func (c *Conn) onConsumed(s *Stream, n uint64) {
	c.readData += n
	if c.recvMaxData-c.readData < connWindow/2 {
		c.recvMaxData = c.readData + connWindow
		c.maxDataPending = true
	}
	if s.finalSize < 0 && !s.readCancel && s.recvMax-s.readOff < streamWindow/2 {
		s.recvMax = s.readOff + streamWindow
		s.msdPending = true
	}
	if n > 0 {
		c.kick()
	}
}

// maybeRemove forgets a stream once both directions are finished.
func (c *Conn) maybeRemove(s *Stream) {
	if s.removed || !s.recvDone() || !(s.sendDone() || !s.send) || s.resetPending || s.stopPending {
		return
	}
	s.removed = true
	delete(c.streams, s.id)
	if s.id&3 == 3 && s.accepted {
		c.incomingUniFinished()
	}
}

// incomingUniFinished gives back the credit of a peer-initiated
// unidirectional stream. A stream counts against the limit until it is
// both finished and accepted, so streams the peer resets before
// AcceptUniStream cannot pile up in acceptQ (#359).
func (c *Conn) incomingUniFinished() {
	c.incomingUniDone++
	if c.maxIncomingUni-c.incomingUniDone < c.cfg.MaxIncomingUniStreams/2 {
		c.maxIncomingUni = c.incomingUniDone + c.cfg.MaxIncomingUniStreams
		c.maxStreamsPending = true
	}
}

// getStream finds or (for peer-initiated streams) creates a stream. It
// returns nil for streams that were already closed.
// peerSends is true for frames about data the peer sends (STREAM,
// RESET_STREAM) and false for frames about data we send.
func (c *Conn) getStream(id uint64, peerSends bool) (*Stream, error) {
	if s := c.streams[id]; s != nil {
		return s, nil
	}
	num := id / 4
	if id&1 == 0 { // local
		next := c.nextBidi
		if id&2 != 0 {
			next = c.nextUni
		}
		if num >= next {
			return nil, &TransportError{Code: StreamStateError, Reason: "frame for unopened stream"}
		}
		return nil, nil
	}
	if id&2 == 0 {
		if num >= c.cfg.MaxIncomingStreams {
			return nil, &TransportError{Code: StreamLimitError}
		}
		return nil, &TransportError{Code: StreamStateError, Reason: "unexpected bidirectional stream"}
	}
	if !peerSends {
		return nil, &TransportError{Code: StreamStateError, Reason: "frame about sending on a receive-only stream"}
	}
	if num >= c.maxIncomingUni {
		return nil, &TransportError{Code: StreamLimitError}
	}
	if num < c.incomingUni {
		return nil, nil
	}
	var s *Stream
	for c.incomingUni <= num {
		s = newStream(c, c.incomingUni*4+3)
		c.incomingUni++
		c.streams[s.id] = s
		c.acceptQ = append(c.acceptQ, s)
	}
	signal(c.acceptNotify)
	return s, nil
}
