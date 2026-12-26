# Interop test servers

The Go code in this module depends on nothing but the standard library.
These Python scripts are development tools only: they stand up real
servers, written by other people, so the clients here can be checked
against an independent implementation. Nothing imports or builds them, and
the tests that use them skip unless the environment variables are set.

    python3 -m venv /tmp/venv
    /tmp/venv/bin/pip install asyncssh bcrypt aioquic radicale wsgidav cheroot

## SSH and SFTP

    /tmp/venv/bin/python internal/interop/sshd.py /tmp/sshkeys 2222 &
    SSH_TEST_ADDR=127.0.0.1:2222 SSH_TEST_KEYS=/tmp/sshkeys go test -run TestInterop -v ./net/sftp

`TestInterop` logs in with every private key format `ssh.ParsePrivateKey`
reads (OpenSSH, PKCS#1, SEC1 and PKCS#8, plain and encrypted, for Ed25519,
RSA and the three ECDSA curves), with a password and with
keyboard-interactive; moves 20 MB out and 3.4 MB in over exec channels; and
runs the SFTP operations against a 9 MB file.

Extra arguments pin the algorithms, so each key exchange, cipher, MAC and
host key type can be forced in turn, and the last one makes the server
re-key after that many bytes:

    sshd.py /tmp/sshkeys 2223 diffie-hellman-group14-sha256 aes256-ctr hmac-sha2-256-etm@openssh.com host_rsa 500000

## QUIC and HTTP/3

    openssl req -x509 -newkey rsa:2048 -nodes -keyout /tmp/k.pem -out /tmp/c.pem -subj /CN=localhost -days 30
    /tmp/venv/bin/python internal/interop/h3srv.py /tmp/c.pem /tmp/k.pem 4433 &
    H3_TEST_ADDR=127.0.0.1:4433 go test -run TestLive -v ./net/http3

`TestLiveLossy` sends the same traffic through a relay that drops
`H3_TEST_LOSS` of the datagrams (default 0.05) and delays each by up to
`H3_TEST_JITTER` milliseconds. Per-packet jitter reorders heavily, which
makes the sender's congestion controller back off; expect a 5 MB download
to need more than the test's 60 second budget once jitter passes a few
milliseconds.

## WebDAV, CalDAV and CardDAV

    /tmp/venv/bin/python internal/interop/dav.py /tmp/davdata 5232 8080 &
    WEBDAV_TEST_URL=http://127.0.0.1:8080/ WEBDAV_TEST_USER=me WEBDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav
    CALDAV_TEST_URL=http://127.0.0.1:5232/ CALDAV_TEST_USER=me CALDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav/caldav
    CARDDAV_TEST_URL=http://127.0.0.1:5232/ CARDDAV_TEST_USER=me CARDDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav/carddav

`dav.py` runs Radicale (CalDAV and CardDAV; GPL-3.0, a tool here, never
vendored) on the first port and WsgiDAV (WebDAV class 1 and 2 with dead
properties and locks; MIT) on the second, both with user `me` and
password `pw`, keeping their data under the folder given. Each test works
in its own `radgo-interop-<time>` collection and deletes it. The same
tests run against any other server through the same variables; use an
account where a scratch collection is harmless.

## pion/ (WebRTC reference peer)

`pion/` is a separate Go module (its own go.mod) that wraps Pion v4 as a
reference peer for net/turn, net/dtls, net/sctp and net/webrtc. The
library never imports it. Build and run:

    cd internal/interop/pion && go build -o /tmp/pionpeer .
    RADLIB_PION=/tmp/pionpeer go test ./net/...

Tests that need it skip when RADLIB_PION is unset.

## Mail: Python's email package and aiosmtpd (radgo #18)

`reademl.py` reads `.eml` files with Python's `email` package (the
standard library, `policy.default`) and prints the decoded subject,
addresses, file names and part bodies as JSON. `smtpd.py` runs aiosmtpd
with one port that requires STARTTLS and one with implicit TLS, AUTH
PLAIN and LOGIN for one user, and SMTPUTF8; the test starts it itself
with its own certificate.

    /tmp/venv/bin/pip install --require-hashes -r internal/interop/requirements-mail.txt
    RADLIB_MAILMSG_PYTHON=1 RADLIB_PYTHON=/tmp/venv/bin/python go test -run TestPythonInterop -v ./net/mailmsg
    RADLIB_SMTP_AIOSMTPD=1 RADLIB_PYTHON=/tmp/venv/bin/python go test -run TestAiosmtpdInterop -v ./net/mailsubmit

RADLIB_PYTHON defaults to python3. aiosmtpd does not offer PIPELINING or
ENHANCEDSTATUSCODES, so those are checked by the fake server in the
package tests only. CI's GitHub Linux runner installs aiosmtpd in a venv
from requirements-mail.txt (pinned with hashes) and sets the variables
(scripts/ci-install-tools.sh).

## HomeKit pairing

    /tmp/venv/bin/pip install HAP-python==6.0.1
    /tmp/venv/bin/python internal/interop/hap.py 51826 /tmp/hap.state &
    RADLIB_HOMEKIT_HAP=127.0.0.1:51826 go test -run TestInteropHAP -v ./auth/homekit

Remove `/tmp/hap.state` and restart `hap.py` before each run: an accessory
pairs once. `RADLIB_HOMEKIT_PAIRAP=127.0.0.1:7000` runs the same against the
`server-example` that `make` builds in a clone of
https://github.com/ejurgensen/pair_ap (it needs libevent, libplist, libgcrypt
and libsodium), and AirPlay's transient pairing 300 times.
