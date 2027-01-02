package airplay

import (
	"bufio"
	"bytes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// receiver is a speaker as far as the tests need one. It pairs transiently,
// checks everything it is sent, and keeps the sound.
type receiver struct {
	t        *testing.T
	ln       net.Listener
	flags    uint64
	blocked  bool // it hears nothing from the sender but its requests, and waits
	refuse   int  // the status of pair-setup, if not 0
	model    string
	buf      bool         // it takes a buffered stream
	noBuf    bool         // but says no
	noAnchor int          // how many anchors it refuses
	swallow  int          // how many it takes without playing
	ptp      *ptpListener // as HomePods do on OS 27, it takes no other clock if set

	mu        sync.Mutex
	requests  []string // methods and paths
	volumes   []string
	flushes   []string
	flushedAt time.Time     // the last of them
	flushTime time.Duration // that it takes
	stream    map[string]any
	frames    map[uint32][]byte // PCM of a packet by its timestamp
	seqs      map[uint16]bool
	syncs     []syncInfo
	ptpSyncs  []ptpSyncInfo
	anchors   []anchorInfo
	bufFlush  []map[string]any
	arrived   map[uint32]time.Time
	clock     int // answers to time requests
	badClock  string
	usesPTP   bool
	peer      map[string]any
	eventOK   int
	conn      net.Conn // the current one
	data      net.Conn // of a buffered stream
	drop      map[uint16]bool
	lossy     bool // it loses every tenth packet once
	ctl       *net.UDPConn
}

// anchorInfo is a SETRATEANCHORTIME.
type anchorInfo struct {
	rate  int64
	frame uint32
	unix  int64 // ns
	clock int64
	at    time.Time
}

type ptpSyncInfo struct {
	b  [28]byte
	at time.Time
}

type syncInfo struct {
	first     bool
	heard     uint32 // the frame heard at ntp
	ntp       uint64
	sent      uint32
	arrivedAt time.Time
}

func newReceiver(t *testing.T) *receiver {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &receiver{t: t, ln: ln, frames: map[uint32][]byte{}, arrived: map[uint32]time.Time{}, seqs: map[uint16]bool{}, drop: map[uint16]bool{}}
	var wg group
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			r.mu.Lock()
			r.conn = c
			r.mu.Unlock()
			wg.Go(func() { r.serve(c) })
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		r.hangUp()
		wg.Wait()
	})
	return r
}

func (r *receiver) hangUp() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range []net.Conn{r.conn, r.data} {
		if c != nil {
			_ = c.Close()
		}
	}
}

func (r *receiver) device() Device {
	ap := r.ln.Addr().(*net.TCPAddr).AddrPort()
	d := Device{ID: "02:00:00:00:00:01", Name: "Test", Model: r.model, Addrs: []netip.Addr{ap.Addr()}, Port: ap.Port(), Features: featAudio | featCorePairing}
	if r.ptp != nil {
		d.Features |= featPTP
	}
	if r.buf {
		d.Features |= featBuffered
	}
	return d
}

// box is one direction of an encrypted connection.
type box struct {
	aead cipher.AEAD
	n    uint64
}

func newBox(secret []byte, salt, info string) *box {
	k, err := hkdf.Key(sha512.New, secret, []byte(salt), info, 32)
	if err != nil {
		panic(err)
	}
	a, err := chacha20poly1305.New(k)
	if err != nil {
		panic(err)
	}
	return &box{aead: a}
}

func (b *box) nonce() []byte {
	n := make([]byte, 12)
	binary.LittleEndian.PutUint64(n[4:], b.n)
	b.n++
	return n
}

func (b *box) seal(p []byte) []byte { // p of up to 1024 bytes
	size := binary.LittleEndian.AppendUint16(nil, uint16(len(p)))
	return b.aead.Seal(size, b.nonce(), p, size[:2:2])
}

// opener is a reader of what a box sealed.
type opener struct {
	r    io.Reader
	b    *box
	left []byte
}

func (o *opener) Read(p []byte) (int, error) {
	if len(o.left) == 0 {
		var size [2]byte
		if _, err := io.ReadFull(o.r, size[:]); err != nil {
			return 0, err
		}
		b := make([]byte, int(binary.LittleEndian.Uint16(size[:]))+16)
		if _, err := io.ReadFull(o.r, b); err != nil {
			return 0, err
		}
		plain, err := o.b.aead.Open(nil, o.b.nonce(), b, size[:])
		if err != nil {
			return 0, err
		}
		o.left = plain
	}
	n := copy(p, o.left)
	o.left = o.left[n:]
	return n, nil
}

func (r *receiver) serve(c net.Conn) {
	defer c.Close()
	var srp srpServer
	var out *box
	br := bufio.NewReader(c)
	udp := func() *net.UDPConn {
		u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			panic(err)
		}
		return u
	}
	port := func(u *net.UDPConn) int { return u.LocalAddr().(*net.UDPAddr).Port }
	var closers []io.Closer
	var wg group
	defer func() {
		for _, c := range closers {
			_ = c.Close()
		}
		wg.Wait()
	}()
	for {
		m, err := readMessage(br)
		if err != nil {
			return
		}
		f := strings.Fields(m.first)
		path := f[1]
		if strings.HasPrefix(path, "rtsp://") {
			path = ""
		}
		r.mu.Lock()
		r.requests = append(r.requests, strings.TrimSpace(f[0]+" "+path))
		r.mu.Unlock()
		if !strings.HasPrefix(m.header["user-agent"], "AirPlay/") {
			r.t.Errorf("User-Agent %q", m.header["user-agent"])
		}
		if len(m.header["dacp-id"]) != 16 || m.header["active-remote"] == "" || m.header["client-instance"] != m.header["dacp-id"] {
			r.t.Errorf("client headers %v", m.header)
		}
		code, body := 200, []byte(nil)
		var secret []byte
		answer := func(v any) {
			if body, err = plist.Marshal(v, plist.Binary); err != nil {
				panic(err)
			}
		}
		switch f[0] + " " + path {
		case "GET /info":
			answer(map[string]any{"statusFlags": int64(r.flags), "name": "Test"})
		case "POST /pair-setup":
			if r.refuse != 0 {
				code = r.refuse
				break
			}
			if m.header["x-apple-hkp"] != "4" {
				r.t.Errorf("X-Apple-HKP %q", m.header["x-apple-hkp"])
			}
			body, secret = srp.answer(m.body)
		case "SETUP ":
			var in map[string]any
			if _, err := plist.Unmarshal(m.body, &in); err != nil {
				r.t.Error(err)
				return
			}
			if in["streams"] == nil && r.ptp != nil {
				peer, _ := in["timingPeerInfo"].(map[string]any)
				if in["timingProtocol"] == "PTP" && peer == nil {
					r.t.Errorf("no timing peer in %v", in)
				}
				ev, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					panic(err)
				}
				closers = append(closers, ev)
				wg.Go(func() { r.events(ev, srp.key) })
				r.mu.Lock()
				r.usesPTP, r.peer = in["timingProtocol"] == "PTP", peer
				r.mu.Unlock()
				answer(map[string]any{"eventPort": int64(ev.Addr().(*net.TCPAddr).Port), "timingPort": int64(0)})
				break
			}
			if in["streams"] == nil {
				if in["timingProtocol"] != "NTP" {
					r.t.Errorf("timing %v", in["timingProtocol"])
				}
				if r.blocked {
					_, _ = br.Peek(1) // until the sender gives up
					return
				}
				ev, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					panic(err)
				}
				tm := udp()
				closers = append(closers, ev, tm)
				wg.Go(func() { r.events(ev, srp.key) })
				to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(in["timingPort"].(int64))}
				wg.Go(func() { r.askTime(tm, to) })
				// As HomePods do, answer only once the time is known.
				for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					var n int
					r.with(func() { n = r.clock })
					if n > 0 {
						break
					}
					if time.Now().After(end) {
						r.t.Error("no answer to the question for the time")
						break
					}
				}
				answer(map[string]any{"eventPort": int64(ev.Addr().(*net.TCPAddr).Port), "timingPort": int64(port(tm))})
				break
			}
			if r.ptp != nil && !r.usesPTP {
				_, _ = br.Peek(1) // no answer, ever
				return
			}
			st := in["streams"].([]any)[0].(map[string]any)
			data, ctl := udp(), udp()
			_ = data.SetReadBuffer(1 << 20)
			closers = append(closers, data, ctl)
			r.mu.Lock()
			r.stream, r.ctl = st, ctl
			r.mu.Unlock()
			aead, err := chacha20poly1305.New(st["shk"].([]byte))
			if err != nil {
				r.t.Error(err)
				return
			}
			if st["type"] == int64(typeBuffered) {
				if r.noBuf {
					code = 400
					break
				}
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					panic(err)
				}
				closers = append(closers, ln)
				wg.Go(func() { r.bufferedSound(ln, aead) })
				answer(map[string]any{"streams": []any{map[string]any{"type": int64(typeBuffered), "dataPort": int64(ln.Addr().(*net.TCPAddr).Port), "audioBufferSize": int64(8 << 20)}}})
				break
			}
			to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(st["controlPort"].(int64))}
			wg.Go(func() { r.sound(data, ctl, to, aead) })
			wg.Go(func() { r.control(ctl) })
			answer(map[string]any{"streams": []any{map[string]any{"type": int64(0x60), "dataPort": int64(port(data)), "controlPort": int64(port(ctl))}}})
		case "SETPEERSX ", "SETPEERS ":
			var in []any
			if _, err := plist.Unmarshal(m.body, &in); err != nil || len(in) != 2 {
				r.t.Errorf("peers %v, %v", in, err)
			}
		case "SETRATEANCHORTIME ":
			var in map[string]any
			if _, err := plist.Unmarshal(m.body, &in); err != nil {
				r.t.Error(err)
			}
			if r.noAnchor > 0 {
				r.noAnchor--
				code = 400
				break
			}
			a := anchorInfo{rate: in["rate"].(int64), at: time.Now()}
			if _, ok := in["networkTimeFlags"].(int64); a.rate == 1 && !ok { // as HomePods do
				code = 400
				break
			}
			if a.rate == 1 {
				a.frame, a.clock = uint32(in["rtpTime"].(int64)), in["networkTimeTimelineID"].(int64)
				frac := uint64(in["networkTimeFrac"].(int64))
				a.unix = in["networkTimeSecs"].(int64)*1e9 + int64((frac>>32)*1e9>>32)
			}
			if a.rate == 1 {
				if r.swallow--; r.swallow < 0 {
					r.flags |= flagPlaying
				}
			}
			r.with(func() { r.anchors = append(r.anchors, a) })
		case "FLUSHBUFFERED ":
			var in map[string]any
			if _, err := plist.Unmarshal(m.body, &in); err != nil {
				r.t.Error(err)
			}
			r.with(func() { r.bufFlush = append(r.bufFlush, in) })
		case "SET_PARAMETER ":
			r.mu.Lock()
			r.volumes = append(r.volumes, strings.TrimSpace(string(m.body)))
			r.mu.Unlock()
		case "FLUSH ":
			time.Sleep(r.flushTime)
			r.mu.Lock()
			r.flushes = append(r.flushes, m.header["rtp-info"])
			r.flushedAt = time.Now()
			r.mu.Unlock()
		case "RECORD ", "POST /feedback", "TEARDOWN ", "POST /pair-pin-start":
		default:
			r.t.Errorf("unexpected request %q", m.first)
			code = 404
		}
		resp := fmt.Appendf(nil, "RTSP/1.0 %d X\r\nCSeq: %s\r\nContent-Length: %d\r\n\r\n%s", code, m.header["cseq"], len(body), body)
		if out != nil {
			resp = out.seal(resp)
		}
		if _, err := c.Write(resp); err != nil {
			return
		}
		if secret != nil {
			out = newBox(secret, "Control-Salt", "Control-Read-Encryption-Key")
			br = bufio.NewReader(&opener{r: c, b: newBox(secret, "Control-Salt", "Control-Write-Encryption-Key")})
		}
		if f[0] == "TEARDOWN" {
			return
		}
	}
}

// events sends a request over the event connection and wants an OK.
func (r *receiver) events(ln net.Listener, secret []byte) {
	c, err := ln.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	out := newBox(secret, "Events-Salt", "Events-Write-Encryption-Key")
	br := bufio.NewReader(&opener{r: c, b: newBox(secret, "Events-Salt", "Events-Read-Encryption-Key")})
	_, _ = c.Write(out.seal([]byte("POST /command RTSP/1.0\r\nCSeq: 5\r\nContent-Length: 2\r\n\r\nhi")))
	m, err := readMessage(br)
	if err == nil && m.status() == 200 && m.header["cseq"] == "5" {
		r.mu.Lock()
		r.eventOK++
		r.mu.Unlock()
	}
	_, _ = br.ReadByte() // until it is closed
}

func fromNTP(v uint64) time.Time {
	return time.Unix(int64(v>>32)-2208988800, int64(v&0xffffffff)*1e9>>32)
}

// askTime asks for the time every 50 ms.
func (r *receiver) askTime(u *net.UDPConn, to *net.UDPAddr) {
	var b [64]byte
	for i := uint64(1); ; i++ {
		q := make([]byte, 32)
		q[0], q[1], q[3] = 0x80, 0xd2, 7
		binary.BigEndian.PutUint64(q[24:], i)
		if _, err := u.WriteToUDP(q, to); err != nil {
			return
		}
		_ = u.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		for {
			n, _, err := u.ReadFromUDP(b[:])
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					break
				}
				return
			}
			if n != 32 || b[1] != 0xd3 || binary.BigEndian.Uint64(b[8:]) != i {
				continue // openFirewall's
			}
			r.mu.Lock()
			r.clock++
			got := fromNTP(binary.BigEndian.Uint64(b[24:]))
			if d := time.Since(got).Abs(); d > 200*time.Millisecond {
				r.badClock = fmt.Sprint("the time is off by ", d)
			}
			r.mu.Unlock()
		}
	}
}

// control reads sync packets.
func (r *receiver) control(u *net.UDPConn) {
	var b [64]byte
	for {
		n, _, err := u.ReadFromUDP(b[:])
		if err != nil {
			return
		}
		if n == 28 && b[1] == 0xd7 {
			r.mu.Lock()
			r.ptpSyncs = append(r.ptpSyncs, ptpSyncInfo{[28]byte(b[:28]), time.Now()})
			r.mu.Unlock()
			continue
		}
		if n != 20 || b[1] != 0xd4 || b[0] != 0x80 && b[0] != 0x90 {
			r.t.Errorf("control packet % x", b[:n])
			continue
		}
		r.mu.Lock()
		r.syncs = append(r.syncs, syncInfo{b[0] == 0x90, binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint64(b[8:]), binary.BigEndian.Uint32(b[16:]), time.Now()})
		r.mu.Unlock()
	}
}

// sound decrypts and decodes, and asks for packets that it dropped.
func (r *receiver) sound(u, ctl *net.UDPConn, to *net.UDPAddr, aead cipher.AEAD) {
	var b [2048]byte
	for {
		n, _, err := u.ReadFromUDP(b[:])
		if err != nil {
			return
		}
		p := b[:n]
		nonce := append(make([]byte, 4), p[n-8:]...)
		plain, err := aead.Open(nil, nonce, p[12:n-8], p[4:12])
		if err != nil || p[0] != 0x80 || p[1]&0x7f != 0x60 {
			r.t.Errorf("sound packet % x: %v", p[:12], err)
			continue
		}
		seq := binary.BigEndian.Uint16(p[2:])
		r.mu.Lock()
		if r.lossy && seq%10 == 0 && !r.seqs[seq] && !r.drop[seq+1<<15] {
			r.drop[seq], r.drop[seq+1<<15] = true, true
		}
		if r.drop[seq] {
			delete(r.drop, seq)
			q := []byte{0x80, 0xd5, 0, 1, 0, 0, 0, 1}
			binary.BigEndian.PutUint16(q[4:], seq)
			_, _ = ctl.WriteToUDP(q, to)
		} else {
			r.seqs[seq] = true
			r.frames[binary.BigEndian.Uint32(p[4:])] = r.decode(plain)
			r.arrived[binary.BigEndian.Uint32(p[4:])] = time.Now()
		}
		r.mu.Unlock()
	}
}

// bufferedSound reads a buffered stream.
func (r *receiver) bufferedSound(ln net.Listener, aead cipher.AEAD) {
	c, err := ln.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	r.with(func() { r.data = c })
	br := bufio.NewReader(c)
	for {
		var size [2]byte
		if _, err := io.ReadFull(br, size[:]); err != nil {
			return
		}
		p := make([]byte, int(binary.BigEndian.Uint16(size[:]))-2)
		if _, err := io.ReadFull(br, p); err != nil {
			return
		}
		n := len(p)
		plain, err := aead.Open(nil, append(make([]byte, 4), p[n-8:]...), p[12:n-8], p[4:12])
		if err != nil || p[0] != 0x80 || binary.BigEndian.Uint32(p[8:]) != formatALAC {
			r.t.Errorf("sound packet % x: %v", p[:12], err)
			return
		}
		ts := binary.BigEndian.Uint32(p[4:])
		r.with(func() {
			r.frames[ts], r.arrived[ts] = r.decode(plain), time.Now()
			r.seqs[binary.BigEndian.Uint16(p[2:])] = true
		})
	}
}

// decode reads an uncompressed ALAC frame.
func (r *receiver) decode(b []byte) []byte {
	pos := 0
	get := func(bits int) (v uint32) {
		for range bits {
			v = v<<1 | uint32(b[pos/8]>>(7-pos%8)&1)
			pos++
		}
		return v
	}
	if v := get(3); v != 1 {
		r.t.Errorf("element %d", v)
	}
	get(16)
	if v := get(4); v != 0b1001 {
		r.t.Errorf("flags %b", v)
	}
	out := make([]byte, 0, packetFrames*frameBytes)
	for range get(32) * Channels {
		out = binary.LittleEndian.AppendUint16(out, uint16(get(16)))
	}
	if get(3) != 7 || (pos+7)/8 != len(b) {
		r.t.Errorf("the frame ends at bit %d of %d bytes", pos, len(b))
	}
	return out
}

func (r *receiver) with(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f()
}

// waitFor waits up to 5 s for f, which is called with r locked.
func (r *receiver) waitFor(what string, f func() bool) {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		ok := false
		r.with(func() { ok = f() })
		if ok {
			return
		}
	}
	r.t.Fatalf("waited too long for %s", what)
}

// srpServer is the speaker's half of transient pairing, with PIN 3939.
type srpServer struct {
	b, v, pub *big.Int
	salt, key []byte
}

func (s *srpServer) answer(msg []byte) (body, secret []byte) {
	n, _ := new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE45B3DC2007CB8A163BF0598DA48361C55D39A69163FA8FD24CF5F83655D23DCA3AD961C62F356208552BB9ED529077096966D670C354E4ABC9804F1746C08CA18217C32905E462E36CE3BE39E772C180E86039B2783A2EC07A28FB5C55DF06F4C52C9DE2BCBF6955817183995497CEA956AE515D2261898FA051015728E5A8AAAC42DAD33170D04507A33A85521ABDF1CBA64ECFB850458DBEF0A8AEA71575D060C7DB3970F85A6E1E4C7ABF5AE8CDB0933D71E8C94E04A25619DCEE3D2261AD2EE6BF12FFA06D98A0864D87602733EC86A64521F2B18177B200CBBE117577A615D6C770988C0BAD946E208E24FA074E5AB3143DB5BFCE0FD108E4B82D120A93AD2CAFFFFFFFFFFFFFFFF", 16)
	g := big.NewInt(5)
	hash := func(p ...[]byte) []byte { h := sha512.Sum512(bytes.Join(p, nil)); return h[:] }
	num := func(b []byte) *big.Int { return new(big.Int).SetBytes(b) }
	pad := func(v *big.Int) []byte { return v.FillBytes(make([]byte, 384)) }
	item := func(t byte, v []byte) (b []byte) {
		for len(v) > 255 {
			b = append(append(b, t, 255), v[:255]...)
			v = v[255:]
		}
		return append(append(b, t, byte(len(v))), v...)
	}
	in := map[byte][]byte{}
	for b := msg; len(b) > 1; b = b[2+int(b[1]):] {
		in[b[0]] = append(in[b[0]], b[2:2+int(b[1])]...)
	}
	if in[6][0] == 1 {
		s.salt = make([]byte, 16)
		r := make([]byte, 32)
		_, _ = rand.Read(s.salt)
		_, _ = rand.Read(r)
		s.b = num(r)
		s.v = new(big.Int).Exp(g, num(hash(s.salt, hash([]byte("Pair-Setup:3939")))), n)
		k := num(hash(n.Bytes(), pad(g)))
		s.pub = k.Mul(k, s.v).Add(k, new(big.Int).Exp(g, s.b, n)).Mod(k, n)
		return bytes.Join([][]byte{item(6, []byte{2}), item(2, s.salt), item(3, s.pub.Bytes())}, nil), nil
	}
	a := num(in[3])
	u := num(hash(pad(a), pad(s.pub)))
	x := new(big.Int).Exp(s.v, u, n)
	x.Exp(x.Mul(x, a).Mod(x, n), s.b, n)
	s.key = hash(x.Bytes())
	hn := hash(n.Bytes())
	subtle.XORBytes(hn, hn, hash(g.Bytes()))
	proof := hash(hn, hash([]byte("Pair-Setup")), s.salt, a.Bytes(), s.pub.Bytes(), s.key)
	if !bytes.Equal(proof, in[4]) {
		return bytes.Join([][]byte{item(6, []byte{4}), item(7, []byte{2})}, nil), nil
	}
	return bytes.Join([][]byte{item(6, []byte{4}), item(4, hash(pad(a), proof, s.key))}, nil), s.key
}
