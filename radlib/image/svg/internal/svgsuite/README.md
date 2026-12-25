# Checking package svg against the public suites

`svgsuite` draws a folder of SVG files with package svg, Chrome and
librsvg and counts the pixels that differ. The suites' files are not in
this repository; this page says how to get them and what came out.
Results as of December 25, 2026, with Chrome's fonts and ours the same
(the system's), at two pixels per px. A file is "like Chrome" when at
most 0.1 % of the pixels differ by more than 40 of 255 in a channel.

| Files | Compared | Like Chrome |
|---|---:|---:|
| web-platform-tests `19b197d4`: svg, css/filter-effects, css/css-masking | 760 | 704 |
| Oxygen, Breeze, Devicon, OpenMoji, PlantUML, Mermaid, Matplotlib | 694 | 633 |
| Fluent Emoji, country-flags, flag-icons, Noto Emoji, logos, svgwg, draw.io, Kubernetes' website | 554 | 491 |
| ggplot2, SVGO, Batik, OpenStreetMap Carto, D2, Vega-Lite, Papirus, Adwaita | 524 | 363 |

The resvg suite has a test of its own, `TestResvg` in the package, with
the list of what matches in `testdata/resvg-pass.txt`: 1,754 of 1,854
(commit `41e156d1`).

## Running it

    git clone --depth 1 --filter=blob:none --sparse https://github.com/web-platform-tests/wpt
    git -C wpt sparse-checkout set svg css/filter-effects css/css-masking resources fonts images
    go run ./radlib/image/svg/internal/svgsuite -root wpt -only svg/,css/ -out /tmp/svgsuite -sheets

    git clone --depth 1 https://github.com/linebender/resvg
    RESVG_TESTS=$PWD/resvg/crates/resvg/tests/tests go test -v -run 'TestResvg$' ./radlib/image/svg

Drawings from other repositories find more than the suites do: a set of
80 or so from one program shows what that program writes. Sort
`result.txt` by the first column and look at the largest differences.

## What still differs from Chrome

In the W3C's tests, 22 files are about text in several lines
(`inline-size` and forced line breaks), and 11 are pictures that other
tests are compared with: one has a `<foreignObject>`, the others differ
for the reasons given here for their tests. The other 23:

| Files | Why |
|---|---|
| `gradient-`, `pattern-`, `marker-external-reference`, `marker-data-uri-reference`, `use-external-use`, `use-same-origin` | references into other files are not supported |
| `external-resource-inline-sheet-helper` | `background-image` on the outermost `<svg>` is not supported |
| `requiredextensions-xhtml` | `<foreignObject>` is not supported |
| `outermost-svg-sizing-viewport-units` | the tool's window; the size of the picture is the caller's |
| `gradient-`, `pattern-inheritance-not-in-rendertree-01` | tentative tests; Chrome takes nothing from a gradient that stands where none may |
| `marker-path-022`, `-023`, `pathlength-003`, `textpath-shape-001`, `image-sizing-min-content` | ours match the reference pictures, Chrome's don't |
| `paint-order-text-decorations`, `text-decoration-zero-width-fragment-stroke`, `dominant-baseline-central-large-font-size` | place and thickness of underlines: ours are the font's |
| `currentColor-override-pserver-stroke` | a stroke wider than its circle, see below |
| `paint-order-003`, `pattern-viewbox-01` | edges and glyphs a part of a pixel off |
| `image-large-bitmap` | the PNG file has more pixel data than its size needs, which Go's image/png refuses |

Elsewhere, besides text that falls differently between pixels:

- draw.io's and Mermaid's labels are HTML in a `<foreignObject>`: ours
  has draw.io's plain text and nothing for Mermaid.
- Animated diagrams are drawn as if they had no animation.
- Chrome draws a broken picture where an image can't be loaded, ours
  nothing.
- Chrome makes a stroke wider than 2^25 px narrower, ignores
  `feDisplacementMap` with a map from another file, and leaves a circle's
  stroke hollow that is wider than the circle.
- `vector-effect: non-scaling-stroke` with `pathLength`, the direction of
  markers at the ends of arcs, `feTurbulence` with `stitchTiles`, and
  masks and markers that contain themselves follow the specification or
  resvg, not Chrome.
