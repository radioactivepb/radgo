# Bug hunt v2b: NET (radlib-go v2 4bf4b58d) -- net/ftp, net/socks, net/netrc, auth/sasl

Worker: engineer-reviewer/security-auditor role, Opus 5.5. Worktree /root/work/wt-NET (detached origin/v2; reference clones were under /root/work, not /home/user/work).
Count: high 0, medium 0, low 2 (both net/ftp, both gaps in the earlier N5 fix).

## NET-1 (low, bug) net/ftp: 1xx reply to EPSV or EPRT leaves the Conn usable and out of step
- Where: net/ftp/data.go:79-92 (passive, EPSV via c.cmd, 1xx -> `default:` ReplyError), data.go:197-205 (active, EPRT via c.cmd, 1xx treated as "not 2xx" -> PORT sent, reads EPRT's final reply).
- What: N5's fix fails the Conn on an unexpected 1xx only in `expect` (ftp.go:614-619). These two paths bypass expect; `check` (ftp.go:408) keeps the Conn for a ReplyError. doc.go claims a 1xx to a non-transfer command makes the Conn unusable.
- Trigger: server answers EPSV/EPRT with "150 ..." then the final reply.
- Impact: every later command reads the previous command's reply (wrong results from Size/CurrentDir etc.). Hostile/odd server only.
- Evidence: TestV2BEPSVPreliminaryDesync -> `CurrentDir: ftp: PWD: 229 Entering Extended Passive Mode (|||1|)`; TestV2BEPRTPreliminaryDesync -> `List: ftp: LIST: 200 PORT ok`, `CurrentDir: ftp: PWD: 550 no such file`. Both FAIL.
- Fix: fail the Conn on r.Code/100 == 1 in passive and active, as expect does.

## NET-2 (low, bug) net/ftp: extra 1xx before a transfer's final reply desyncs the Conn
- Where: net/ftp/data.go:370-379 finishTransfer; same single read at data.go:537 (doFinish abandon), 593 (store abort), 654 (list over limit).
- What: a 110 restart marker or second 150 is returned as the transfer's ReplyError and the Conn kept usable; the 226 is read by the next command. The earlier N5 named finishTransfer; the fix did not touch it.
- Evidence: TestV2BFinishTransferPreliminaryDesync -> `List: [] ftp: LIST: 110 MARK 1 = 1`, `CurrentDir: ftp: PWD: 226 done`. FAIL.
- Fix: loop past 1xx (bounded) until a final reply, or fail the Conn on a 1xx there.

Repro: repro-tests/radlib-go/net/ftp/zz_v2b_net_test.go; `go test -count=1 -v -run TestV2B ./net/ftp` (3 FAIL).

## Earlier v2 fix check (bughunt-v2-radlib-net.md)
- N1 reader Close race: holds (TestConcurrentReaderClose -race -count=3 ok; sync.Once + mutex in reader).
- N2/N3 ftp MaxListSize/MaxReplySize overflow: holds (min(...,MaxInt64-1)+1; len(b)-2 > max).
- N4 netrc MaxSize overflow: holds.
- N5 1xx desync: holds for expect() only; FAILS in siblings -> NET-1 (EPSV/EPRT), NET-2 (finishTransfer and post-transfer reads).
- N6 active one-connection: documented in doc.go (accepted choice), IPv6 zone kept (zoneSuffix). Not re-filed.

## Checked, no bug found
- net/ftp: PASV/EPSV address handling (PASV address ignored unless UsePASVAddress, documented), parsers, CR/LF/NUL refusal on every path incl. login, reply bounds, STARTTLS buffer discard, PASS/ACCT masking (case-insensitive).
- net/socks: exact-length reads, bounds, RFC 1929 lengths/version, method-choice checks, ctx/AfterFunc handling (stop() false -> ctx error).
- net/netrc: scanner, quoting, macdef, size limit; permissions deliberately unchecked (documented).
- auth/sasl: no SCRAM/channel binding in this package (doc says so); PLAIN NUL, OAuth 0x01, saslname escaping, port range, oneShot/LOGIN/CRAM step logic.

## Suspected (not confirmed)
- net/ftp begin/end (ftp.go:380-396) and reader.doFinish (data.go:539-550): when ctx is cancelled just as a call finishes, stop() returns false but the AfterFunc goroutine may still run SetDeadline(past) after end() reset the deadline, or after the next call's begin set its own; the next call could then time out and fail the Conn. Narrow race; not reproduced.
- net/ftp accept (data.go:283-287): resetting the ctrl read deadline to ctx's deadline can undo a past deadline set by begin's AfterFunc when ctx is cancelled in that window; later control reads (finishTransfer) then wait unbounded. Narrow race; not reproduced.
- auth/sasl oneShot.Next (sasl.go): after an initial response, XOAUTH2/OAUTHBEARER answer two error challenges with onError (steps <= 2) instead of one. Harmless in practice.
