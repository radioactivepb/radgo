# qr test data

- `zxing.json`: symbols from zxing-cpp 3.2.1's encoder, made by
  `gen_zxing.py` (pip `zxing-cpp`, `numpy`).
- `segno.json`: symbols from segno 1.6.6, made by `gen_segno.py`. segno
  adds a zero byte after the terminator when data and terminator end on
  a byte boundary; the test skips those symbols.
- `zxing/`: four photos from ZXing's blackbox test sets
  (`core/src/test/resources/blackbox/qrcode-3` and `qrcode-6`), Apache
  License 2.0, with their expected text. The full sets
  (raw.githubusercontent.com/zxing/zxing/master/core/src/test/resources/blackbox/qrcode-N/M.png
  and `.txt`) run with `QR_CORPUS=dir go test -run Corpus -v`.
