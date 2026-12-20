# Bug hunt v2: radlib-go net/ftp, net/socks, net/netrc, auth/sasl

Reviewer: bh2-net (engineer-reviewer + engineer-qa, Opus 5.5). Base: origin/v2 at d645313e (worktree ~/work/wt/bh2-net, detached).
All four packages are new on v2 (not on main), so no finding applies to 1.x. Open issues checked (15 open, none on these packages).

Count: high 0, medium 1, low 5.

| id | sev | package | file:line | bug | proof | fix | on main? |
|----|-----|---------|-----------|-----|-------|-----|----------|
| N1 | medium | net/ftp | net/ftp/data.go:432-470 | Closing a Retrieve reader from another goroutine while a Read is blocked runs finish() twice; the second one waits for a second final reply that never comes, holding c.mu: reader.Close (or the Read) hangs forever and every later call on the Conn hangs too (only Conn.Close gets out). Also unsynchronised r.done. | probe TestProbeConcurrentReaderClose: "reader Close hung", "PWD hung: c.mu held by the second finish" | S: guard reader state with a mutex/once so only one finish reads the reply; the other returns the stored result | no |
| N2 | low | net/ftp | net/ftp/data.go:609 | MaxListSize = math.MaxInt64 (a natural "huge" value) overflows `c.maxList+1` to a negative LimitReader: List/NameList silently return no lines and no error. | probe TestProbeMaxListOverflow: lines=[] err=nil, want 2 lines | S: cap at MaxInt64-1 or skip the limit when maxList == MaxInt64 | no |
| N3 | low | net/ftp | net/ftp/ftp.go:514 | MaxReplySize = math.MaxInt overflows `max+2`: every reply is ErrTooLarge, Dial always fails ("reply line over 9223372036854775807 bytes"). Same on 386 with MaxInt32. | probe TestProbeMaxReplyOverflow | S: compare `len(b)-2 > max` | no |
| N4 | low | net/netrc | net/netrc/netrc.go:124 | MaxSize = math.MaxInt64 overflows `max+1`: LimitReader reads nothing, Lookup returns ok=false, err=nil for a file that has the entry. | probe TestProbeMaxSizeOverflow (net/netrc) | S: same as N2 | no |
| N5 | low | net/ftp | net/ftp/ftp.go:603-616 (expect), data.go finishTransfer | A 1xx preliminary reply to a non-transfer command (or a second 1xx before a transfer's final reply) is returned as a ReplyError but the connection is kept "usable", so the real final reply is read by the NEXT command: the session is off by one from then on (Delete -> "150", then CurrentDir -> ReplyError "PWD: 250 deleted"). RFC 959 4.2 says a 1yz reply is followed by another reply. | probe TestProbePreliminaryDesync | S: in cmd/readReply loop past 1xx for non-transfer commands, or mark the conn failed on an unexpected 1xx | no |
| N6 | low | net/ftp | net/ftp/data.go:118-130 (accept), 225-230 (ready) | Active mode accepts exactly one connection; a connection from the wrong IP fails the call with ErrProtocol, which check() treats as fatal, closing the control connection. Anyone who can reach the announced EPRT/PORT port (sent in clear text without TLS) and connects first kills the transfer and the session. Also data.go:174 drops the IPv6 zone of a link-local control connection (`local.IP.String()`), so Listen on fe80::... fails. | reasoning (file:line); the 127.0.0.2 wrong-peer test (TestActiveWrongPeer) shows the ErrProtocol path | M: keep accepting until a peer with the server's IP or ctx/Close; use local.Zone in the listen address | no |

## Details

### N1 (medium) concurrent reader Close deadlocks the Conn
`reader.Read` and `reader.Close` both call `finish`, which locks c.mu and reads one control reply (226/426), bounded only by ctx. `r.done` is a plain bool, so when Close is called from another goroutine to abort a blocked Read (the usual way to abandon an io.ReadCloser body, as net/http allows), Close's finish closes the data connection, which unblocks the Read, whose error path calls finish(false) again. Whichever runs second calls readReply for a reply the server never sends and blocks with c.mu held. With a background ctx this is forever: reader.Close never returns and CurrentDir/any call blocks on c.mu. Conn.Close still frees it. The docs do not forbid concurrent Close on the reader, and the Conn doc says Close may be called from any goroutine, so callers will do this.
Probe output (go test -race -run Probe ./net/ftp):
```
zz_probe_test.go:89: reader Close hung
zz_probe_test.go:93: blocked Read returned: ftp: RETR: read tcp ...: use of closed network connection
zz_probe_test.go:103: PWD hung: c.mu held by the second finish
```
Fix: a sync.Mutex (or sync.Once around finish plus a stored result) in reader, and document that Close may be called concurrently with Read.

### N2-N4 (low) MaxInt limits overflow
`io.LimitReader(x, max+1)` / `len(b) > max+2` overflow when the caller passes the type's max to mean "no practical limit". Results: empty listing with no error (N2), Dial always failing (N3), netrc lookup silently missing (N4). Negative already means unlimited, so this is an edge case, but N2 and N4 are silent wrong results.

### N5 (low) 1xx reply desync
Scripted server replies "150 working\r\n250 deleted" to DELE: Delete returns `ftp: DELE: 150 working`, then CurrentDir returns `ftp: PWD: 250 deleted`. Every later command gets the previous command's reply. Same for finishTransfer if a server sends e.g. "110 restart marker" or a second 150 before 226. Only an odd or hostile server triggers it, but it silently pairs replies with the wrong commands (e.g. Size could return another file's 213).

### N6 (low) active-mode accept
See table. Low because active mode is opt-in and usually used on trusted LANs.

## Checked, no bug found
- net/socks: handshake reads are exact (no over-read into the tunnel), reply bounds, ctx cancel/AfterFunc race on success path, RFC 1929 lengths, SOCKS4 NUL checks, port bounds. Fuzz 120 s clean.
- auth/sasl: PLAIN/LOGIN/CRAM-MD5/XOAUTH2/OAUTHBEARER encoding, error-challenge flow (0x01 / empty reply), NUL/0x01 checks, port range, saslname escaping. Fuzz 120 s clean.
- net/netrc: scanner bounds, quoted/unterminated tokens, macdef skipping (CRLF), default vs machine order, Windows _netrc fallback (logic reviewed, Windows not run). Behaviour of '#' at token start matches curl's parser. Fuzz 120 s clean.
- net/ftp: reply size/line bounds, PASV/EPSV/PWD/MDTM/SIZE parsers, STARTTLS plaintext injection (buffered bytes after 234 are discarded by setCtrl, good), TLS data session reuse, Close during dial/accept/handshake/transfer, Quit with an open reader, active mode over Explicit and Implicit TLS (the control-peek interrupt does not break tls.Conn: probe TestProbeActiveTLS -race -count=20 passes), 386 arithmetic.

## Evidence
- `CGO_ENABLED=0 go vet ./net/ftp ./net/socks ./net/netrc ./auth/sasl` clean; `CGO_ENABLED=1 go test -race -count=20` same pkgs: ok (ftp 5.1s, socks 1.2s, netrc 1.1s, sasl 1.1s); `GOARCH=386 go test -short -count=1` ok; `GOOS=windows go vet ./net/netrc ./net/ftp`, `GOOS=darwin go vet ./net/netrc` clean.
- Fuzz 120 s each, all PASS: ftp FuzzReply (1.6M execs), socks FuzzReply (2.7M), netrc FuzzFind, sasl FuzzNext (3.8M).
- Probes (not committed): ~/work/wt/bh2-net/net/ftp/zz_probe_test.go, ~/work/wt/bh2-net/net/netrc/zz_probe_test.go. Run: `CGO_ENABLED=1 go test -race -count=1 -run Probe -v ./net/ftp ./net/netrc`.
- Not tested: real servers (vsftpd/ProFTPD/Dante), Windows/macOS real machines.
