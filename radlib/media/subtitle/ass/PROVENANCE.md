# Where this package comes from

The reading of scripts, the layout, the outlines of borders, the blurs and the
way pictures are put together are translated into Go and adapted from libass
0.17.1 (https://github.com/libass/libass, ISC License, the full notice is in
section 35 of [NOTICE](../../../../NOTICE)):

| Here | There |
|------|-------|
| `script.go` | the styles and headers of `ass.c` |
| `tags.go` | `ass_parse.c` |
| `number.go` | `ass_strtod.c`'s rules, `ass_utils.c` |
| `layout.go`, `ass.go` | `ass_render.c`, and how `ass_shaper.c` cuts text into runs |
| `draw.go` | `ass_render.c`: transforms, keys, filters, clips |
| `outline.go` | `ass_outline.c`, `ass_drawing.c` |
| `stroke.go` | the stroker of `ass_outline.c` |
| `blur.go` | `ass_blur.c`, `c_blur.c` |
| `bitmap.go` | `ass_bitmap.c`, `c_be_blur.c`, `c_blend_bitmaps.c` |
| `font.go` | `ass_font.c`, and how `ass_fontselect.c` compares names |

Not from libass: shaping (font/shape), the order of letters (unicode/bidi),
fonts (font/sfnt, font/sysfont), the rasterizer (image/gfx), the caches and the
limits for scripts from strangers.

`embolden` in `font.go` moves points as FreeType's `FT_Outline_EmboldenXY`
does, which libass uses for fonts without a bold face (FreeType License).

`testdata/libass.png` are pictures drawn by libass 0.17.1, FreeType 2.13.2 and
HarfBuzz 8.3.0, which `TestLibass` compares with. How they are made is in
`testdata/dump.c` and the test.

## What is different

- A letter can be an eighth of a pixel away, from rounding.
- libass takes the widths of letters from FreeType with hinting. Here they are
  rounded in the same way, but the font's own instructions aren't run, and few
  of them matter.
- Text with a \\fe other than 1 is not read in another encoding.
- Lines are broken at spaces, as libass does without libunibreak.
