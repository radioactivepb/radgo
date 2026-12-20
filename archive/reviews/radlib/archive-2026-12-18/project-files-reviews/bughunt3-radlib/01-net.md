# Bug hunt findings: net/ (radlib-go main @ 25ea1cab, worktree ~/work/wt-1)

Tests are in `zz_bughunt_test.go` files in the package directories of ~/work/wt-1.

### net/ssh: hashed known_hosts entries are matched case-sensitively, so a MITM key is reported as "unknown" instead of "mismatch"
- Package/file:line: net/ssh/knownhosts.go:117-131 (`khEntry.matches`, `matchHashed`)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: Plain patterns are compared after `strings.ToLower` on both sides, but `matchHashed(p, host)` HMACs the host as given. OpenSSH lowercases the host name before hashing, so for a host written in any other case ("Example.COM", or a name a user typed) a hashed entry never matches: `Check` returns `*KeyUnknownError` for the right key and also for an attacker's key, where the plain entry gives `*KeyMismatchError`. A caller doing the usual trust-on-first-use (accept and record on KeyUnknownError, refuse on KeyMismatchError) silently accepts a man-in-the-middle key for every host stored hashed (the default `HashKnownHosts yes` on Debian/Ubuntu).
- Repro: `go test -count=1 -run TestBughuntHashedKnownHostsCase ./net/ssh/`
  ```go
  func TestBughuntHashedKnownHostsCase(t *testing.T) {
  	good, _, _ := ed25519.GenerateKey(rand.Reader)
  	evil, _, _ := ed25519.GenerateKey(rand.Reader)
  	gk, _ := NewPublicKey(good)
  	ek, _ := NewPublicKey(evil)
  	salt := []byte("0123456789abcdefghij")
  	m := hmac.New(sha1.New, salt)
  	m.Write([]byte("example.com"))
  	pat := "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(m.Sum(nil))
  	plain := filepath.Join(t.TempDir(), "plain")
  	hashed := filepath.Join(t.TempDir(), "hashed")
  	os.WriteFile(plain, []byte(KnownHostsLine("example.com", 22, gk)+"\n"), 0o600)
  	os.WriteFile(hashed, []byte(pat+" "+MarshalAuthorizedKey(gk)+"\n"), 0o600)
  	pk, _ := LoadKnownHosts(plain)
  	hk, _ := LoadKnownHosts(hashed)
  	errPlain := pk.Check("Example.COM", 22, ek)
  	errHashed := hk.Check("Example.COM", 22, ek)
  	var mm *KeyMismatchError
  	if !errors.As(errPlain, &mm) {
  		t.Fatalf("plain: %v", errPlain)
  	}
  	if !errors.As(errHashed, &mm) {
  		t.Errorf("hashed entry: got %v (%T), want KeyMismatchError as for the plain entry", errHashed, errHashed)
  	}
  	if err := hk.Check("Example.COM", 22, gk); err != nil {
  		t.Errorf("hashed entry, correct key, mixed-case host: %v", err)
  	}
  }
  ```
  Output:
  ```
  zz_bughunt_test.go:38: hashed entry: got ssh: no host key for Example.COM in known_hosts (*ssh.KeyUnknownError), want KeyMismatchError as for the plain entry
  zz_bughunt_test.go:41: hashed entry, correct key, mixed-case host: ssh: no host key for Example.COM in known_hosts
  ```
- Suggested fix: lowercase the host once in `Keys`/`Check` (as OpenSSH does) before both the hashed and the wildcard match.

### net/stun: concurrent Client.Close panics (close of closed channel)
- Package/file:line: net/stun/client.go:168-176
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: `Close` does a non-atomic check-then-close (`select { case <-c.done: return nil; default: }; close(c.done)`). Two goroutines calling Close at once both pass the select and the second `close` panics. The doc says Close "is safe to call more than once" and the type is otherwise used from several goroutines (Do is concurrent-safe through the Transactor).
- Repro: `go test -count=1 -run TestBughuntClientConcurrentClose ./net/stun/`
  ```go
  func TestBughuntClientConcurrentClose(t *testing.T) {
  	for i := 0; i < 2000; i++ {
  		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
  		if err != nil {
  			t.Skip(err)
  		}
  		c := NewClient(conn)
  		var wg sync.WaitGroup
  		start := make(chan struct{})
  		for j := 0; j < 4; j++ {
  			wg.Add(1)
  			go func() { defer wg.Done(); <-start; c.Close() }()
  		}
  		close(start)
  		wg.Wait()
  		conn.Close()
  	}
  }
  ```
  Output (race-dependent; panicked in 2 of 4 runs here): `panic: close of closed channel ... net/stun.(*Client).Close ... client.go:174`
- Suggested fix: guard with a `sync.Once` (closeOnce) or a mutex.

### net/stun: Client swallows its reader's error; Do/Bind after Close or after a socket error waits out the whole timeout
- Package/file:line: net/stun/client.go:133-162 (`c.err` is written at line 143 and never read; `Do` never checks `c.done`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: The reader goroutine stores the socket error in `c.err` and exits, but nothing ever reads `c.err`, and `Do` does not look at `c.done`. Once the reader has stopped (Close, or the owner closing/erroring the socket), every `Do`/`Bind` retransmits into the void and returns only when ctx ends or after the full Rc/Rm schedule (about 39.5 s with defaults) with `ErrTimeout`/ctx error, hiding the real error. (`c.err` is also written from the reader goroutine without synchronization, so reading it later would need a lock.)
- Repro: `go test -count=1 -run TestBughuntClientReaderErrorSwallowed ./net/stun/`
  ```go
  func TestBughuntClientReaderErrorSwallowed(t *testing.T) {
  	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
  	if err != nil {
  		t.Skip(err)
  	}
  	srv, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
  	defer srv.Close()
  	go Serve(srv)
  	c := NewClient(conn)
  	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
  	defer cancel()
  	if _, err := c.Bind(ctx, srv.LocalAddr()); err != nil {
  		t.Fatal(err)
  	}
  	c.Close()
  	start := time.Now()
  	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
  	defer cancel2()
  	_, err = c.Bind(ctx2, srv.LocalAddr())
  	if d := time.Since(start); d > time.Second {
  		t.Errorf("Bind after Close took %v and returned %v; want a prompt error", d, err)
  	}
  }
  ```
  Output (failed in 4 of 5 runs; it passes when the response is read before the past read deadline takes effect): `Bind after Close took 3.001266076s and returned context deadline exceeded; want a prompt error`
- Suggested fix: have `Do` select on `c.done` (and a reader-exited channel) and return a stored, mutex-protected reader error (or `net.ErrClosed` after Close).

### net/http3: Transport.conn panics "assignment to entry in nil map" when CloseIdleConnections runs while a request waits on a dial
- Package/file:line: net/http3/transport.go:212-236 (`Transport.conn`), with `CloseIdleConnections` at 182-194
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: `conn` initialises `t.conns` only at the top. A request that finds an existing entry unlocks `t.mu` and waits on `e.ready`; if `CloseIdleConnections` runs meanwhile it sets `t.conns = nil`. When the waited-on dial fails (or the pooled connection turns out unusable, e.g. after GOAWAY), the waiter re-locks and falls through to `t.conns[key] = e` on the nil map, which panics and takes down the process (the panic is on the caller's RoundTrip goroutine, inside net/http.Client).
- Repro: `go test -count=1 -run TestBughuntCloseIdleDuringDialPanics ./net/http3/`
  ```go
  func TestBughuntCloseIdleDuringDialPanics(t *testing.T) {
  	release := make(chan struct{})
  	dialing := make(chan struct{}, 4)
  	tr := &Transport{dialConn: func(ctx context.Context, serverName, addr string) (h3Conn, error) {
  		dialing <- struct{}{}
  		<-release
  		return nil, errors.New("dial failed")
  	}}
  	req := func() error {
  		r, _ := http.NewRequest("GET", "https://example.com/", nil)
  		_, err := tr.RoundTrip(r)
  		return err
  	}
  	done := make(chan any, 2)
  	run := func() { defer func() { done <- recover() }(); req() }
  	go run()
  	<-dialing // first request is dialing
  	go run()  // second request finds the entry and waits on e.ready
  	time.Sleep(100 * time.Millisecond)
  	closed := make(chan struct{})
  	go func() { tr.CloseIdleConnections(); close(closed) }()
  	time.Sleep(100 * time.Millisecond) // t.conns is now nil
  	close(release)
  	for i := 0; i < 2; i++ {
  		select {
  		case p := <-done:
  			if p != nil {
  				t.Fatalf("panic: %v", p)
  			}
  		case <-dialing:
  			i--
  		case <-time.After(5 * time.Second):
  			t.Fatal("timeout")
  		}
  	}
  	<-closed
  }
  ```
  Output: `zz_bughunt_test.go:43: panic: assignment to entry in nil map`
- Suggested fix: after re-acquiring `t.mu` in the "entry unusable" branch, re-check `if t.conns == nil { t.conns = map[string]*connEntry{} }` (or make CloseIdleConnections replace the map with an empty one instead of nil).

### net/quic: peer max_idle_timeout overflows time.Duration and can wrap to a sub-millisecond idle timeout
- Package/file:line: net/quic/params.go:113-114 (`p.maxIdleTimeout = time.Duration(num()) * time.Millisecond`), used in conn.go:331-333 (`setPeerParams`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: max_idle_timeout is a varint up to 2^62-1 milliseconds; multiplying by 1e6 overflows int64. Values that wrap negative are ignored, but some wrap to a small positive Duration, and `setPeerParams` adopts any positive value smaller than ours. A server that advertises a huge timeout to mean "effectively none" (e.g. 18446744073710 ms) makes the client's idle timeout 448 µs, so `idleWindow()` collapses to 3*PTO and the connection is closed with ErrIdleTimeout after about a second of quiet.
- Repro: `go test -count=1 -run TestBughuntMaxIdleTimeoutOverflow ./net/quic/`
  ```go
  func TestBughuntMaxIdleTimeoutOverflow(t *testing.T) {
  	const ms = 18446744073710 // about 584 million years
  	b := appendParam(nil, tpMaxIdleTimeout, ms)
  	p, err := parseParams(b)
  	if err != nil {
  		t.Skip(err)
  	}
  	if p.maxIdleTimeout > 0 && p.maxIdleTimeout < time.Second {
  		t.Errorf("max_idle_timeout of %d ms parsed as %v", uint64(ms), p.maxIdleTimeout)
  	}
  }
  ```
  Output: `max_idle_timeout of 18446744073710 ms parsed as 448.384µs`
- Suggested fix: clamp before converting, e.g. `if v > uint64(math.MaxInt64/int64(time.Millisecond)) { v = ... }` (treat anything that large as "no limit from the peer").

### net/dnsmsg: QueryEDNS with padBlock above 65531 writes a wrong OPT RDLEN (malformed query)
- Package/file:line: net/dnsmsg/dnsmsg.go:325-331
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: `pad` can be up to padBlock-1, but RDLEN and the padding option length are written as `uint16(4+pad)` / `uint16(pad)` while `pad` zero bytes are appended. For padBlock > 65531 (or any value that makes the message exceed 65535 bytes) the length fields wrap and the query is malformed instead of being rejected.
- Repro: `go test -count=1 -run TestBughuntQueryEDNSLargePadBlock ./net/dnsmsg/`
  ```go
  func TestBughuntQueryEDNSLargePadBlock(t *testing.T) {
  	q, err := QueryEDNS(1, "example.com", TypeA, 4096, 70000)
  	if err != nil {
  		return // rejecting is fine
  	}
  	for i := 12; i+11 <= len(q); i++ {
  		if q[i] == 0 && binary.BigEndian.Uint16(q[i+1:]) == TypeOPT {
  			rdlen := int(binary.BigEndian.Uint16(q[i+9:]))
  			if got := len(q) - (i + 11); got != rdlen {
  				t.Fatalf("OPT RDLEN says %d bytes, message carries %d (len(q)=%d)", rdlen, got, len(q))
  			}
  			return
  		}
  	}
  	t.Fatal("no OPT record")
  }
  ```
  Output: `OPT RDLEN says 4424 bytes, message carries 69960 (len(q)=70000)`
- Suggested fix: return an error when `4+pad > 0xffff` or the final length exceeds 65535 (or cap padBlock, e.g. at 468 as RFC 8467 suggests for responses).

### net/ssh: Channel.Write of a slice whose length is a multiple of 2^32 loops forever sending empty CHANNEL_DATA
- Package/file:line: net/ssh/client.go:806 (`m := min(uint32(len(p)), ch.rwin, ch.rmax, chanMaxPacket)`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: On 64-bit platforms `uint32(len(p))` truncates. For len(p) = k*2^32 it is 0, so `m` is 0, `p` never shrinks and the loop sends zero-length CHANNEL_DATA packets as fast as the connection takes them, forever (it ignores ctx too, since the window never runs out). Lengths just above a multiple of 2^32 instead send a few bytes per iteration. Large writes (an mmapped file, a big buffer passed to io.Copy via a custom writer path) are realistic on 64-bit.
- Repro: `go test -count=1 -run TestBughuntWrite4GiBLoops ./net/ssh/` (uses `unsafe.Slice` over a 16-byte buffer so nothing is allocated; only `p[:0]` is ever touched)
  ```go
  func TestBughuntWrite4GiBLoops(t *testing.T) {
  	if strconv.IntSize < 64 {
  		t.Skip("64-bit only")
  	}
  	c1, c2 := net.Pipe()
  	defer c2.Close()
  	var packets atomic.Int64
  	go func() {
  		var b [4096]byte
  		for {
  			if _, err := c2.Read(b[:]); err != nil {
  				return
  			}
  			packets.Add(1)
  		}
  	}()
  	cl := &Client{t: &transport{conn: c1, wc: plainCipher{}}, chans: map[uint32]*Channel{}}
  	ch := &Channel{c: cl, rwin: 1 << 20, rmax: 1 << 15, opened: true}
  	ch.cond = sync.NewCond(&ch.mu)
  	small := make([]byte, 16)
  	huge := unsafe.Slice(&small[0], 1<<32) // never read: only p[:0] is used
  	done := make(chan struct{})
  	go func() { ch.Write(huge); close(done) }()
  	select {
  	case <-done:
  		t.Skip("returned")
  	case <-time.After(500 * time.Millisecond):
  	}
  	c1.Close()
  	<-done
  	t.Errorf("Write of 1<<32 bytes still running after 500ms; %d writes of empty CHANNEL_DATA sent", packets.Load())
  }
  ```
  Output: `Write of 1<<32 bytes still running after 500ms; 318549 writes of empty CHANNEL_DATA sent`
- Suggested fix: compute in int/uint64 first, e.g. `m := uint32(min(uint64(len(p)), uint64(ch.rwin), uint64(ch.rmax), chanMaxPacket))`.

### net/turn: WriteTo of more than 65535 bytes wraps the ChannelData / DATA length; over TCP/TLS the rest of the payload is parsed by the server as further frames
- Package/file:line: net/turn/turn.go:620-634 (`binary.BigEndian.PutUint16(b[2:], uint16(len(p)))`); same truncation in net/stun/builder.go:44 (`Builder.Add`, used for the DATA attribute of Send indications) and builder.go:37 (`setLen`)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `WriteTo` never checks `len(p)`. On a bound channel it writes the ChannelData length as `uint16(len(p))`, and the Send-indication path writes the DATA attribute length and message length through `stun.Builder`, which also truncate to 16 bits. Over UDP the oversize datagram just fails, but over "tcp"/"tls" (stream framing) the server reads only `len(p) mod 65536` bytes as this frame and parses the remainder of the payload as new ChannelData or STUN frames on the client's connection. Whoever controls the payload bytes past offset 65536 can thus inject frames (e.g. ChannelData to any bound peer, or STUN requests) into the client's TURN session, and in any case the stream is desynchronised.
- Repro: `go test -count=1 -run TestBughuntChannelDataLengthWrapInjects ./net/turn/`
  ```go
  func TestBughuntChannelDataLengthWrapInjects(t *testing.T) {
  	var sent []byte
  	peer := netip.MustParseAddrPort("192.0.2.1:5000")
  	ready := make(chan struct{})
  	close(ready)
  	r := &Relay{
  		stream:   true,
  		send:     func(b []byte) error { sent = append(sent, b...); return nil },
  		perms:    map[netip.Addr]*perm{peer.Addr(): {ready: ready}},
  		channels: map[netip.AddrPort]*channel{peer: {num: 0x4000, peer: peer, bound: true}},
  		byNum:    map[uint16]*channel{},
  		done:     make(chan struct{}),
  	}
  	inj := stun.NewRequest(stun.MethodRefresh).AddUint32(stun.AttrLifetime, 0).Bytes()
  	p := make([]byte, 65536+24)
  	copy(p[24:], inj)
  	if _, err := r.WriteTo(p, net.UDPAddrFromAddrPort(peer)); err != nil {
  		t.Fatal(err)
  	}
  	// Parse the stream as a TURN server does (RFC 8656 frames over TCP).
  	b := sent
  	var frames []string
  	for len(b) >= 4 {
  		var n int
  		if b[0]&0xc0 == 0x40 {
  			n = 4 + (int(binary.BigEndian.Uint16(b[2:]))+3)&^3
  		} else {
  			n, _ = stun.MessageLength(b)
  		}
  		if n > len(b) {
  			break
  		}
  		if m, err := stun.Parse(b[:n]); err == nil {
  			frames = append(frames, "STUN "+m.Type.String())
  		} else {
  			frames = append(frames, "ChannelData")
  		}
  		b = b[n:]
  		if len(frames) > 3 {
  			break
  		}
  	}
  	if len(frames) != 1 {
  		t.Errorf("one WriteTo produced frames %q; the payload was injected as protocol messages", frames)
  	}
  }
  ```
  Output: `one WriteTo produced frames ["ChannelData" "STUN Refresh request" "ChannelData" "ChannelData"]; the payload was injected as protocol messages`
- Suggested fix: in `WriteTo` reject `len(p) > 65535` (ChannelData) and, for Send indications, anything that does not fit a STUN message (`len(p)` > 65535 minus the other attributes), e.g. with a `*net.OpError`/`syscall.EMSGSIZE`-style error; make `stun.Builder.Add` panic or record an error on values over 65535 bytes.

### net/ice: Agent.Close racing with Gather leaks an mDNS responder (sockets and goroutines)
- Package/file:line: net/ice/agent.go:568-579 (`gather`: `addBase` then `mdnsName`), 615-634 (`mdnsName`), 1317-1340 (`Close`)
- Severity: low
- Labels: bug
- Status: LIKELY (reasoning)
- What is wrong: With `Config.MDNS == MDNSGather`, `gather` calls `addBase(b)` (which checks `a.closed` under `a.mu`) and then, after releasing the lock, `mdnsName`, which lazily creates `a.mdnsResp` without checking `a.closed`. If `Close` runs between the two calls, it snapshots `a.mdnsResp` while it is still nil (so closes nothing), and `mdnsName` then creates a responder (multicast sockets plus its serve goroutines) that nothing ever closes. `Close` waits for `gather` via `wg`, so it returns after the responder exists, and the leak outlives the Agent.
- Repro: concrete schedule: `NewAgent(Config{MDNS: MDNSGather})`, `Gather()`; in gather, after `addBase` returns true for the first host address and before `mdnsName` takes `a.mu`, call `a.Close()` from another goroutine. `Close` returns; `a.mdnsResp` is non-nil and still open (`lsof`/goroutine dump shows the mdns serve goroutines).
- Suggested fix: in `mdnsName`, return "" when `a.closed` is set (under the same lock), or have `Close` close `a.mdnsResp` after `a.wg.Wait()`.

## Coverage

Read closely:
- net/ssh: transport.go (version exchange, KEX, strict KEX, re-key), cipher.go (all packet ciphers), client.go (auth, channels, windows, Close/Wait), keys.go, knownhosts.go, agent.go, privkey.go (OpenSSH parsing), wire.go
- net/quic: recv.go (packet/frame parsing, ACK, CRYPTO, NEW_CONNECTION_ID, key update), stream.go, ranges.go, recovery.go (ACK/loss), params.go, conn.go (Dial, close, streams, flow control)
- net/http3: http3.go (RoundTrip, Body, control/uni streams), transport.go (Transport, conn pool, AltSvcTransport)
- net/stun: stun.go, client.go (Transactor, Client)
- net/turn: turn.go (whole file)
- net/ice: agent.go (whole), candidate.go, conn.go
- net/dtls: conn.go (record/handshake reassembly, alerts), handshake_client.go, parts of handshake_server.go, auth.go
- net/srtp: srtp.go (whole: replay window, ROC estimation, RTP/RTCP protect/unprotect)
- net/websocket: websocket.go (dial, framing, control frames, close, UTF-8, compression), server.go, deflate.go
- net/sftp: sftp.go (whole)
- net/dnsmsg: dnsmsg.go (whole); net/doh: doh.go (Exchange, Query, cache, streamConn)
- net/httpcache: cache.go (RoundTrip, revalidation, Vary, storable), parts of store.go
- net/cookiejar: jar.go store/domain/path logic
- net/sse: client.go, retry parsing in sse.go
- net/rtp: samplebuilder.go (SampleBuilder), payload.go (VP8/H264)
- net/rtcp: twcc.go, cc.go
- net/altsvc: parser and Cache; net/psl: psl.go; net/mdns: responder/Resolve; net/ntlm: secBuf/ParseChallenge

Skimmed:
- net/url (host.go IPv4 parsing), net/quic send.go, net/dtls messages.go/record.go, net/rtcp rtcp.go/feedback.go, net/rtp rtp.go JitterBuffer, net/hpack, net/qpack (all of these already have fuzz targets)

Not reached:
- net/idna, net/punycode, net/mimesniff, net/dataurl, net/bloburl, net/url url.go/api.go/percent.go (beyond host parsing), net/httpcache status.go, net/dtls prf.go/cookie handling in handshake_server.go, net/ssh blowfish/bcrypt_pbkdf internals

Considered and not reported (judged correct or deliberate): quic ACK range/frame validation, dnsmsg compression-loop and name-length limits, ssh strict-KEX handling, websocket max-message/decompression bound, srtp replay window, cookiejar host-only vs domain cookie coexistence (matches browsers), TWCC large-delta clamping (relative arrivals stay correct).
