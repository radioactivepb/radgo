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


def splits_words():
    """Reports whether this Python reads two adjacent encoded words in a
    display name with a space between them. RFC 2047 section 6.2 says that
    space is not part of the text; some releases keep it in names (not in
    unstructured fields). The field is written by hand, so the answer does
    not depend on what is under test."""
    raw = b"To: =?utf-8?q?ab?= =?utf-8?q?cd?= <x@example.com>\n\n"
    msg = email.message_from_bytes(raw, policy=email.policy.default)
    return msg["To"].addresses[0].display_name == "ab cd"


SPLITS_WORDS = splits_words()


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
        "splits_words": SPLITS_WORDS,
    }


for path in sys.argv[1:]:
    print(json.dumps(read(path)))
