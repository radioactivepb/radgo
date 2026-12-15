# Bug hunt 4: image/ (radlib-go main @ 99260141)

## Findings
- IMAGE-1 (high, bug): image/meta/rewrite.go:396-397 rewriteWebP computes canvas w/h as `1 + d4 | d5<<8 | d6<<16` (+ and | same precedence), so Rewrite/Strip of VP8X WebP with e.g. 1024 or 512 wide canvas writes wrong size (1024x768 -> 768x768). Fix: `(d4|d5<<8|d6<<16)+1`.
- IMAGE-2 (medium, bug+security): image/meta/meta.go parseText/parseITXt inflate every zTXt/compressed iTXt (64 MiB cap each) before checking keyword; 6.3 MB PNG = 20.8 s, 15.7 GB allocated in ReadBytes/Strip.
- IMAGE-3 (low, bug): image/meta/summary.go xmpCoord accepts latitude up to 180 (Summary returns lat 120.5).
Repro: image/meta/zz_b4_image_test.go (repro-tests/image/meta/). Details and failing output in findings/image.json.

## Hunt 3 fix check
Copied all hunt 3 repro tests (avif, colorspace, icc, meta, svg, vectorize, xmp) and ran them: all pass. (meta and avif ones had names clashing with the committed regression tests, renamed TestH3*; same outcome.) Near-miss search: same `1 + x | y<<8` precedence pattern grepped repo-wide: only IMAGE-1.

## Coverage
Mutation harness (150 mutations per corpus file; webp DecodeAll/DecodeImage, apng, gifanim, jpegmeta, meta Read+ParseXMP/EXIF/IPTC, exif, iptc, xcursor): no panic, no hang. Random extreme-value fuzz of colorspace conversions, MapToGamut and Parse (500k cases): no hang, no NaN/Inf from Parse. qr.Decode on large noise/odd-bounds images: fast, no panic. Read closely: meta/rewrite.go, meta/summary.go, exif parser, sixel, xcursor (decode+theme), colorspace.go, avif/transform.go.

## Suspected (not confirmed)
- meta rewriteJPEG: second and later 0xED Photoshop segments are dropped wholesale when IPTC is touched (psDone), losing their non-IPTC resources (Strip and Rewrite).
- xcursor parseInherits: a line over 64 KiB makes bufio.Scanner stop silently, Inherits ignored.
- sixel: a repeat run that would pass maxSide is dropped entirely instead of clipped (documented as "dropped").
