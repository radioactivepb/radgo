// Package dtls implements DTLS 1.2 (RFC 6347) clients and servers on the
// standard library's cryptography, with the extensions WebRTC needs:
// use_srtp (RFC 5764) with keying material export (RFC 5705), extended
// master secret (RFC 7627, required by default), ALPN and mutual
// certificate authentication.
//
// The API follows crypto/tls: wrap a datagram net.Conn (one Read returns
// one datagram, as from net.DialUDP or an ICE connection) with Client or
// Server, then Read and Write application data. Each Write sends one
// record; each Read returns one record's data. As with a UDP socket, a
// Read into a buffer smaller than the record drops the rest of it, so
// read into a buffer of at least 16384 bytes, or the largest message the
// application protocol allows.
//
// Keep a Read running (or call Read regularly) after the handshake even if
// the application only sends: Read is what answers the peer's
// retransmitted final flight when this side's Finished was lost, and what
// notices alerts.
//
//	conn := dtls.Client(udpConn, &dtls.Config{
//		Certificates:       []tls.Certificate{cert},
//		InsecureSkipVerify: true, // WebRTC: verify the SDP fingerprint instead
//		VerifyPeerCertificate: checkFingerprint,
//		SRTPProtectionProfiles: []dtls.SRTPProtectionProfile{dtls.SRTP_AEAD_AES_128_GCM},
//	})
//	if err := conn.Handshake(); err != nil { /* ... */ }
//
// Supported: ECDHE key exchange over X25519, P-256 and P-384; AES-GCM and
// ChaCha20-Poly1305 cipher suites; ECDSA, Ed25519 and RSA (PKCS #1 v1.5
// and PSS) certificates. Not supported: session resumption, renegotiation
// (refused), PSK suites, CBC suites, DTLS 1.0 and DTLS 1.3.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Checked against Pion DTLS and OpenSSL, and
// reviewed closely.
package dtls

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// SRTPProtectionProfile is a DTLS-SRTP protection profile (RFC 5764).
type SRTPProtectionProfile uint16

// SRTP protection profiles.
const (
	SRTP_AES128_CM_HMAC_SHA1_80 SRTPProtectionProfile = 0x0001
	SRTP_AES128_CM_HMAC_SHA1_32 SRTPProtectionProfile = 0x0002
	SRTP_AEAD_AES_128_GCM       SRTPProtectionProfile = 0x0007
	SRTP_AEAD_AES_256_GCM       SRTPProtectionProfile = 0x0008
)

// Config configures a DTLS endpoint. Fields have the meaning of the
// crypto/tls.Config fields of the same name.
type Config struct {
	// Certificates holds the local certificate chain and key. A server
	// needs one; a client needs one if the server requests it (WebRTC
	// always does). The key must be a crypto.Signer: ECDSA, Ed25519 or RSA.
	Certificates []tls.Certificate
	// ClientAuth is the server's client certificate policy.
	ClientAuth tls.ClientAuthType
	// RootCAs verifies server chains; nil uses the system pool.
	RootCAs *x509.CertPool
	// ClientCAs verifies client chains when ClientAuth asks for it.
	ClientCAs *x509.CertPool
	// ServerName is checked against the server certificate and sent as
	// SNI when it is a host name.
	ServerName string
	// InsecureSkipVerify disables chain and name verification. Use it with
	// VerifyPeerCertificate to pin self-signed certificates (WebRTC).
	InsecureSkipVerify bool
	// VerifyPeerCertificate, if set, is called after normal verification
	// (or instead of it with InsecureSkipVerify) with the peer's raw chain.
	// An error ends the handshake. As in crypto/tls, rawCerts may be empty
	// on a server whose ClientAuth is RequestClientCert or
	// VerifyClientCertIfGiven: the client then sent no certificate.
	VerifyPeerCertificate func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error
	// CipherSuites lists acceptable suites in preference order; nil or
	// empty uses all supported suites (AES-128-GCM first). IDs this package
	// does not support are dropped, so a list with none left cannot
	// negotiate.
	CipherSuites []uint16
	// CurvePreferences lists ECDHE groups in preference order; nil means
	// X25519, P-256, P-384. Other groups in the list are ignored.
	CurvePreferences []tls.CurveID
	// SRTPProtectionProfiles enables use_srtp with these profiles in
	// preference order.
	SRTPProtectionProfiles []SRTPProtectionProfile
	// NextProtos lists ALPN protocols.
	NextProtos []string
	// MTU bounds the size of handshake datagrams (default 1200).
	MTU int
	// RetransmitInterval is the initial flight retransmission timeout
	// (default 1 s, doubled after each loss up to 60 s).
	RetransmitInterval time.Duration
	// InsecureSkipHelloVerify makes a server skip the HelloVerifyRequest
	// cookie exchange. The cookie protects against address spoofing, so
	// only skip it when the transport already does (ICE does).
	InsecureSkipHelloVerify bool
	// AllowLegacyMasterSecret accepts peers without the extended master
	// secret extension (RFC 7627). Off by default: without it the session
	// is open to triple handshake attacks.
	AllowLegacyMasterSecret bool
	// Rand is the source of randomness; nil uses crypto/rand.
	Rand io.Reader
	// Time returns the current time for certificate checks; nil uses
	// time.Now.
	Time func() time.Time
}

func (c *Config) mtu() int {
	if c.MTU > 0 {
		return c.MTU
	}
	return 1200
}

func (c *Config) rand() io.Reader {
	if c.Rand != nil {
		return c.Rand
	}
	return rand.Reader
}

func (c *Config) time() time.Time {
	if c.Time != nil {
		return c.Time()
	}
	return time.Now()
}

func (c *Config) suites() []uint16 {
	if len(c.CipherSuites) > 0 {
		// Unsupported IDs are dropped, so a peer can never select a suite
		// this package has no implementation for.
		var ids []uint16
		for _, id := range c.CipherSuites {
			if suiteByID(id) != nil {
				ids = append(ids, id)
			}
		}
		return ids
	}
	ids := make([]uint16, len(cipherSuites))
	for i, s := range cipherSuites {
		ids[i] = s.id
	}
	return ids
}

func (c *Config) groups() []uint16 {
	if len(c.CurvePreferences) == 0 {
		return []uint16{groupX25519, groupP256, groupP384}
	}
	var out []uint16
	for _, g := range c.CurvePreferences {
		switch uint16(g) {
		case groupX25519, groupP256, groupP384:
			out = append(out, uint16(g))
		}
	}
	return out
}

// Alert is a DTLS alert received from or sent to the peer.
type Alert struct {
	Fatal       bool
	Description uint8
	// Local is true when this side sent the alert.
	Local bool

	cause error
}

// Error returns the error message.
func (a *Alert) Error() string {
	who := "remote"
	if a.Local {
		who = "local"
	}
	if a.cause != nil {
		return fmt.Sprintf("dtls: %s alert: %s: %v", who, alertText(a.Description), a.cause)
	}
	return fmt.Sprintf("dtls: %s alert: %s", who, alertText(a.Description))
}

// Unwrap returns the local error that led to the alert, if there is one:
// for example the x509 error when the peer's certificate did not verify,
// or the error VerifyPeerCertificate returned.
func (a *Alert) Unwrap() error { return a.cause }

// Alert descriptions.
const (
	alertCloseNotify            = 0
	alertUnexpectedMessage      = 10
	alertBadRecordMAC           = 20
	alertHandshakeFailure       = 40
	alertBadCertificate         = 42
	alertUnsupportedCertificate = 43
	alertCertificateExpired     = 45
	alertCertificateUnknown     = 46
	alertIllegalParameter       = 47
	alertUnknownCA              = 48
	alertDecodeError            = 50
	alertDecryptError           = 51
	alertProtocolVersion        = 70
	alertInsufficientSecurity   = 71
	alertInternalError          = 80
	alertNoRenegotiation        = 100
	alertUnsupportedExtension   = 110
	alertNoApplicationProtocol  = 120
)

func alertText(d uint8) string {
	switch d {
	case alertCloseNotify:
		return "close notify"
	case alertUnexpectedMessage:
		return "unexpected message"
	case alertBadRecordMAC:
		return "bad record MAC"
	case alertHandshakeFailure:
		return "handshake failure"
	case alertBadCertificate:
		return "bad certificate"
	case alertUnsupportedCertificate:
		return "unsupported certificate"
	case alertCertificateExpired:
		return "certificate expired"
	case alertCertificateUnknown:
		return "certificate unknown"
	case alertIllegalParameter:
		return "illegal parameter"
	case alertUnknownCA:
		return "unknown certificate authority"
	case alertDecodeError:
		return "decode error"
	case alertDecryptError:
		return "decrypt error"
	case alertProtocolVersion:
		return "protocol version"
	case alertInsufficientSecurity:
		return "insufficient security"
	case alertInternalError:
		return "internal error"
	case alertNoRenegotiation:
		return "no renegotiation"
	case alertUnsupportedExtension:
		return "unsupported extension"
	case alertNoApplicationProtocol:
		return "no application protocol"
	}
	return fmt.Sprintf("alert(%d)", d)
}

// ErrTooLarge is returned by Write for data that does not fit one record.
var ErrTooLarge = errors.New("dtls: write exceeds the maximum record size")

// ErrHandshakeTimeout is returned by the handshake when a flight got no
// answer after every retransmission (about four minutes with the default
// RetransmitInterval). Use HandshakeContext or a deadline to give up
// sooner.
var ErrHandshakeTimeout = errors.New("dtls: handshake timed out")

// ConnectionState describes a completed handshake.
type ConnectionState struct {
	Version     uint16 // 0xfefd
	CipherSuite uint16
	// PeerCertificates is the peer's chain, leaf first.
	PeerCertificates []*x509.Certificate
	// VerifiedChains is set when chain verification ran.
	VerifiedChains [][]*x509.Certificate
	// SRTPProtectionProfile is the negotiated profile, or 0.
	SRTPProtectionProfile SRTPProtectionProfile
	// NegotiatedProtocol is the ALPN result.
	NegotiatedProtocol string
	// ExtendedMasterSecret reports RFC 7627 use.
	ExtendedMasterSecret bool

	ekm func(label string, context []byte, length int) ([]byte, error)
}

// ExportKeyingMaterial derives keying material (RFC 5705), for example
// label "EXTRACTOR-dtls_srtp" with nil context for SRTP keys.
func (cs *ConnectionState) ExportKeyingMaterial(label string, context []byte, length int) ([]byte, error) {
	if cs.ekm == nil {
		return nil, errors.New("dtls: handshake not complete")
	}
	return cs.ekm(label, context, length)
}

// outgoing is one element of a flight.
type outgoing struct {
	epoch uint16
	ccs   bool
	msg   *handshakeMessage
}

type fragBuf struct {
	typ   byte
	epoch uint16
	body  []byte
	have  []bool
	left  int
}

const maxHandshakeMessage = 1 << 17

// Conn is a DTLS connection.
type Conn struct {
	conn     net.Conn
	cfg      *Config
	isClient bool

	hsMu       sync.Mutex
	hsDone     bool
	hsErr      error
	closeAfter bool

	// write state
	wmu         sync.Mutex
	writeEpoch  uint16
	writeSeq    [2]uint64
	writeCipher *cipherState
	closed      bool

	// read state, used by the handshake and by Read (under rmu)
	rmu        sync.Mutex
	readCipher *cipherState
	replay     [2]replayWindow
	recvBuf    []byte
	pending    []byte // undecoded records left in the current datagram
	appData    [][]byte
	readErr    error
	peerClosed bool

	// handshake state
	sendSeq    uint16
	recvSeq    uint16
	frags      map[uint16]*fragBuf
	ready      []*handshakeMessage
	transcript []byte
	flight     []outgoing
	rto        time.Duration
	rtoAt      time.Time
	lastResend time.Time
	retries    int
	ccsSeen    bool
	suite      *cipherSuite
	ms         []byte
	clientRand []byte
	serverRand []byte
	state      ConnectionState
	hsCtx      context.Context

	// The caller's read deadline. The handshake moves the underlying
	// connection's read deadline for its retransmission timer, so it keeps
	// the caller's here, honours it and puts it back afterwards.
	dlMu     sync.Mutex
	userRead time.Time
}

// Client returns a client-side DTLS connection over conn. The handshake
// runs on the first Read or Write, or explicitly with Handshake.
func Client(conn net.Conn, cfg *Config) *Conn { return newConn(conn, cfg, true) }

// Server returns a server-side DTLS connection over conn.
func Server(conn net.Conn, cfg *Config) *Conn { return newConn(conn, cfg, false) }

func newConn(conn net.Conn, cfg *Config, client bool) *Conn {
	if cfg == nil {
		cfg = &Config{}
	}
	return &Conn{conn: conn, cfg: cfg, isClient: client, frags: make(map[uint16]*fragBuf), recvBuf: make([]byte, 65536)}
}

// Handshake runs the handshake if it has not run yet.
func (c *Conn) Handshake() error { return c.HandshakeContext(context.Background()) }

// HandshakeContext runs the handshake, giving up when ctx is done.
func (c *Conn) HandshakeContext(ctx context.Context) error {
	c.hsMu.Lock()
	defer c.hsMu.Unlock()
	if c.hsDone || c.hsErr != nil {
		return c.hsErr
	}
	c.rmu.Lock()
	defer c.rmu.Unlock()
	c.dlMu.Lock()
	c.hsCtx = ctx
	c.dlMu.Unlock()
	stop := context.AfterFunc(ctx, func() {
		c.dlMu.Lock()
		if c.hsCtx != nil { // still handshaking: wake its read
			c.conn.SetReadDeadline(time.Unix(1, 0))
		}
		c.dlMu.Unlock()
	})
	var err error
	if c.isClient {
		err = c.clientHandshake()
	} else {
		err = c.serverHandshake()
	}
	stop()
	c.dlMu.Lock()
	c.hsCtx = nil
	c.conn.SetReadDeadline(c.userRead)
	c.dlMu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		var a *Alert
		if !errors.As(err, &a) {
			c.sendAlert(alertFor(err))
		} else if a.Local {
			c.sendAlert(a.Description)
		}
		c.hsErr = err
		return err
	}
	c.hsDone = true
	return nil
}

func alertFor(err error) uint8 {
	var a *Alert
	switch {
	case errors.As(err, &a):
		return a.Description
	case errors.Is(err, errDecode):
		return alertDecodeError
	case errors.Is(err, errDecrypt):
		return alertBadRecordMAC
	}
	return alertHandshakeFailure
}

func localAlert(d uint8) *Alert { return &Alert{Fatal: true, Description: d, Local: true} }

func localAlertCause(d uint8, cause error) *Alert {
	return &Alert{Fatal: true, Description: d, Local: true, cause: cause}
}

// ConnectionState returns the negotiated parameters.
func (c *Conn) ConnectionState() ConnectionState {
	c.hsMu.Lock()
	defer c.hsMu.Unlock()
	return c.state
}

// writeRecord protects and sends one record built from typ and payload in
// the current write epoch.
func (c *Conn) appendRecord(dst []byte, epoch uint16, typ byte, payload []byte) []byte {
	seq := c.writeSeq[epoch]
	c.writeSeq[epoch]++
	es := uint64(epoch)<<48 | seq
	if epoch == 0 {
		dst = appendRecordHeader(dst, typ, versionDTLS12, 0, seq, len(payload))
		return append(dst, payload...)
	}
	start := len(dst)
	dst = appendRecordHeader(dst, typ, versionDTLS12, epoch, seq, 0)
	dst = c.writeCipher.seal(dst, es, typ, payload)
	binary.BigEndian.PutUint16(dst[start+11:], uint16(len(dst)-start-recordHeaderLen))
	return dst
}

// sendFlight records f as the last flight and transmits it.
func (c *Conn) sendFlight(f []outgoing) error {
	c.flight = f
	c.retries = 0
	if c.rto == 0 {
		c.rto = c.cfg.RetransmitInterval
		if c.rto <= 0 {
			c.rto = time.Second
		}
	}
	c.rtoAt = time.Now().Add(c.rto)
	return c.transmitFlight()
}

// transmitFlight packs the current flight into datagrams of at most MTU
// bytes, fragmenting handshake messages as needed.
func (c *Conn) transmitFlight() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	mtu := c.cfg.mtu()
	var dgram []byte
	flush := func() error {
		if len(dgram) == 0 {
			return nil
		}
		_, err := c.conn.Write(dgram)
		dgram = nil
		return err
	}
	for _, o := range c.flight {
		overhead := recordHeaderLen
		if o.epoch == 1 {
			overhead += c.writeCipher.overhead()
		}
		if o.ccs {
			if len(dgram)+overhead+1 > mtu {
				if err := flush(); err != nil {
					return err
				}
			}
			dgram = c.appendRecord(dgram, o.epoch, typeChangeCipherSpec, []byte{1})
			continue
		}
		body := o.msg.body
		off := 0
		for first := true; first || off < len(body); first = false {
			room := mtu - len(dgram) - overhead - handshakeHeaderLen
			if room < 64 && len(dgram) > 0 {
				if err := flush(); err != nil {
					return err
				}
				room = mtu - overhead - handshakeHeaderLen
			}
			if room < 1 {
				room = 1
			}
			n := min(room, len(body)-off)
			frag := make([]byte, 0, handshakeHeaderLen+n)
			frag = append(frag, o.msg.typ)
			frag = appendU24(frag, len(body))
			frag = binary.BigEndian.AppendUint16(frag, o.msg.seq)
			frag = appendU24(frag, off)
			frag = appendU24(frag, n)
			frag = append(frag, body[off:off+n]...)
			dgram = c.appendRecord(dgram, o.epoch, typeHandshake, frag)
			off += n
		}
	}
	return flush()
}

// queueMessage builds a handshake message with the next message_seq and
// adds it to the transcript.
func (c *Conn) newMessage(typ byte, body []byte) *handshakeMessage {
	m := &handshakeMessage{typ: typ, seq: c.sendSeq, body: body}
	c.sendSeq++
	c.transcript = append(c.transcript, m.raw()...)
	return m
}

// nextMessage returns the next handshake message in order, reading
// datagrams and retransmitting the last flight on timeout.
func (c *Conn) nextMessage() (*handshakeMessage, error) {
	for {
		if len(c.ready) > 0 {
			m := c.ready[0]
			c.ready = c.ready[1:]
			// Finished is the only handshake message protected by the new
			// keys, and it must be (RFC 6347 section 4.1).
			if (m.typ == hsFinished) != (m.epoch == 1) {
				return nil, localAlert(alertUnexpectedMessage)
			}
			return m, nil
		}
		if c.readErr != nil {
			return nil, c.readErr
		}
		if len(c.pending) > 0 && c.readCipher != nil {
			// Records protected with keys we have only just derived, such
			// as a Finished that shared a datagram with ClientKeyExchange.
			p := c.pending
			c.pending = nil
			if err := c.processRecords(p); err != nil {
				return nil, err
			}
			continue
		}
		if err := c.readDatagram(true); err != nil {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() || c.hsCtx.Err() != nil {
				return nil, err
			}
			now := time.Now()
			c.dlMu.Lock()
			u := c.userRead
			c.dlMu.Unlock()
			if !u.IsZero() && !now.Before(u) {
				return nil, err // the caller's read deadline
			}
			if len(c.flight) > 0 && !now.Before(c.rtoAt) {
				if c.retries >= 8 {
					return nil, ErrHandshakeTimeout
				}
				c.retries++
				c.rto = min(2*c.rto, 60*time.Second)
				c.rtoAt = now.Add(c.rto)
				if err := c.transmitFlight(); err != nil {
					return nil, err
				}
			}
			// Otherwise SetReadDeadline woke us to pick up a new deadline.
			continue
		}
	}
}

// readDatagram reads one datagram and processes all records in it. During
// the handshake it honours the retransmission timer.
func (c *Conn) readDatagram(handshaking bool) error {
	if handshaking {
		dl := time.Time{}
		if len(c.flight) > 0 {
			dl = c.rtoAt
		}
		c.dlMu.Lock()
		if u := c.userRead; !u.IsZero() && (dl.IsZero() || u.Before(dl)) {
			dl = u
		}
		c.conn.SetReadDeadline(dl)
		c.dlMu.Unlock()
		// Checked after setting the deadline so a cancellation that races
		// with it is never lost (the AfterFunc sets a past deadline).
		if err := c.hsCtx.Err(); err != nil {
			return err
		}
	}
	n, err := c.conn.Read(c.recvBuf)
	if err != nil {
		return err
	}
	return c.processRecords(c.recvBuf[:n])
}

// processRecords handles every record in one datagram. Malformed or
// unauthenticated records are dropped silently (RFC 6347 section 4.1.2.7).
func (c *Conn) processRecords(b []byte) error {
	for len(b) > 0 {
		h, ok := parseRecordHeader(b)
		if !ok || recordHeaderLen+h.length > len(b) {
			return nil
		}
		rec := b[:recordHeaderLen+h.length]
		payload := rec[recordHeaderLen:]
		b = b[recordHeaderLen+h.length:]
		if h.version != versionDTLS12 && h.version != versionDTLS10 {
			continue
		}
		if h.epoch > 1 {
			continue
		}
		if h.epoch == 1 {
			if c.readCipher == nil {
				// Keys not derived yet: the handshake messages before
				// this record will produce them. Keep the rest of the
				// datagram for then (the peer retransmits otherwise).
				if !c.hsDone {
					c.pending = append([]byte(nil), rec...)
					c.pending = append(c.pending, b...)
				}
				return nil
			}
			if !c.replay[1].check(h.seq) {
				continue
			}
			pt, err := c.readCipher.open(uint64(h.epoch)<<48|h.seq, h.typ, h.version, payload)
			if err != nil {
				continue
			}
			c.replay[1].accept(h.seq)
			payload = pt
		} else if h.typ == typeApplicationData {
			continue // never accept unprotected application data
		}
		if len(payload) > maxRecordPlaintext {
			continue
		}
		if err := c.processRecord(h, payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) processRecord(h recordHeader, p []byte) error {
	switch h.typ {
	case typeChangeCipherSpec:
		if len(p) == 1 && p[0] == 1 {
			c.ccsSeen = true
		}
	case typeAlert:
		if len(p) != 2 {
			return nil
		}
		if h.epoch == 0 && c.hsDone {
			// Unauthenticated alert after the handshake, close_notify
			// included: anyone who can send us a datagram could have
			// written it, so it must not end the connection.
			return nil
		}
		if p[0] == 2 || p[1] != alertCloseNotify {
			c.readErr = &Alert{Fatal: p[0] == 2, Description: p[1]}
			return c.readErr
		}
		c.peerClosed = true
		c.readErr = io.EOF
		return io.EOF
	case typeApplicationData:
		// Data that arrives before the handshake finishes is queued; Read
		// returns it only once the peer's Finished has been verified.
		// Until then the queue is bounded and further records are
		// dropped, as DTLS allows (#365).
		if !c.hsDone && len(c.appData) >= maxEarlyAppData {
			return nil
		}
		c.appData = append(c.appData, append([]byte(nil), p...))
	case typeHandshake:
		return c.processHandshake(h, p)
	}
	return nil
}

// maxEarlyAppData is how many application data records are kept while
// the handshake is unfinished (at most 512 KiB).
const maxEarlyAppData = 32

func (c *Conn) processHandshake(h recordHeader, p []byte) error {
	for len(p) > 0 {
		r := reader{b: p}
		typ := r.u8()
		length := r.u24()
		seq := r.u16()
		off := r.u24()
		flen := r.u24()
		frag := r.bytes(flen)
		if r.bad || length > maxHandshakeMessage || off+flen > length {
			return nil
		}
		p = r.b
		if c.hsDone {
			// After the handshake the only valid handshake traffic is a
			// retransmission of the peer's final flight (our Finished was
			// lost), or a renegotiation attempt. Both are acted on only
			// when they arrive protected (the peer's Finished is, and so
			// is a real renegotiation): a plaintext record can come from
			// anyone, and answering one with no_renegotiation would let
			// a spoofed datagram make the real peer drop the connection.
			if h.epoch == 0 {
				continue
			}
			if seq < c.recvSeq {
				c.maybeResend()
			} else if typ == hsHelloRequest || typ == hsClientHello {
				c.sendAlertWarning(alertNoRenegotiation)
			}
			continue
		}
		if seq < c.recvSeq {
			c.maybeResend()
			continue
		}
		if seq > c.recvSeq+16 {
			continue
		}
		fb := c.frags[seq]
		if fb == nil {
			fb = &fragBuf{typ: typ, epoch: h.epoch, body: make([]byte, length), have: make([]bool, length), left: length}
			c.frags[seq] = fb
		}
		if fb.typ != typ || fb.epoch != h.epoch || len(fb.body) != length {
			return localAlert(alertIllegalParameter)
		}
		for i := 0; i < flen; i++ {
			if !fb.have[off+i] {
				fb.have[off+i] = true
				fb.body[off+i] = frag[i]
				fb.left--
			}
		}
		for {
			fb := c.frags[c.recvSeq]
			if fb == nil || fb.left > 0 {
				break
			}
			delete(c.frags, c.recvSeq)
			c.ready = append(c.ready, &handshakeMessage{typ: fb.typ, seq: c.recvSeq, body: fb.body, epoch: fb.epoch})
			c.recvSeq++
		}
	}
	return nil
}

// maybeResend retransmits the last flight when the peer repeats a flight,
// at most once per 100 ms (RFC 6347 section 4.2.4 leaves the heuristic to
// the implementation).
func (c *Conn) maybeResend() {
	if len(c.flight) == 0 || time.Since(c.lastResend) < 100*time.Millisecond {
		return
	}
	c.lastResend = time.Now()
	c.transmitFlight()
}

func (c *Conn) sendAlert(desc uint8) {
	c.sendAlertLevel(2, desc)
}

func (c *Conn) sendAlertWarning(desc uint8) {
	c.sendAlertLevel(1, desc)
}

func (c *Conn) sendAlertLevel(level, desc uint8) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return
	}
	b := c.appendRecord(nil, c.writeEpoch, typeAlert, []byte{level, desc})
	c.conn.Write(b)
}

// Read reads the data of one application data record. It returns io.EOF
// after the peer sends close_notify.
func (c *Conn) Read(p []byte) (int, error) {
	if err := c.Handshake(); err != nil {
		return 0, err
	}
	c.rmu.Lock()
	defer c.rmu.Unlock()
	for len(c.appData) == 0 {
		if c.readErr != nil {
			return 0, c.readErr
		}
		if err := c.readDatagram(false); err != nil {
			if c.readErr == nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					return 0, err
				}
				c.readErr = err
			}
			return 0, err
		}
	}
	d := c.appData[0]
	c.appData = c.appData[1:]
	n := copy(p, d)
	return n, nil
}

// Write sends p as one application data record.
func (c *Conn) Write(p []byte) (int, error) {
	if err := c.Handshake(); err != nil {
		return 0, err
	}
	if len(p) > maxRecordPlaintext {
		return 0, ErrTooLarge
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	if c.writeSeq[1] >= 1<<48-1 {
		return 0, errors.New("dtls: sequence numbers exhausted")
	}
	b := c.appendRecord(make([]byte, 0, recordHeaderLen+len(p)+32), 1, typeApplicationData, p)
	if _, err := c.conn.Write(b); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close sends close_notify (if the handshake completed) and closes the
// underlying connection.
func (c *Conn) Close() error {
	c.wmu.Lock()
	if c.closed {
		c.wmu.Unlock()
		return nil
	}
	if c.writeEpoch == 1 {
		b := c.appendRecord(nil, 1, typeAlert, []byte{1, alertCloseNotify})
		c.conn.Write(b)
	}
	c.closed = true
	c.wmu.Unlock()
	return c.conn.Close()
}

// LocalAddr returns the underlying connection's local address.
func (c *Conn) LocalAddr() net.Addr { return c.conn.LocalAddr() }

// RemoteAddr returns the underlying connection's remote address.
func (c *Conn) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

// SetDeadline sets the read and write deadlines. See SetReadDeadline for
// how the read deadline applies to the handshake.
func (c *Conn) SetDeadline(t time.Time) error {
	if err := c.conn.SetWriteDeadline(t); err != nil {
		return err
	}
	return c.SetReadDeadline(t)
}

// SetReadDeadline sets the read deadline. A handshake that is still
// running when the deadline passes fails with a timeout error, and like
// every handshake error that is final for the connection (as in
// crypto/tls). A deadline set before the handshake also applies to the
// Read that started it.
func (c *Conn) SetReadDeadline(t time.Time) error {
	c.dlMu.Lock()
	defer c.dlMu.Unlock()
	c.userRead = t
	if c.hsCtx != nil {
		// A handshake is reading. Wake it so that it picks the new
		// deadline up; it sets the real one before its next read.
		return c.conn.SetReadDeadline(time.Unix(1, 0))
	}
	return c.conn.SetReadDeadline(t)
}

// SetWriteDeadline sets the write deadline on the underlying connection.
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }

// establishKeys derives the key block and installs the epoch 1 ciphers.
func (c *Conn) establishKeys() error {
	s := c.suite
	n := 2*s.keyLen + 2*s.ivLen
	kb := keyBlock(s.hash, c.ms, c.clientRand, c.serverRand, n)
	ck, sk := kb[:s.keyLen], kb[s.keyLen:2*s.keyLen]
	civ, siv := kb[2*s.keyLen:2*s.keyLen+s.ivLen], kb[2*s.keyLen+s.ivLen:]
	cs, err := newCipherState(s, ck, civ)
	if err != nil {
		return err
	}
	ss, err := newCipherState(s, sk, siv)
	if err != nil {
		return err
	}
	if c.isClient {
		c.writeCipher, c.readCipher = cs, ss
	} else {
		c.writeCipher, c.readCipher = ss, cs
	}
	return nil
}

func (c *Conn) transcriptHash() []byte {
	h := c.suite.hash()
	h.Write(c.transcript)
	return h.Sum(nil)
}

func (c *Conn) finishState() {
	ms := append([]byte(nil), c.ms...)
	cr := append([]byte(nil), c.clientRand...)
	sr := append([]byte(nil), c.serverRand...)
	hf := c.suite.hash
	c.state.Version = versionDTLS12
	c.state.CipherSuite = c.suite.id
	c.state.ekm = func(label string, context []byte, length int) ([]byte, error) {
		switch label {
		case "client finished", "server finished", "master secret", "key expansion", "extended master secret":
			return nil, errors.New("dtls: reserved exporter label")
		}
		if length < 0 {
			return nil, errors.New("dtls: negative exporter length")
		}
		seed := append(append([]byte(nil), cr...), sr...)
		if context != nil {
			if len(context) >= 1<<16 {
				return nil, errors.New("dtls: exporter context too long")
			}
			seed = binary.BigEndian.AppendUint16(seed, uint16(len(context)))
			seed = append(seed, context...)
		}
		return prf(hf, ms, label, seed, length), nil
	}
}
