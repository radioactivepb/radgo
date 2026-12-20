# Regenerates zxing.json: QR symbols from zxing-cpp's encoder (whose mask
# choice follows ZXing's penalty rules) for encoder tests.
#   /root/venv/bin/python gen_zxing.py > zxing.json
import hashlib, json, sys
import numpy as np
import zxingcpp

texts = ["01234567", "8675309", "1", "12345678901234567890", "0" * 100, "9" * 500,
         "HELLO WORLD", "ABC-123 $%*+./:", "A" * 77, "Q" * 400,
         "hello, world", "https://example.com/path?q=1", "x" * 200, "lowercase text needs byte mode",
         "the quick brown fox jumps over the lazy dog " * 20]
POS = [(8, 0), (8, 1), (8, 2), (8, 3), (8, 4), (8, 5), (8, 7), (8, 8), (7, 8),
       (5, 8), (4, 8), (3, 8), (2, 8), (1, 8), (0, 8)]
out = []
for text in texts:
    for ec in range(8):
        img = np.array(zxingcpp.write_barcode(zxingcpp.BarcodeFormat.QRCode, text, quiet_zone=0, ec_level=ec))
        rows = ["".join("1" if p < 128 else "0" for p in r) for r in img]
        f = sum((rows[y][x] == "1") << i for i, (x, y) in enumerate(POS)) ^ 0x5412
        case = {"text": text, "level": "MLHQ"[f >> 13], "mask": (f >> 10) & 7,
                "version": (len(rows) - 17) // 4,
                "sha256": hashlib.sha256("\n".join(rows).encode()).hexdigest()}
        if case not in out:
            out.append(case)
json.dump({"zxing-cpp": zxingcpp.__version__ if hasattr(zxingcpp, "__version__") else "", "cases": out},
          sys.stdout, separators=(",", ":"))
