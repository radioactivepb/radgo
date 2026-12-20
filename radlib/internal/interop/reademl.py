"""Reads .eml files with Python's email package and prints, for each, one
JSON line with the decoded header fields, addresses and leaf parts, for
radlib/net/mailmsg's TestPythonInterop.

    python3 -I reademl.py a.eml b.eml ...
"""
import base64
import email
import email.policy
import json
import sys


def utf8(s):
    # The parser reads raw 8-bit header bytes (RFC 6532 addresses) as
    # surrogate escapes; turn them back into UTF-8 text.
    return s.encode("utf-8", "surrogateescape").decode("utf-8")


def addrs(msg, name):
    h = msg[name]
    if h is None:
        return None
    return [{"name": utf8(a.display_name), "addr": utf8(a.addr_spec)} for a in h.addresses]


def read(path):
    with open(path, "rb") as f:
        msg = email.message_from_binary_file(f, policy=email.policy.default)
    defects = []
    parts = []
    for p in msg.walk():
        defects += [type(d).__name__ for d in p.defects]
        # Header parse defects are kept on each header object.
        for k in p.keys():
            for h in p.get_all(k):
                defects += [k + ": " + type(d).__name__ + ": " + str(d) for d in getattr(h, "defects", ())]
        if p.is_multipart():
            continue
        parts.append({
            "type": p.get_content_type(),
            "disposition": p.get_content_disposition() or "",
            "filename": p.get_filename() or "",
            "cid": p["Content-ID"] or "",
            "body": base64.b64encode(p.get_payload(decode=True) or b"").decode(),
        })
    return {
        "subject": str(msg["Subject"]) if msg["Subject"] is not None else None,
        "from": addrs(msg, "From"),
        "to": addrs(msg, "To"),
        "cc": addrs(msg, "Cc"),
        "bcc": msg["Bcc"],
        "fields": sorted(set(k.lower() for k in msg.keys())),
        "defects": defects,
        "parts": parts,
    }


for path in sys.argv[1:]:
    print(json.dumps(read(path)))
