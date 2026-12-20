# NET notes (pass 3) worktree /root/work/net-wt @7d956050
env: GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/net-gotmp
## progress
- fuzz: background /root/work/net-fuzz.sh -> /root/work/net-fuzz.log (55 targets x 60s)
- fixes #338 #329 #330 present in code (punycode.go:176, ftp/data.go:199,377-400)
- stun: read fully, clean. turn: read fully, clean (minor: failed channel bind re-tried per packet).
- ice: read fully. CANDIDATE(low): handleRequest addRemote unbounded a.remotes (pairs capped 100, remotes not) -> authenticated peer/replayer grows memory + O(n) scans; data from any such src delivered. To confirm w/ test. Suspected: mdnsName after Close leaks responder; Connect after Failed blocks.
- dtls: read fully (record, messages, prf, conn, handshakes, auth).
  CANDIDATE DTLS-A (medium, security): no RSA size cap on peer cert key (verify() auth.go:~100; client handshake_client.go SKX verify; server CertificateVerify) -> seconds/minutes CPU per handshake; sibling of #301/#302; crypto/tls caps 8192. timing in /root/work/net-scratch/rsat/out.txt
  CANDIDATE DTLS-B (low/med): epoch-1 application data queued unbounded in c.appData during handshake (conn.go processRecord typeApplicationData) after keys derived but before peer Finished; unauth client (no client cert) can grow memory ~4 min. Need repro.
  RSA timing (loaded box): 65536b 0.22s; 262144b 3.5s (e=65537) / 8.3s (e=2^31-1); 900000b 33s. DTLS sig vec16 caps modulus at 65535 bytes (524k bits ~15s+).
  DTLS-A repro plan: package-internal fake client using c.newMessage/sendFlight/nextMessage; send Certificate(giant RSA cert made w/ x509.CreateCertificate pub=giant, signed by small CA), CKE(32 rand bytes, server CurvePreferences X25519), CertificateVerify(sig len == modulus bytes). Server ClientAuth=RequireAnyClientCert. measure.
- ssh: transport.go, cipher.go, wire.go, client.go, keys.go, agent.go read fully.
  CANDIDATE SSH-A (med, security): ParsePublicKey ssh-rsa no max modulus (keys.go:~140); kex() verifies host key signature (transport.go:~345 hk.Verify) BEFORE HostKeyCallback; packet max 256KB => ~2M-bit modulus => minutes CPU per connection to hostile/MITM server. short sig is left-padded (keys.go Verify) so reachable.
  CANDIDATE SSH-B (low/med): Client.Close does t.write(DISCONNECT) under wmu before conn.Close -> hangs forever when another write is stalled (peer not reading); with Dial the caller has no conn to close. client.go:~205.
  suspected: Info() racy read of t.info vs re-key; second request on failed client hangs (loop exit without conn.Close on read error); chacha nonce = seq, no client-initiated rekey.
- sftp: read fully, clean. ssh knownhosts/privkey read, clean.
- quic: read fully (all files). 
  CANDIDATE QUIC-A (medium, security): server opens uni stream + RESET_STREAM (or just RESET_STREAM frame) -> recv.go handleFrames 0x04 -> onReset -> c.maybeRemove(s) frees the stream credit (conn.go maybeRemove incomingUniDone++, maxIncomingUni raised) but the *Stream stays in c.acceptQ (conn.go getStream appends). App that never calls AcceptUniStream (cannot set MaxIncomingUniStreams to 0: 0 means 100) -> unbounded acceptQ. ~200 RESET frames per packet. Repro: internal test calling handleFrames.
  suspected: no client-initiated key update (AES-GCM 2^23 packet limit RFC 9001 6.6); stream fully read without observing EOF is never removed.
  QUIC-A CONFIRMED: net/quic/zz_fable3_net_test.go TestFable3AcceptQueueUnbounded fails (50000 queued)
- http3: read fully. CONFIRMED HTTP3-A (low): HEAD response ContentLength 0 (transport.go toHTTPResponse noBody) vs net/http header value; test net/http3/zz_fable3_net_test.go TestFable3HeadContentLength.
  suspected: :method and :authority (req.Host) not validated (net/http rejects invalid method/host); Content-Length vs DATA total not checked; Body.Close after full read w/o EOF resets stream.
- hpack, qpack: read fully, clean.
- jose: jws, sigalg, header, keys, jwk, jwe (decrypt side + encrypt) read; clean.
- oidc, oauth2: read fully, clean.
- webauthn, cose: read fully, clean (RSA cap holds in VerifyWith for x5c keys).
- crypto/*: pkcs12, pkcs8, ocsp, minisign, scrypt, chacha20poly1305 read fully; blake2b, md4 skimmed. clean. (pkcs12 minor: kdf charge counts 1 per derivation though 3DES key needs 2 hash chains - not reported)
- srtp: read fully, clean.
- rtp, rtcp: read. CONFIRMED RTCP-A: TWCCRecorder.Feedback gap amplification (net/rtcp/feedback.go Feedback loop; test net/rtcp/zz_fable3_net_test.go FAIL "50 received packets produced 2872 feedback packets with 1470001 status entries").
- rtp candidate RTP-A (low): H264Depacketizer.fu unbounded (payload.go FU-A, no end bit; STAP-A does not reset).
- mdns: read fully; suspected only (responder answers unicast queries from any source, repeats answers per question: mild amplification).
- dnsmsg, doh: read fully, clean.
- socks, ntlm: read fully, clean (NTLMv1 fallback documented).
- sse: read fully, clean.
- SSH-A CONFIRMED: net/ssh/zz_fable3_net_test.go TestFable3HugeRSAHostKey FAIL 3.79s at 262144 bits (keys.go:136-141 no max; transport.go:331 Verify before HostKeyCallback :338).
- DTLS-A CONFIRMED: net/dtls/zz_fable3_net_test.go TestFable3HugeRSAPeerKey FAIL 3.4s (auth.go:111-120, handshake_server.go:260, handshake_client.go:191).
- restart 2: fuzz resumed via net-fuzz2.sh -> net-fuzz2.log (targets 23-55 + 22)
- ftp: read fully, clean (suspected: List treats 450 from EPSV/PASV/TYPE as empty dir). websocket: read fully, clean.
- httpcache: read fully, clean (suspected: cache key ignores req.Host override; stale-if-error/SWR used despite must-revalidate).
- url: read fully + 300k differential vs Node 22. CONFIRMED URL-A (low): DomainToASCII ASCII fast path accepts invalid xn-- labels (host.go:147-151); bundled WPT snapshot is stale (expects success). test net/url/zz_fable3_net_test.go. Other Node diffs are Node's (^ in path set, opaque base, trailing space in opaque path, '/..' non-special).
- cookiejar: read fully, clean.
- auth/jwt, auth/sasl: read fully, clean.
- altsvc, bloburl, dataurl, netrc, psl, punycode read fully. CONFIRMED PUNY-A (low, 386): Encode delta++ overflow check dead on 32-bit (punycode.go 'delta == 0 || delta > maxInt') -> garbage output, nil error; test net/punycode/zz_fable3_net_test.go fails with GOARCH=386. #338 fix holds.
- mimesniff, idna (non-table code) read fully, clean.
- ICE-A CONFIRMED (low): net/ice/zz_fable3_net_test.go TestFable3RemotesUnbounded (agent.go:803-822 addRemote no cap; :1271 handleRequest).
- SSH-B CONFIRMED: net/ssh/zz_fable3_net_test.go TestFable3CloseBlockedByStalledWrite (client.go:201-203).
- DTLS-B CONFIRMED (low): net/dtls/zz_fable3_net_test.go TestFable3AppDataQueuedBeforeFinished (conn.go:715-718).
- HTTP3-B CONFIRMED (low): Content-Length vs DATA total not enforced (http3.go Body.Read 497-553; transport.go:443-446); test TestFable3ContentLengthNotEnforced.
- outputs staged in /root/work/net-out (gen.py -> FABLE-3-NET.json, findings-data.json); 12 findings NET-1..12. Remaining: wait fuzz2, write REPORT-3-NET.md, copy to mount, remove worktree.
- outputs copied to mount; remaining: verify after 10s, remove worktree
- DONE: worktree removed; report REPORT-3-NET.md, findings/FABLE-3-NET.json, repro tests on mount; local copies in /root/work/net-out.
