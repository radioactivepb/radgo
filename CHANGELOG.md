# Changelog

All notable changes to radgo, the one repo and one Go module `git.radon.win/radon/radgo` that holds RadLib (`radlib/`) and RadUI (`radui/`). New release notes are in `release/vX.Y.Z-notes.md`; old ones are in `release/archive/`. Versions follow semantic versioning; the tag is `vX.Y.Z`.

## Version map

radgo restarted at v0 when RadLib and RadUI were combined (Josh's decision). The old repos radlib-go and radui-go had the same version numbers; the old tags are kept as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.

| radgo | RadLib and RadUI (old repos) |
| --- | --- |
| 0.2.0 | 2.0.0 (no tag in radgo) |
| 0.2.1 | 2.0.1 fixes (first radgo tag) |
| 0.3 | 2.1 |
| 0.4 | 2.2 |

## Unreleased (0.5)

### RadLib
- image/svg (#92): vertical text. `writing-mode` (the CSS modes, the sideways ones included, and SVG 1.1's `tb`) and `text-orientation` are drawn as in Chrome, with the font's vertical glyphs and metrics; such text was left out before.
- image/svg (#92): synthetic bold. Text of weight 600 or more in a face that is not bold is drawn with thicker outlines, as in Chrome, without changing advances; `font-synthesis: none` turns it and synthetic oblique off.
- image/svg (#92): `@font-face` rules in the document and in `Options.Sheets` are used: `url()` and `local()` sources, sfnt, WOFF and WOFF2, with weight, style, stretch and `unicode-range`. A font is loaded when text needs it, through `data:` URLs or `Options.Load`, and counts against the image data budget. `NewFontSet(nil, nil)` draws with the document's own fonts only.
- font/shape (#92): `Options.Work` bounds the work of several `Shape` calls together, for fonts that cannot be trusted.
- font/woff (#92): `Options.SkipMetadata` leaves a font's metadata packed, for programs that do not use it.
