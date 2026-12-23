#!/usr/bin/env python3
"""Interop servers for net/webdav, caldav and carddav tests.

Starts Radicale (CalDAV and CardDAV, GPL-3.0, used as a tool only) and
WsgiDAV (WebDAV class 1 and 2, MIT) on 127.0.0.1, both with the user
"me" and password "pw", storing their data under DIR. Stop with Ctrl-C.

    dav.py DIR [RADICALE_PORT [WSGIDAV_PORT]]

Defaults: 5232 and 8080. See README.md for the go test commands.
"""
import os
import signal
import subprocess
import sys


def stop(*_):
    raise KeyboardInterrupt


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    signal.signal(signal.SIGTERM, stop)
    root = os.path.abspath(sys.argv[1])
    rport = int(sys.argv[2]) if len(sys.argv) > 2 else 5232
    wport = int(sys.argv[3]) if len(sys.argv) > 3 else 8080
    os.makedirs(os.path.join(root, "radicale"), exist_ok=True)
    os.makedirs(os.path.join(root, "files"), exist_ok=True)
    users = os.path.join(root, "users")
    with open(users, "w") as f:
        f.write("me:pw\n")

    rad = subprocess.Popen([
        sys.executable, "-m", "radicale",
        "--server-hosts", "127.0.0.1:%d" % rport,
        "--storage-filesystem-folder", os.path.join(root, "radicale"),
        "--auth-type", "htpasswd",
        "--auth-htpasswd-filename", users,
        "--auth-htpasswd-encryption", "plain",
        "--rights-type", "owner_only",
    ])

    from cheroot import wsgi
    from wsgidav.wsgidav_app import WsgiDAVApp

    app = WsgiDAVApp({
        "host": "127.0.0.1",
        "port": wport,
        "provider_mapping": {"/": os.path.join(root, "files")},
        "simple_dc": {"user_mapping": {"*": {"me": {"password": "pw"}}}},
        "http_authenticator": {
            "accept_basic": True,
            "accept_digest": False,
            "default_to_digest": False,
        },
        "lock_storage": True,
        "property_manager": True,
        "verbose": 1,
        "logging": {"enable_loggers": []},
    })
    server = wsgi.Server(("127.0.0.1", wport), app)
    print("radicale on http://127.0.0.1:%d/, wsgidav on http://127.0.0.1:%d/" % (rport, wport), flush=True)
    try:
        server.start()
    except KeyboardInterrupt:
        pass
    finally:
        server.stop()
        rad.terminate()
        rad.wait()


if __name__ == "__main__":
    main()
