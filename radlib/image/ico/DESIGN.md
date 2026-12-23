# image/ico: API sketch

Status: implemented in `image/ico` (Stable since radgo 0.4, radlib #342,
2026-12-17). This file is the design record; where it and the package
doc differ, the package doc is right. Changes made at implementation:

- **Encoding added** (#342 asks for it): `Encode` and `EncodeCursor`
  write 256-pixel entries as PNG and smaller ones as 32-bit BMP with an
  AND mask set where alpha is zero; `MaxEncodeSize` is 256.
- Open question 1 taken as recommended: a size byte of 0 accepts the
  entry's own size.
- `Decode` from an `io.Reader` skips to the chosen entry and refuses one
  starting more than 64 MiB into the stream.
- **Not done yet:** the Chrome/Firefox oracle and the real-world icon set
  (section 8). Tests use icons written by Pillow and ImageMagick
  (testdata/gen.py, decoded by Pillow), hand-built directories, and the
  scoring rules of section 3.

## 1. Goals and non-goals

Goals (Stage 1):
- ICO and CUR files, with each entry stored as a DIB (with AND mask) or
  as PNG.
- The browser's choice of entry:
  - `Largest` for `<img>` and CSS images, and for `image.Decode`;
  - `Select` for favicons at a device pixel size;
  - `PixelSize` to turn a CSS size and devicePixelRatio into pixels.
- Cursor hot spots, for CSS `cursor: url(x.cur)` later.
- Registration with `image.Decode` under "ico", with both magic numbers.

Non-goals:
- Encoding.
- Animated cursors (`.ani`, RIFF).
- Decoding several entries into a multi-resolution image object. The
  caller decodes the entries it picks with `DecodeEntry`.
- Incremental display of one entry. Icons are small, so
  `image/incremental` decodes ICO only once the data is complete.

## 2. Sources

- Microsoft: [Icons](https://learn.microsoft.com/en-us/previous-versions/ms997538(v=msdn.10))
  (ICONDIR, ICONDIRENTRY; the PNG entries came with Vista).
- Chromium `image-decoders/ico/ico_image_decoder.cc` (BMP entries through
  BMPImageReader with `is_in_ico`) and
  `components/favicon_base/select_favicon_frames.cc` (favicon scoring).
  Both read at main on 2026-12-08.
- Firefox `image/decoders/nsICODecoder.cpp` (gecko-dev master).
- WHATWG HTML [link type "icon"](https://html.spec.whatwg.org/multipage/links.html#rel-icon):
  how `sizes` and the user agent choose among icons. Choosing an entry
  inside one file is left to the user agent.

## 3. Behaviour

| Topic | Chromium | Firefox | This package |
|---|---|---|---|
| Header | reserved word not checked; type 1 or 2; count > 0 | same | same (the `image.Decode` magic does require reserved 0), plus `MaxEntries` |
| Size byte 0 | 256 | "unsized": uses the entry's own size | 256 in `Entry`; decode accepts the entry's own size (open question 1) |
| Bit count | ICO: `wBitCount`, or derived from the colour count when 0; CUR: 0 (the field holds the hot spot) | from the entry header | Chromium |
| Entry offset inside the directory | fail | fail | fail (`ErrFormat`) |
| Entry past end of data | entry not received | | `io.ErrUnexpectedEOF` from `DecodeEntry` |
| PNG detection | first 4 bytes `\x89PNG` | 8-byte signature | 8-byte signature (a 4-byte match with a bad tail fails either way) |
| PNG size check | must equal the directory size | expected size passed to the PNG decoder | equal, except a size byte of 0 |
| BMP entry rules | V3+ only, height halved, 32 bpp BI_RGB alpha used, AND mask when no alpha | 40-byte header only (asserted) | `bmp.DIBIcon` (Chromium) |
| `<img>` entry | sorted by area, then bit count; frame 0 shown | biggest by area and bit count, or best for an explicit size | `Largest` |
| Favicon entry | `SelectFaviconFrames` scoring per scale | | `Select` |
| Hot spot | per entry | biggest entry's | per entry |

**Select scoring**, copied from `GetCandidateIndexWithBestScore`. Let
`px` be the desired size and `avg` the mean of the entry's width and
height.
- Exact match: score 1.
- Any edge >= 8*px: `min(1, px/avg) * 0.01`.
- Both edges >= px (downscale): `px/avg * 0.01 + 0.15`.
- Otherwise (upscale): `min(1, avg/px) * 0.01 + 0.1`.

The highest score wins. On equal scores the first candidate wins, and
candidates are taken in `Largest` order. Chromium asks for 16 CSS px
times each supported scale factor, so niton calls
`Select(entries, PixelSize(16, dpr))`.

## 4. Data model

- `Info{Kind, Entries}`. `Entry` holds:
  - the directory size (a stored 0 becomes 256);
  - `Colors`;
  - `BitCount`, normalised as in Chromium;
  - `HotSpot` (cursors only);
  - `Offset` and `Size` as int64;
  - `Encoding`, set once the entry's first bytes are present.
- `Kind` and `Encoding` are typed. A zero `Kind` never comes out of
  Parse, and `EncodingUnknown` means "not received yet".
- Decoded entries are `*image.NRGBA` in the entry's colour space. A PNG
  entry with an iCCP chunk is not converted. Browsers do convert it, but
  favicons with profiles are rare. See open question 3.

## 5. Concurrency and ownership

As in `image/bmp`: `Decoder` holds options only and is safe for
concurrent use. Results belong to the caller. `Largest`, `Select` and
`PixelSize` are pure functions.

## 6. Plugging into radlib

- `image/bmp` (this branch): `(*bmp.Decoder).DecodeDIB(data,
  bmp.DIBIcon)` with `MaxPixels` passed through. bmp's `ErrFormat`,
  `ErrTooLarge` and `ErrUnsupported` are returned unwrapped.
- `image/png` (stdlib): `png.DecodeConfig` first, to check the size
  against `MaxPixels` and the directory, then `png.Decode`. The result is
  converted to NRGBA (16-bit to 8-bit with rounding, as Chromium's PNG
  path does).
- `image` (stdlib): `RegisterFormat("ico", "\x00\x00\x01\x00", ...)` and
  `"\x00\x00\x02\x00"`. `net/mimesniff` already sniffs both as
  `image/x-icon`.
- `image/incremental`: `FormatICO` buffers everything and decodes at
  Close, using `Select` when `Options.ICOSize` is set and `Largest`
  otherwise.

## 7. Limits for untrusted input

- `MaxEntries` (default 4096) caps the directory, so at most 64 KiB is
  read for it. Above the cap the result is `ErrTooLarge`, not silent
  truncation.
- `MaxPixels` (default 2^24) caps each entry. The check runs before
  allocating: on the DIB header (through bmp) and on the PNG IHDR.
- `Decode` from an `io.Reader` reads the directory, then up to
  `Offset+Size` of the chosen entry, and stops there. `Size` is capped
  at `4*MaxPixels + 1 MiB`.
- Only the entry that is chosen gets decoded.

## 8. Conformance and test plan

1. Unit files built in Go: one entry and many, BMP and PNG entries,
   1/4/8/24/32 bpp, AND masks with and without alpha, a size byte of 0,
   entries past EOF, an offset inside the directory, CUR hot spots.
2. Selection tests that port the cases of Chromium's
   `select_favicon_frames_unittest.cc` to `Select`. The scores are
   compared exactly.
3. Chrome oracle: a set of real favicons (with redistribution rights,
   such as icons from MIT/Apache projects), rendered in Chrome at
   devicePixelRatio 1 and 2 with `<img>` drawn to a canvas. The result
   is checked in as PNG, as for bmpsuite. Firefox is run in the same way
   to record the differences.
4. Fuzzing: `FuzzDecode` (Parse plus decoding the Largest entry), with
   seeds from the unit files and bmpsuite DIBs wrapped in an ICO
   directory.

## 9. Risks

- Some favicon sets rely on the Firefox "unsized" rule, such as 512 px
  PNG entries stored with size byte 0. Chromium rejects those, so the
  choice is visible either way. See open question 1.
- Small: about 400 lines plus tests.

## 10. Open questions

1. **Size byte 0 with a larger entry.** Chromium fails the entry and
   Firefox accepts it. *Recommendation:* accept it, with Width and
   Height taken from the entry, and fail on every other mismatch, as
   both browsers do.
2. **Which entry `<img>` shows.** *Recommendation:* `Largest`, as
   Chromium does. Firefox picks by the drawn size only when it decodes
   to an explicit size, which niton does not do in Stage 1.
3. **iCCP in PNG entries.** *Recommendation:* return the image as
   stored. `image/incremental` applies the profile; it gets the profile
   from `(*apng.Decoder).Parse`, whose `Info.ICC` already holds the
   iCCP profile.
