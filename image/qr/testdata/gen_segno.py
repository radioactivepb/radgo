# Regenerates segno.json: QR matrices from segno for encoder tests.
#   /root/venv/bin/python gen_segno.py > segno.json
import hashlib, json, segno

cases = []

def digest(rows):
    return hashlib.sha256("\n".join(rows).encode()).hexdigest()

texts = [
    ("01234567", None), ("8675309", None), ("0" * 100, None),
    ("HELLO WORLD", None), ("ABC-123 $%*+./:", None), ("A" * 300, None),
    ("hello, world", None), ("https://example.com/path?q=1", None),
    ("x" * 1000, None), ("lowercase text needs byte mode", None),
    ("9" * 7089, "l"),
]
for text, only in texts:
    for err in (only,) if only else ("l", "m", "q", "h"):
        for mask in (None, 0, 5):
            try:
                q = segno.make_qr(text, error=err, mask=mask, boost_error=False)
            except Exception:
                continue
            rows = ["".join("1" if m else "0" for m in row) for row in q.matrix]
            cases.append({"text": text, "level": err.upper(), "mask": -1 if mask is None else mask,
                          "version": q.version, "gotmask": q.mask, "sha256": digest(rows)})
# Every version at level M with forced mask, so all tables get used.
for v in range(1, 41):
    q = segno.make_qr("1", version=v, error="m", mask=3, boost_error=False)
    rows = ["".join("1" if m else "0" for m in row) for row in q.matrix]
    cases.append({"text": "1", "level": "M", "mask": 3, "minversion": v, "version": v, "gotmask": 3, "sha256": digest(rows)})
json.dump({"segno": segno.__version__, "cases": cases}, __import__("sys").stdout, separators=(",", ":"))
