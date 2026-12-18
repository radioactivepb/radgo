# Bug hunt 4 findings: net/ (radlib-go main @ 99260141, worktree ~/work/wt-net)

Model: Opus 5.5. Repro tests: reviews/bughunt4-radlib/repro-tests/net/<pkg>/zz_b4_net_test.go.

## NET-1 (medium, bug, security): net/http3: RoundTrip keeps every 1xx interim response with no limit, so a server can grow client memory without bound

- File:line: net/http3/http3.go:425-462 (RoundTrip header loop, `interim = append(interim, resp)` at ~458)
- Status: CONFIRMED (repro test fails)
- What is wrong: RoundTrip loops over HEADERS frames and appends every 1xx response to `interim` with no cap on their number or total size. Each frame may be up to maxFieldSection (1 MiB). A malicious or broken server can send 1xx responses forever, and the client keeps decoding and storing them until the context ends (no deadline means never). net/http stops after 5 1xx responses (`max1xxResponses`) for this reason.
- Trigger: The server answers a request with N HEADERS frames carrying `:status: 103` before the final response.
- Impact: Unbounded memory and CPU on the client from untrusted server input. In the repro, 200,000 small 103 frames (about 90 MB on the wire) grew the heap by 132 MiB, and every one was kept in Response.Interim.
- Evidence: `This repro needs a QUIC server, so it is a separate module that uses quic-go (test-only, outside the repo): mkdir /tmp/h3srv; copy zz_b4_net_go.mod.txt there as go.mod (edit the replace path to a radlib-go checkout) and zz_b4_net_test.go as main_test.go; then `cd /tmp/h3srv && GOFLAGS=-mod=mod go get github.com/quic-go/quic-go@latest && go test -count=1 -run TestB4 .``

```
--- FAIL: TestB4HTTP3UnboundedInterim (2.74s)
    main_test.go:98: status 200, 200000 interim responses retained, heap in use grew by 132 MiB
    main_test.go:100: RoundTrip kept 200000 interim responses: no bound on 1xx responses from the server
FAIL
```
- Suggested fix: Cap the number of interim responses (for example 5 as net/http does, or a small total byte budget) and fail the request with a protocol error past it. Optionally keep only the last few in Interim.
- Repro: repro-tests/net/http3/zz_b4_net_test.go

## NET-2 (medium, bug, security): net/ice: Binding requests are read with attributes that follow MESSAGE-INTEGRITY, so unauthenticated ICE-CONTROLLING / USE-CANDIDATE are obeyed

- File:line: net/ice/agent.go:1241-1242 (`m.Uint64(ICE-CONTROLLING/CONTROLLED)`), 1269 (`m.Uint32(PRIORITY)`), 1295 (`m.Has(USE-CANDIDATE)`)
- Status: CONFIRMED (repro test fails)
- What is wrong: handleRequest verifies MESSAGE-INTEGRITY, then reads ICE-CONTROLLING, ICE-CONTROLLED, PRIORITY and USE-CANDIDATE with Message.Get/Has, which search every attribute, including ones placed after MESSAGE-INTEGRITY. Those are not covered by the MAC (RFC 8489 14.5: agents MUST ignore attributes after MESSAGE-INTEGRITY except MESSAGE-INTEGRITY-SHA256 and FINGERPRINT). FINGERPRINT is keyless, so anyone who can modify a packet can append attributes and recompute it. The stun package even documents `Covered()` for this, but ice does not use it. Related: handleResponse acts on a 487 Role Conflict error response with no integrity check (agent.go:1080-1087).
- Trigger: An on-path attacker takes the peer's authenticated Binding request (which carries ICE-CONTROLLED) and appends ICE-CONTROLLING with a large tiebreaker, or appends USE-CANDIDATE, after MESSAGE-INTEGRITY, then recomputes FINGERPRINT.
- Impact: The attacker can flip the agent's role (both sides end up controlled) or force nomination of a pair the controlling agent did not choose, without knowing the ICE password.
- Evidence: `cp zz_b4_net_test.go net/ice/ && go test -count=1 -run TestB4 ./net/ice`

```
--- FAIL: TestB4ICEUnprotectedAttrsAfterIntegrity (0.00s)
    zz_b4_net_test.go:52: agent switched to controlled because of an ICE-CONTROLLING attribute placed after MESSAGE-INTEGRITY (not authenticated)
FAIL
```
- Suggested fix: Read request attributes from `m.Covered()` (or have stun.Message offer a covered-only Get), and drop a request whose role/nomination attributes appear only after MESSAGE-INTEGRITY. Check integrity on 487 responses before switching role.
- Repro: repro-tests/net/ice/zz_b4_net_test.go

## NET-3 (low, bug, security): net/turn: authenticated requests accept success responses with no MESSAGE-INTEGRITY, or with only MESSAGE-INTEGRITY-SHA256 (never checked)

- File:line: net/turn/turn.go:351-357 (`if key != nil && resp.Has(stun.AttrMessageIntegrity) { CheckIntegrity }`)
- Status: CONFIRMED (repro test fails)
- What is wrong: Once the client has the long-term key, request() checks integrity only when the success response carries MESSAGE-INTEGRITY (SHA-1). A response with no integrity attribute is accepted. A response with only MESSAGE-INTEGRITY-SHA256 is accepted unchecked, even with a wrong MAC. RFC 8489 9.2.5 requires the client to discard (UDP) or fail (TCP) an unauthenticated response.
- Trigger: An on-path attacker who sees the transaction ID answers Allocate (or Refresh, CreatePermission, ChannelBind) with a forged success response that has no integrity, or a bogus MESSAGE-INTEGRITY-SHA256.
- Impact: Attacker-chosen XOR-RELAYED-ADDRESS and LIFETIME are taken as the allocation (the relay candidate given to the peer points at the attacker), and permission or channel-bind successes can be faked.
- Evidence: `cp zz_b4_net_test.go net/turn/ && go test -count=1 -run TestB4 ./net/turn`

```
--- FAIL: TestB4TURNUnauthenticatedSuccessAccepted (0.00s)
    --- FAIL: TestB4TURNUnauthenticatedSuccessAccepted/no_integrity (0.00s)
        zz_b4_net_test.go:49: allocate accepted an unauthenticated success response; relayed address 203.0.113.66:4444 is attacker-chosen
    --- FAIL: TestB4TURNUnauthenticatedSuccessAccepted/bad_MI-SHA256_only (0.00s)
        zz_b4_net_test.go:49: allocate accepted an unauthenticated success response; relayed address 203.0.113.66:4444 is attacker-chosen
FAIL
```
- Suggested fix: When key != nil, require MESSAGE-INTEGRITY or MESSAGE-INTEGRITY-SHA256 on success responses and call CheckIntegrity whenever either is present. Treat a missing or failed check as no response (UDP) or ErrAuth (stream).
- Repro: repro-tests/net/turn/zz_b4_net_test.go

## NET-4 (low, bug, security): net/ssh: LoadKnownHosts ignores the scanner error, so a line over 1 MiB silently drops the rest of the file (including @revoked entries)

- File:line: net/ssh/knownhosts.go:64-90 (loop on `sc.Scan()`; `sc.Err()` never checked)
- Status: CONFIRMED (repro test fails)
- What is wrong: LoadKnownHosts reads each file with a bufio.Scanner whose limit is 1 MiB per line, but never checks sc.Err(). A line longer than that (bufio.ErrTooLong), or any read error, ends the loop early and LoadKnownHosts returns nil error. Every entry after that point is dropped.
- Trigger: A known_hosts file with a line over 1 MiB (a corrupt or hostile file, or a huge comment) before other entries.
- Impact: Swallowed error. Host keys after the line become 'unknown' (callers that prompt or trust on first use may accept a new key), and @revoked lines after it no longer block revoked keys (Check returns KeyUnknownError instead of ErrKeyRevoked).
- Evidence: `cp zz_b4_net_test.go net/ssh/ && go test -count=1 -run TestB4 ./net/ssh`

```
--- FAIL: TestB4KnownHostsLongLineDropsRevoked (0.02s)
    zz_b4_net_test.go:34: LoadKnownHosts returned nil error but dropped the @revoked line after a long line; Check = ssh: no host key for example.com in known_hosts, want ErrKeyRevoked
FAIL
```
- Suggested fix: After the loop, `if err := sc.Err(); err != nil { fh.Close(); return nil, fmt.Errorf("ssh: %s: %w", fh.Name(), err) }`, or skip over long lines and keep reading.
- Repro: repro-tests/net/ssh/zz_b4_net_test.go

## Hunt 3 fix check

Each hunt 3 repro test from repro-tests/net/<pkg>/zz_bughunt_test.go was copied into the worktree package and run with `go test -count=1 -run '^(<its tests>)$' ./net/<pkg>`:
- dnsmsg (#234), http3 (#232), quic (#233), stun (#230, #231): PASS.
- ssh TestBughuntHashedKnownHostsCase (#229): PASS.
- ssh TestBughuntWrite4GiBLoops (#235): hangs, but this is the test harness, not the bug. With the fix, Write sends real 1 MiB chunks from the fake 4 GiB slice, uses up the window and blocks waiting for WINDOW_ADJUST, which the test never sends. Its `c1.Close()` does not wake the window wait, so `<-done` never returns. client.go:806 now computes the chunk in uint64 (`min(uint64(len(p)), ...)`), so the 2^32 truncation is gone. Fix holds.
- turn TestBughuntChannelDataLengthWrapInjects (#236): fails with "turn: payload too large for one TURN message", which is the fix: WriteTo now rejects the oversized payload instead of writing a wrapped length. The test predates the fix's error return. Fix holds.
- Near misses checked: other quic transport parameters (ack_delay_exponent and max_ack_delay are range-checked, ACK delay is clamped), dnsmsg builder lengths (appendName caps labels and the name; QueryEDNS is the only RDLEN writer), ssh Channel.Write siblings (sftp Upload uses 32 KiB chunks), known_hosts plain patterns (already lower-cased; this found NET-4 instead). The hunt 3 ice mDNS-responder leak (LIKELY, not filed) was not re-checked.

## Suspected (not confirmed, not in JSON)

- net/mdns Responder (mdns.go:320-347): it answers any query that reaches its 0.0.0.0:5353 / [::]:5353 socket, including unicast "legacy" queries (source port not 5353) from any source address, and sends the answer back by unicast. RFC 6762 section 11 says to check that the source is on the local link. For ICE mDNS candidates, whose purpose is to hide the host's private IP behind a random .local name, an off-link host that learns the name from SDP could ask the host's public or VPN address on UDP 5353 and get the private address. Not reproducible here: it needs an off-link sender.
- net/http3 (http3.go:383-462 and transport.go:422-452): response field values are not checked for CR, LF or NUL, and they pass into http.Header unchanged (net/http's HTTP/2 client rejects them). Also, DATA or HEADERS frames after trailers are not treated as malformed. Low impact, not confirmed as harmful.

## Coverage

Read: dnsmsg (whole), doh (whole), punycode (whole), idna.go (process/validate/bidi, tested against IdnaTestV2), dtls handshake_server.go and auth.go verifyChain, stun parse/integrity/fingerprint, ice handleRequest/handleResponse, turn request/allocate/handle, sftp client (whole), ssh cipher readPacket, agent.call, knownhosts.go, http3 RoundTrip/Body/transport conversion and AltSvcTransport, altsvc parser and Cache, httpcache status.go, ntlm.go (v1 fallback is documented, not filed), cookiejar store and domain/path logic, websocket Dial and extension negotiation, mdns.
Not reached: quic recv/send internals beyond params and ACK delay (hunt 3 read them), rtp/rtcp/srtp, sse, mimesniff, dataurl, bloburl, url api/percent, hpack/qpack internals (all fuzzed).
