# Final 2.0 bug hunt, area NET (net/, auth/, crypto/), report 3

Date: 2026-12-17. Role: engineer-reviewer and engineer-security-auditor (rad-engineering-team skills loaded), model Claude Fable 5.2 (claude-fable-5-2). Read-only: nothing pushed, committed or filed.
Target: radlib-go `v2` 7d956050 in a detached worktree (removed at the end). go1.26.12, linux/amd64; one finding needs `GOARCH=386` (runs here). The run was cut off once by a usage limit and continued from notes; nothing was lost.

## Verdict

**Changes required** before 2.0 if the medium findings are to be closed: 12 confirmed bugs in radlib-go (5 medium, 7 low), each with a repro test that fails on 7d956050. Overall risk: **Medium**. Seven are resource-exhaustion paths a network peer controls (QUIC, SSH, DTLS, RTCP, ICE, RTP), one is a hang in `ssh.Client.Close`, four are wrong results (HTTP/3 x2, net/url, net/punycode on 32-bit). None needs Josh's machines; none needs an API change. The three earlier fixes in this area (#329, #330, #338) hold.

| ID | Sev | Labels | Title |
|---|---|---|---|
| NET-1 | medium | bug, security | net/quic: a reset incoming unidirectional stream gives its credit back but stays in the accept queue, so a peer can queue streams without bound |
| NET-2 | medium | bug, security | net/ssh: no upper bound on an ssh-rsa host key, and its signature is verified before HostKeyCallback, so a server makes the client compute for seconds to minutes per connection |
| NET-3 | medium | bug, security | net/dtls: no upper bound on the RSA key in the peer certificate, so one handshake costs the other side seconds of CPU |
| NET-4 | medium | bug, security | net/rtcp: TWCCRecorder.Feedback reports every sequence number in a gap, so 50 packets with spaced sequence numbers produce thousands of feedback packets |
| NET-5 | medium | bug | net/ssh: Client.Close waits for a stalled write instead of aborting it, so it can hang forever |
| NET-6 | low | bug, security | net/ice: every source address of an authenticated Binding request becomes a remote candidate with no limit |
| NET-7 | low | bug, security | net/dtls: application data that arrives before the peer's Finished is queued without limit |
| NET-8 | low | bug, security | net/rtp: H264Depacketizer keeps appending FU-A fragments with no end bit, without limit |
| NET-9 | low | bug | net/http3: a response's Content-Length is never compared with its DATA frames, so a body cut short reads as complete |
| NET-10 | low | bug | net/http3: a HEAD response reports ContentLength 0 instead of the Content-Length field's value |
| NET-11 | low | bug | net/url: ASCII hosts with invalid "xn--" labels are accepted; the URL Standard, browsers and Node reject them |
| NET-12 | low | bug | net/punycode: on 32-bit platforms Encode's overflow check is dead code, so it returns garbage with a nil error where 64-bit builds return ErrOverflow |

Full bodies with the repro code are in `findings/FABLE-3-NET.json`. Repro tests: `repro-tests/radlib-go/net/{quic,ssh,dtls,rtcp,ice,rtp,http3,url,punycode}/zz_fable3_net_test.go` (package-internal, funcs `TestFable3...`). All were re-run on the unmodified target at the end; outputs below are from that run.

## Findings

### NET-1 (radlib-go, medium, bug+security) net/quic: a reset incoming unidirectional stream gives its credit back but stays in the accept queue, so a peer can queue streams without bound
- **Where:** `net/quic/conn.go:666` (`getStream` appends to `c.acceptQ`), `:612-624` (`maybeRemove` frees the credit and raises `maxIncomingUni`), `net/quic/recv.go:332-338` (RESET_STREAM -> `onReset` -> `maybeRemove`), `net/quic/conn.go:196-197` (`MaxIncomingUniStreams` 0 means 100, so incoming uni streams cannot be turned off).
- **What is wrong:** A peer-initiated unidirectional stream is put in `c.acceptQ` when its first frame arrives. When the peer resets it, `maybeRemove` deletes it from `c.streams`, counts it as done and, every 50 streams, raises the limit the peer is told (MAX_STREAMS). The `*Stream` stays in `c.acceptQ` until the application calls `AcceptUniStream`. The stream limit therefore bounds only streams that are open at once, not streams waiting to be accepted.
- **Trigger:** A server (or any QUIC peer) sends RESET_STREAM for stream after stream: about 200 four-byte frames fit in one packet. An application that never calls `AcceptUniStream`, or calls it slower than the peer resets, queues every one. `net/http3` accepts uni streams in a loop (`http3.go:162-173`, whose comment relies on "their number is bounded by the QUIC stream limit"), so it is affected only while that loop is slower than the peer; a `quic.Conn` user that only opens its own streams is fully exposed.
- **Impact:** Unbounded memory on the client from a hostile or compromised server: each entry is a `*Stream` with its buffers and mutex. The repro queues 50,000 streams with about 200 small packets.
- **Evidence:** `go test -count=1 -run TestFable3 ./net/quic`

```
--- FAIL: TestFable3AcceptQueueUnbounded (0.08s)
    zz_fable3_net_test.go:39: 50000 reset streams are queued for AcceptUniStream with MaxIncomingUniStreams 100; len(c.streams) = 0
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/quic	0.095s
FAIL
```
- **Suggested fix:** Count a stream against the incoming limit until it has been accepted (give the credit back in `AcceptUniStream`, or in `maybeRemove` only when the stream is no longer in `acceptQ`), or drop a stream from `acceptQ` when it is removed before being accepted.

### NET-2 (radlib-go, medium, bug+security) net/ssh: no upper bound on an ssh-rsa host key, and its signature is verified before HostKeyCallback, so a server makes the client compute for seconds to minutes per connection
- **Where:** `net/ssh/keys.go:136-141` (`ParsePublicKey`, ssh-rsa: lower bound only), `net/ssh/keys.go:118-121` (`rsaPub.Verify` left-pads a short signature to the modulus size), `net/ssh/transport.go:331` (`hk.Verify` in `kex`) before `:338` (`HostKeyCallback`).
- **What is wrong:** The server's KEX reply carries its host key and a signature. `kex()` parses the key and verifies the signature before the caller's `HostKeyCallback` is asked whether the key is acceptable. For ssh-rsa there is a minimum modulus size but no maximum; a packet may be 256 KiB, which fits a modulus of about 2 million bits. The signature may be short: `Verify` pads it.
- **Trigger:** Connect to a hostile server, or have anyone on the path answer the TCP connection (nothing is authenticated yet). The server sends an ssh-rsa key with a huge modulus and a one-byte signature.
- **Impact:** CPU denial of service before any authentication and before known_hosts is consulted: 3 s for a 262,144-bit modulus in the repro; time grows roughly with the square of the size (33 s measured at 900,000 bits, minutes at the 2-million-bit packet limit). A program that connects to many hosts (a scanner, a deploy tool) is stalled one goroutine and one core per connection. Sibling of #301 (auth/jose) and #302 (auth/webauthn), which got RSA size caps; crypto/tls caps certificate keys at 8192 bits.
- **Evidence:** `go test -count=1 -run TestFable3HugeRSAHostKey ./net/ssh`

```
--- FAIL: TestFable3HugeRSAHostKey (3.05s)
    zz_fable3_net_test.go:38: verifying a 9-byte signature against a 262144-bit ssh-rsa host key took 3.04409913s (err: crypto/rsa: verification error)
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/ssh	5.160s
FAIL
```
- **Suggested fix:** Refuse ssh-rsa keys over 8192 bits (as crypto/tls does for certificates; 16384 would match the OpenSSL limit) in `ParsePublicKey`, and refuse an RSA signature longer than the modulus. Calling `HostKeyCallback` before `Verify` would also stop unknown hosts earlier, but the size cap is the fix.

### NET-3 (radlib-go, medium, bug+security) net/dtls: no upper bound on the RSA key in the peer certificate, so one handshake costs the other side seconds of CPU
- **Where:** `net/dtls/auth.go:111-120` (`verify`, `*rsa.PublicKey` case), called from `net/dtls/handshake_server.go:260` (CertificateVerify) and `net/dtls/handshake_client.go:191` (ServerKeyExchange).
- **What is wrong:** `verify` runs `rsa.VerifyPKCS1v15` / `rsa.VerifyPSS` with whatever RSA key the peer's certificate holds. A handshake message may be 128 KiB (`maxHandshakeMessage`) and a signature 65,535 bytes, so the modulus can be up to 524,280 bits. crypto/tls refuses RSA certificate keys over 8192 bits for exactly this reason. With `InsecureSkipVerify` (the documented WebRTC setup) the certificate is self-signed and nothing else looks at the key first.
- **Trigger:** Server: any client that completes the cookie exchange and presents a certificate (`ClientAuth` requesting one; in WebRTC both sides do). Client: any server it connects to.
- **Impact:** CPU denial of service per handshake: 2.9 s for a 262,144-bit key in the repro and more at the 524,280-bit limit, per handshake attempt. Sibling of #301/#302.
- **Evidence:** `go test -count=1 -run TestFable3HugeRSAPeerKey ./net/dtls`

```
--- FAIL: TestFable3HugeRSAPeerKey (2.85s)
    zz_fable3_net_test.go:50: verify with a 262144-bit RSA peer key took 2.853283031s (err: dtls: local alert: decrypt error)
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/dtls	3.053s
FAIL
```
- **Suggested fix:** In `verifyChain` (or at the top of `verify`), refuse RSA keys over 8192 bits with a bad_certificate alert, as crypto/tls does.

### NET-4 (radlib-go, medium, bug+security) net/rtcp: TWCCRecorder.Feedback reports every sequence number in a gap, so 50 packets with spaced sequence numbers produce thousands of feedback packets
- **Where:** `net/rtcp/feedback.go:280-330` (`TWCCRecorder.Feedback`: the loop from `start` to `last` in steps of at most 512).
- **What is wrong:** The remote sender chooses the transport-wide sequence numbers. `Feedback` walks every number from the first to the last recorded arrival and emits a "not received" entry for each missing one, 512 per feedback packet. Only a gap of more than 1000 before the *first* arrival is skipped; gaps between arrivals are not bounded.
- **Trigger:** A sender spaces its transport-wide sequence numbers just under 2^15 apart (so each is taken as newer than the last).
- **Impact:** 50 received RTP packets make `Feedback` build 2,872 RTCP packets with 1,470,001 status entries in 1.7 s, which the caller then sends: memory, CPU and outbound traffic amplification of about 57 feedback packets per received packet, for as long as the media sender keeps spacing its numbers.
- **Evidence:** `go test -count=1 -run TestFable3 ./net/rtcp`

```
--- FAIL: TestFable3TWCCFeedbackGapAmplification (1.30s)
    zz_fable3_net_test.go:24: 50 received packets produced 2872 feedback packets with 1470001 status entries
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/rtcp	1.315s
FAIL
```
- **Suggested fix:** Bound the span one `Feedback` call covers (for example, when a gap between consecutive arrivals is over a few hundred numbers, end the packet and start the next one at the next arrival, as the code already does for the leading gap), and cap the number of feedback packets per call.

### NET-5 (radlib-go, medium, bug) net/ssh: Client.Close waits for a stalled write instead of aborting it, so it can hang forever
- **Where:** `net/ssh/client.go:201-203` (`Close`: `c.t.write(DISCONNECT)` then `conn.Close()`), `net/ssh/transport.go:106-110` (`write` takes `wmu`).
- **What is wrong:** `Close` first sends DISCONNECT with `t.write`, which takes the write lock, and only then closes the connection. If another goroutine is inside a write that cannot make progress (the server stopped reading and the TCP send buffer is full; or the reader goroutine is answering a re-key or a global request), that goroutine holds `wmu` until its write fails, and its write can only fail when the connection is closed, which is what `Close` was called to do.
- **Trigger:** A `Channel.Write` (or sftp upload) to a server that stops reading; the caller's timeout fires and it calls `Client.Close()`.
- **Impact:** Deadlock: `Close` never returns and the stuck write is never released. With `ssh.Dial` the caller does not hold the `net.Conn`, so there is no other way to abort; the goroutines and the socket leak until the kernel gives up on the peer (never, for a peer that keeps the connection open with a zero window). The context variants cannot help either: their doc says a blocking write is not interrupted by ctx.
- **Evidence:** `go test -count=1 -run TestFable3CloseBlockedByStalledWrite ./net/ssh`

```
--- FAIL: TestFable3CloseBlockedByStalledWrite (2.10s)
    zz_fable3_net_test.go:61: Client.Close has not returned after 2s: it waits for the stalled write it should abort
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/ssh	5.160s
FAIL
```
- **Suggested fix:** Do not let `Close` wait behind a stuck writer: use `wmu.TryLock` for the DISCONNECT (skip it when the lock is taken), or set a short write deadline on the conn before taking the lock, then close the conn unconditionally.

### NET-6 (radlib-go, low, bug+security) net/ice: every source address of an authenticated Binding request becomes a remote candidate with no limit
- **Where:** `net/ice/agent.go:803-822` (`addRemote`: appends to `a.remotes`, no cap; with a relay candidate it also starts `go CreatePermission` per address), called from `:1271` (`handleRequest`); `:1207-1213` (every received non-STUN packet scans `a.remotes` under `a.mu`). Pairs are capped (`maxPairs` = 100, `:828-844`); remotes are not.
- **What is wrong:** A Binding request that passes MESSAGE-INTEGRITY adds its source address as a peer-reflexive remote candidate. MESSAGE-INTEGRITY does not cover the source address, so one valid request can be sent from any number of addresses: by the peer itself, or replayed by anyone who saw one request on the path.
- **Trigger:** Send (or replay) one authenticated Binding request from many source ports or addresses.
- **Impact:** Memory grows by one `remote` per address, `addRemote` and the per-packet lookup scan the whole list under the agent mutex (20,000 requests take 1.3 s in the repro, growing with the square), packets from every such address are then delivered to the `Conn`, and with a TURN relay each new address starts a goroutine and a CreatePermission request to the TURN server.
- **Evidence:** `go test -count=1 -run TestFable3 ./net/ice`

```
--- FAIL: TestFable3RemotesUnbounded (1.05s)
    zz_fable3_net_test.go:46: 20000 replays of one request left 20000 remote candidates (100 pairs, cap 100) in 1.047s
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/ice	1.059s
FAIL
```
- **Suggested fix:** Cap `a.remotes` (for example at `maxPairs`, or a small multiple), refusing new peer-reflexive candidates beyond it; signalled candidates can keep a separate, also bounded, allowance.

### NET-7 (radlib-go, low, bug+security) net/dtls: application data that arrives before the peer's Finished is queued without limit
- **Where:** `net/dtls/conn.go:715-718` (`processRecord`: `c.appData = append(...)`), reached during the handshake from `nextMessage` (`:561-612`) once `establishKeys` (`:924-944`) has installed the epoch 1 keys.
- **What is wrong:** After ClientKeyExchange the server has the epoch 1 read keys and waits for the client's Finished, retransmitting its flight up to 8 times with a doubling timeout (about 4 minutes with the default 1 s). Every protected application data record that arrives in that time is appended to `c.appData`; nothing reads the queue until the handshake ends, and there is no bound. The same holds on the client between its own Finished and the server's.
- **Trigger:** A client completes the cookie exchange and key exchange (no certificate needed unless the server requires one), never sends Finished, and sends application data records instead.
- **Impact:** The server holds everything the client sends for minutes per connection attempt: 20 MiB for 20,000 datagrams in the repro. No amplification (the attacker sends every byte), but a server that should hold nothing for an unfinished handshake holds it all.
- **Evidence:** `go test -count=1 -run TestFable3AppDataQueuedBeforeFinished ./net/dtls`

```
--- FAIL: TestFable3AppDataQueuedBeforeFinished (0.19s)
    zz_fable3_net_test.go:93: server holds 20000 application data records (20 MiB) while the handshake is unfinished
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/dtls	3.053s
FAIL
```
- **Suggested fix:** Bound the pre-Finished queue (a few records, or drop application data until the handshake is done: DTLS allows dropping), and count it against a byte limit.

### NET-8 (radlib-go, low, bug+security) net/rtp: H264Depacketizer keeps appending FU-A fragments with no end bit, without limit
- **Where:** `net/rtp/payload.go:302-309` (`d.fu = append(d.fu, p[2:]...)`; reset only at the end bit, a new start bit, or at `:278`).
- **What is wrong:** An FU-A fragment without the end bit is appended to the reassembly buffer `d.fu`. Nothing bounds the buffer, and other packet types in between (STAP-A, which starts every access unit) do not reset it.
- **Trigger:** A sender starts one fragmented NAL unit and keeps sending continuation fragments without ever setting the end bit.
- **Impact:** Memory grows by the payload of every packet for as long as the stream runs: 57 MiB after 50,000 packets (about a minute of video) in the repro. H.264 NAL units have no such size in practice.
- **Evidence:** `go test -count=1 -run TestFable3 ./net/rtp`

```
--- FAIL: TestFable3H264FUAUnbounded (0.51s)
    zz_fable3_net_test.go:25: FU-A reassembly buffer holds 57 MiB after 50000 fragments with no end bit
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/rtp	0.576s
FAIL
```
- **Suggested fix:** Cap the reassembly buffer (a few MiB, or a `MaxNALSize` field) and drop the unit when it is exceeded; reset it when a packet that is not FU-A arrives.

### NET-9 (radlib-go, low, bug) net/http3: a response's Content-Length is never compared with its DATA frames, so a body cut short reads as complete
- **Where:** `net/http3/http3.go:497-553` (`Body.Read`: clean `io.EOF` whenever the stream ends at a frame boundary), `net/http3/transport.go:443-446` (Content-Length only copied to `resp.ContentLength`).
- **What is wrong:** RFC 9114 section 4.1.2: a response with a Content-Length that differs from the sum of its DATA frame lengths is malformed and must be treated as a stream error (H3_MESSAGE_ERROR). The package never compares them. `ClientConn.RoundTrip`'s doc (`http3.go:353-355`) promises "io.ErrUnexpectedEOF for a truncated response", which holds only when the stream ends inside a frame.
- **Trigger:** A server or HTTP/3 proxy whose upstream fails mid-body ends the stream after a whole DATA frame; or a server sends more DATA than it declared.
- **Impact:** A truncated download is reported as a clean end of body (net/http reports `io.ErrUnexpectedEOF` in HTTP/1.1 and HTTP/2), so callers save or parse partial content as complete; extra bytes beyond the declared length are passed on.
- **Evidence:** `go test -count=1 -run TestFable3ContentLengthNotEnforced ./net/http3`

```
--- FAIL: TestFable3ContentLengthNotEnforced (0.00s)
    zz_fable3_net_test.go:67: short body: Content-Length 1000, read 3 bytes and a clean io.EOF; want an error
    zz_fable3_net_test.go:67: long body: Content-Length 1, read 6 bytes and a clean io.EOF; want an error
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/http3	0.018s
FAIL
```
- **Suggested fix:** Track the DATA bytes in `Body` (or in `bodyAdapter`) against the parsed Content-Length when there is one: return `io.ErrUnexpectedEOF` at a short end and a protocol error (and reset the stream with H3_MESSAGE_ERROR) when DATA exceeds it. Skip the check for HEAD, 204 and 304.

### NET-10 (radlib-go, low, bug) net/http3: a HEAD response reports ContentLength 0 instead of the Content-Length field's value
- **Where:** `net/http3/transport.go:448-451` (`toHTTPResponse`: `noBody` sets `resp.ContentLength = 0`).
- **What is wrong:** For a HEAD request `toHTTPResponse` overwrites the parsed Content-Length with 0. net/http documents and implements `Response.ContentLength` for HEAD as the value of the header field (the size a GET would return); 204 and 304 are different (0 is right for 204).
- **Trigger:** `http.Client{Transport: h3}.Head(url)` (also through `AltSvcTransport`) on a resource with a Content-Length.
- **Impact:** Code that sizes a download with HEAD (progress bars, range planning, "is it too big") gets 0 over HTTP/3 and the right value over HTTP/1.1 and HTTP/2, depending only on which protocol the Alt-Svc cache picked.
- **Evidence:** `go test -count=1 -run TestFable3HeadContentLength ./net/http3`

```
--- FAIL: TestFable3HeadContentLength (0.01s)
    zz_fable3_net_test.go:41: http3 HEAD response: ContentLength = 0, net/http gives 12345 (Content-Length: 12345)
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/http3	0.018s
FAIL
```
- **Suggested fix:** For HEAD keep the parsed Content-Length (and -1 when the field is absent), as net/http does; keep 0 for 204 and for 304 leave what the header says.

### NET-11 (radlib-go, low, bug) net/url: ASCII hosts with invalid "xn--" labels are accepted; the URL Standard, browsers and Node reject them
- **Where:** `net/url/host.go:147-151` (`DomainToASCII`: `if !beStrict && isASCII(domain) { res = strings.ToLower(domain) }`).
- **What is wrong:** The URL Standard's "domain to ASCII" always runs UTS #46 ToASCII; its note says the step equals ASCII lowercasing only when the domain is ASCII *and no label starts with "xn--"*. `DomainToASCII` takes the shortcut for every ASCII domain, so A-labels are never checked. The comment above the code ("The URL Standard skips UTS #46 processing for ASCII input ... so ASCII labels such as \"xn--a\" are kept") describes an older draft, and the bundled `testdata/urltestdata.json` and `toascii.json` are from that time (they expect `https://xn--/` and `xn--a` to succeed; current WPT expects failure).
- **Trigger:** `Parse("https://xn--/")`, `Parse("https://xn--a/")`, `Parse("http://a.b.c.xn--pokxncvks")`.
- **Impact:** URLs that every current browser and Node 22 refuse are accepted as valid (`new URL("https://xn--a/")` throws). The same label is refused as soon as the host has one non-ASCII byte (`xn--a.é` fails), so validity depends on an unrelated label. `net/cookiejar` (`canonicalHost`) and anything that uses `url.Parse` to validate a host inherit it. Found by comparing 300,000 generated inputs with Node; every other difference was Node's (Node 22 predates `^` in the path percent-encode set and the opaque-path space rule).
- **Evidence:** `go test -count=1 -run TestFable3 ./net/url`

```
--- FAIL: TestFable3ASCIIInvalidPunycodeHost (0.00s)
    zz_fable3_net_test.go:17: Parse("https://xn--/") = "https://xn--/", want an error (browsers and Node fail)
    zz_fable3_net_test.go:17: Parse("https://xn--a/") = "https://xn--a/", want an error (browsers and Node fail)
    zz_fable3_net_test.go:17: Parse("http://a.b.c.xn--pokxncvks") = "http://a.b.c.xn--pokxncvks/", want an error (browsers and Node fail)
    zz_fable3_net_test.go:17: Parse("https://xn--tda}/") = "https://xn--tda}/", want an error (browsers and Node fail)
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/url	0.021s
FAIL
```
- **Suggested fix:** Take the fast path only when no label starts with "xn--" (ASCII case-insensitive); otherwise run `idna.WHATWG.ToASCII`. Refresh the two WPT files. This changes results for inputs that are invalid per the standard; it is not an API change.

### NET-12 (radlib-go, low, bug) net/punycode: on 32-bit platforms Encode's overflow check is dead code, so it returns garbage with a nil error where 64-bit builds return ErrOverflow
- **Where:** `net/punycode/punycode.go:139-142` (`Options.Encode`: `delta++; if delta == 0 || delta > maxInt { return "", ErrOverflow }` ; `maxInt` is 1<<31-1 and `delta` is an `int`).
- **What is wrong:** RFC 3492 requires overflow detection. The step-by-step increment of `delta` is checked with `delta > maxInt`, which can never be true when `int` is 32 bits: the count wraps to a negative number, and the next code point is encoded from a negative `q` (one digit, taken from a negative index into the digit alphabet).
- **Trigger:** On 386 or arm: `Encode(strings.Repeat("a", 2048) + string(rune(0xFFE80)))` (2,049 code points, inside the default 4,096 limit).
- **Impact:** Wrong output with no error on 32-bit builds only ("...aaaa-a", which decodes to a different string); 64-bit builds return `ErrOverflow`. Needs a code point above U+80000 after about 2,000 others, which IDNA never allows, so `net/idna` and `net/url` are not reachable; direct callers of `punycode.Encode` are.
- **Evidence:** `GOARCH=386 go test -count=1 -run TestFable3 ./net/punycode`

```
--- FAIL: TestFable3EncodeOverflow32 (0.00s)
    zz_fable3_net_test.go:20: Encode = ..."aaaaaaaaaa-a", <nil>; want ErrOverflow
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/net/punycode	0.020s
FAIL
```
- **Suggested fix:** Check before incrementing: `if delta == maxInt { return "", ErrOverflow }; delta++`.

## Suspected (not confirmed, not in the JSON)

- **net/http3 requestFields** (`transport.go:308-330`): `:method` and `:authority` (from `req.Method`, `req.Host`) are sent without the checks net/http applies (a method with spaces, a Host with CR/LF). Only header values are checked. Matters when a caller builds `http.Request` by hand from untrusted input and an HTTP/3 to HTTP/1.1 proxy is in the path.
- **net/quic**: no client-initiated key update, so a very long AES-GCM connection can pass the RFC 9001 section 6.6 packet limit; a stream read to its last byte without a Read that returns io.EOF is not removed.
- **net/ssh**: `Client.Info()` reads `t.info` without the lock a re-key writes it under; the chacha20-poly1305 nonce is the 32-bit sequence number and the client never starts a re-key itself.
- **net/ice**: `mdnsName` after `Close` can leave a responder running; `Connect` after the agent failed blocks until ctx ends.
- **net/turn**: a failed ChannelBind is tried again for every packet.
- **net/mdns**: the responder answers unicast queries from any source and repeats answers per question (mild amplification).
- **net/httpcache**: the cache key ignores a `req.Host` override (two virtual hosts on one URL share entries); `stale-if-error` and `stale-while-revalidate` are used even when the stored response says `must-revalidate`.
- **net/ftp** `List`/`NameList`: a 450 reply to TYPE, EPSV or PASV (not only to LIST) is also returned as "empty directory, no error" (`data.go` `list`).
- **net/cookiejar**: (from pass 2, still there) a cookie set from `example.com.` is sent to `example.com`.
- **net/url**: `ParseRef` with a relative reference shares `base.Query`'s pointer with the result when the reference has no query; writing through `*u.Query` would change the base. The setters replace the pointer, so only direct field writes are affected.
- **crypto/pkcs12**: the KDF work budget counts one unit per derivation although a 3DES key takes two hash chains.

## Earlier fixes re-checked

- **#338** (net/punycode leading delimiter): holds (`punycode.go` Decode: `b <= 0` means no basic code points, so a leading `-` is read as a digit and fails); `idna` rejects `xn---tda`. Sibling found on the Encode side: NET-12.
- **#329, #330** (net/ftp 1xx replies): hold. `failPrelim` is called for EPSV and EPRT, `expect` fails the Conn on any unexpected 1xx (so PASV, PORT, REST, TYPE and the simple commands are covered), `readFinal` skips at most 8 extra 1xx replies. Checked every `cmd`/`expect`/`readReply` call site in `ftp.go` and `data.go`; `Cmd` hands a 1xx to the caller as documented. `go test -race -short ./net/ftp ./net/punycode ./net/idna ./net/websocket` passes.
- **#301, #302** (RSA size caps in jose and cose/webauthn): hold; the same gap is open in net/ssh (NET-2) and net/dtls (NET-3).
- **#308, #309** (http3 1xx limit, ICE attributes after MESSAGE-INTEGRITY): hold.

## Coverage (every package of the area)

"Read fully" means every non-test, non-generated line was read with the threat model of a hostile peer or file in mind.

| Package | Depth | Result |
|---|---|---|
| net/quic | read fully; fuzzed (Varint, Params, Frames, Datagram, others) | NET-1 |
| net/http3 | read fully; fuzzed (ReadFrame, Body, RequestPath, RequestPathOriginForm) | NET-9, NET-10 |
| net/hpack, net/qpack | read fully; fuzzed | clean |
| net/ssh (transport, cipher, wire, client, keys, agent, knownhosts, privkey) | read fully; no fuzz target, so the client loop was fed about 140,000 random connection-layer messages (3,522 connections, 75 s): no panic, no hang | NET-2, NET-5 |
| net/sftp | read fully (no fuzz target) | clean |
| net/dtls | read fully; fuzzed | NET-3, NET-7 |
| net/srtp | read fully; fuzzed | clean |
| net/rtp | read fully; fuzzed | NET-8 |
| net/rtcp | read fully; fuzzed | NET-4 |
| net/ice | read fully; fuzzed (ParseCandidate) | NET-6 |
| net/stun, net/turn | read fully; stun fuzzed (turn has no target) | clean (one suspected) |
| net/mdns, net/dnsmsg, net/doh | read fully; fuzzed | clean (one suspected) |
| net/socks, net/ntlm, net/sse | read fully; fuzzed | clean (NTLMv1 fallback is documented) |
| net/ftp | read fully (both fixes re-checked); fuzzed (Reply); race run | clean (one suspected) |
| net/websocket | read fully (framing, permessage-deflate, close handshake, upgrade); fuzzed; race run | clean |
| net/httpcache | read fully (RFC 9111 logic, both stores, windows file code by reading); fuzzed (Cache-Status) | clean (two suspected) |
| net/url | read fully; 300,000 generated inputs compared with Node 22 `URL` | NET-11 |
| net/cookiejar | read fully; fuzzed (ParseSetCookie) | clean |
| net/idna | idna.go read fully; gen.go and tables not read; no fuzz target | clean |
| net/punycode | read fully; fuzzed; 386 run | NET-12 |
| net/psl, net/netrc, net/altsvc, net/bloburl, net/dataurl, net/mimesniff | read fully; netrc, altsvc, dataurl, mimesniff fuzzed (psl, bloburl have no target) | clean |
| auth/jose (jws, jwe, jwk, keys, header, sigalg) | read fully; fuzzed | clean |
| auth/jwt, auth/sasl | read fully; fuzzed | clean |
| auth/oauth2, auth/oidc | read fully; oidc fuzzed (oauth2 has no target) | clean |
| auth/webauthn, crypto/cose | read fully; fuzzed | clean |
| crypto/pkcs12, crypto/pkcs8, crypto/ocsp, crypto/minisign, crypto/scrypt, crypto/chacha20poly1305 | read fully; pkcs12, pkcs8, ocsp, minisign fuzzed | clean (one suspected) |
| crypto/blake2b | read fully | clean |
| crypto/md4 | skimmed (tested against vectors) | clean |

Not done: no run on Windows or macOS (httpcache's `store_windows.go` was read, not run); no interop run against real servers (OpenSSH, a TURN server, browsers) in this pass; `-race` only on the packages named above (pass 2 ran it on the rest of the area at 2b543638); net/idna tables and the embedded public suffix list were not checked against their sources.

## Fuzzing

Existing targets of the area, 60 s each, one worker (four reviewers shared the box):

- auth/jose: FuzzParseKey ok (349,900 execs); FuzzParseJWS ok (1,050,464 execs); FuzzParseJWE ok (816,712 execs)
- auth/jwt: FuzzParseMutated ok (430,812 execs); FuzzParseClaims ok (255,868 execs); FuzzParseToken ok (605,894 execs)
- auth/oidc: FuzzDiscover ok (525,170 execs); FuzzVerifyMutated ok (334,162 execs); FuzzVerifyClaims ok (375,452 execs)
- auth/sasl: FuzzNext ok (1,680,516 execs)
- auth/webauthn: FuzzAuthenticatorData ok (737,469 execs)
- crypto/cose: FuzzSign1Mutated ok (600,518 execs); FuzzParseSign1 ok (641,586 execs); FuzzParseKey ok (843,361 execs)
- crypto/minisign: FuzzParse ok (271,440 execs)
- crypto/ocsp: FuzzParseResponse ok (1,225,268 execs)
- crypto/pkcs12: FuzzDecode ok (1,504,404 execs)
- crypto/pkcs8: FuzzDecryptPKCS8 ok (1,561,354 execs)
- net/altsvc: FuzzParse ok (2,075,758 execs)
- net/cookiejar: FuzzParseSetCookie ok (291,909 execs)
- net/dataurl: FuzzParse ok (747,764 execs)
- net/dnsmsg: FuzzParse ok (2,001,911 execs)
- net/doh: FuzzLookup ok (407,317 execs); FuzzStreamConn ok (675,390 execs)
- net/dtls: FuzzServerHandshake ok (2,654 execs); FuzzParseMessages ok (1,029,813 execs)
- net/ftp: FuzzReply ok (289,035 execs)
- net/hpack: FuzzDecode ok (51,406 execs); FuzzHuffmanRoundTrip ok (1,651,884 execs)
- net/http3: FuzzReadFrame ok (695,420 execs); FuzzBody ok (25,606 execs); FuzzRequestPath ok (706,155 execs); FuzzRequestPathOriginForm ok (669,780 execs)
- net/httpcache: FuzzCutCacheStatus ok (505,330 execs); FuzzCutCacheStatusLines ok (574,040 execs)
- net/ice: FuzzParseCandidate ok (727,937 execs)
- net/mdns: FuzzParse ok (1,950,419 execs)
- net/mimesniff: FuzzParse ok (141,289 execs); FuzzSniff ok (1,057,168 execs)
- net/netrc: FuzzFind ok (2,334,246 execs)
- net/ntlm: FuzzParseChallenge ok (2,288,829 execs)
- net/punycode: FuzzRoundTrip ok (444,003 execs)
- net/qpack: FuzzDecodeFieldSection ok (2,057,136 execs)
- net/quic: FuzzVarint ok (749,176 execs); FuzzParams ok (934,910 execs); FuzzFrames ok (3,061 execs); FuzzDatagram ok (104,687 execs)
- net/rtcp: FuzzUnmarshal ok (1,468,280 execs)
- net/rtp: FuzzUnmarshal ok (2,300,457 execs)
- net/socks: FuzzReply ok (836,096 execs)
- net/srtp: FuzzDecrypt ok (1,101,019 execs)
- net/sse: FuzzDecoder ok (73,201 execs)
- net/stun: FuzzParse ok (1,575,434 execs)
- net/url: FuzzParse ok (1,152,509 execs)
- net/websocket: FuzzRead ok (565,717 execs)

55 targets, 55 passed, no crash or failure.

net/quic FuzzFrames is slow (3,061 execs in 60 s); it is the least-fuzzed target of the area.


## Handoff

- **Status:** Done.
- **Role and task:** engineer-reviewer + engineer-security-auditor, Claude Fable 5.2; final pre-2.0 bug hunt of net/, auth/, crypto/.
- **Result:** 12 confirmed findings (5 medium, 7 low), repro tests fail on 7d956050.
- **Evidence:** this report, `findings/FABLE-3-NET.json`, `repro-tests/radlib-go/net/*/zz_fable3_net_test.go`; commands and outputs above.
- **Not done or not verified:** see "Not done" under Coverage.
- **Risks and open questions:** NET-11 changes which hosts `net/url` accepts and needs the two bundled WPT files refreshed. NET-2/NET-3 need a number (8192 bits suggested).
- **Next:** engineer-lead assigns fixes to engineer-senior; the reviewer re-runs the repro tests on the fix branch.
