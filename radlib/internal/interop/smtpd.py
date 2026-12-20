"""An aiosmtpd submission server for radlib/net/mailsubmit's
TestAiosmtpdInterop: one port with required STARTTLS and one with
implicit TLS, AUTH PLAIN and LOGIN for one user, SMTPUTF8 on.

    python3 -I smtpd.py CERT KEY USER PASSWORD STARTTLS_PORT IMPLICIT_PORT

It prints "READY", then one JSON line for each message it receives, and
runs until stdin closes.
"""
import asyncio
import base64
import json
import ssl
import sys
import warnings

from aiosmtpd.controller import Controller
from aiosmtpd.smtp import AuthResult, SMTP

# aiosmtpd warns about its own use of Session.login_data on each AUTH.
warnings.filterwarnings("ignore", message="Session.login_data")

cert, key, user, password = sys.argv[1:5]
port1, port2 = int(sys.argv[5]), int(sys.argv[6])


class Handler:
    async def handle_DATA(self, server, session, envelope):
        print(json.dumps({
            "mail_from": envelope.mail_from,
            "rcpt_tos": envelope.rcpt_tos,
            "mail_options": envelope.mail_options,
            "data": base64.b64encode(envelope.original_content).decode(),
            "tls": session.ssl is not None,
            "login": session.auth_data.decode() if isinstance(session.auth_data, bytes) else "",
        }), flush=True)
        return "250 2.0.0 OK"


def auth(server, session, envelope, mechanism, data):
    ok = data.login.decode() == user and data.password.decode() == password
    # handled=False: aiosmtpd then answers a failure with 535 itself.
    return AuthResult(success=ok, handled=False, auth_data=data.login if ok else None)


ctx = ssl.create_default_context(ssl.Purpose.CLIENT_AUTH)
ctx.load_cert_chain(cert, key)

common = dict(authenticator=auth, enable_SMTPUTF8=True)
starttls = Controller(Handler(), hostname="127.0.0.1", port=port1, tls_context=ctx,
                      require_starttls=True, auth_require_tls=True, **common)
# aiosmtpd counts only STARTTLS as TLS for AUTH; this port is TLS from
# the first byte.
implicit = Controller(Handler(), hostname="127.0.0.1", port=port2, ssl_context=ctx,
                      auth_require_tls=False, **common)
starttls.start()
implicit.start()
print("READY", flush=True)
sys.stdin.read()
starttls.stop()
implicit.stop()
