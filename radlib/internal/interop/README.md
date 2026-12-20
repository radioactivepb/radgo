# Interop test servers

The Go code in this module depends on nothing but the standard library.
These two Python scripts are development tools only: they stand up real
servers, written by other people, so the clients here can be checked
against an independent implementation. Nothing imports or builds them, and
the tests that use them skip unless the environment variables are set.

    python3 -m venv /tmp/venv
    /tmp/venv/bin/pip install asyncssh bcrypt aioquic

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
