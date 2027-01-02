# Video decoding on older Linux graphics

`vaapi` decodes H.264, H.265, VP9 and AV1 with VA-API, for
`radlib/video/decode`. That package asks it only if `vkvideo` has no decoder
for the video: Intel's and AMD's cards from before Vulkan Video, and
distributions whose Mesa leaves it out. Read `../vkvideo/DESIGN.md` first. What
is the same isn't repeated here.

## The parts

| Where | What |
|-------|------|
| `../h264`, `../h265`, `../vp9`, `../av1hdr` | Headers, reference pictures and output order. |
| `../hwpic` | What both decoders make of them: the steps of a stream and how its pictures look. |
| `stream.go` | The seam: a `picture` with what it refers to and a function that writes its buffers. |
| `h264.go`, `h265.go`, `vp9.go`, `av1.go` | One `codec` for each format. They write VA-API's parameter buffers. |
| `open.go`, `session.go` | The card, the driver's profile for a stream, its context. |
| `surface.go` | Surfaces, memory for the frames, and surfaces that go to the renderer. |
| `decode.go` | The `Decoder`: sends pictures, watches them, gives out frames. |
| `types.go`, `api.go` | The part of libva's headers (MIT) that is used. |

libva loads the driver, and both live in the helper process of
`internal/chelper`, one for each decoder. A static Go program can't load them
itself.

## The way of a frame

1. `send` writes the parameters and slices of a picture into shared memory, and
   one batch makes the buffers, sends them off and destroys them. Each field of
   an interlaced frame is a picture of its own in the same surface.
2. Up to four pictures are on their way. Each batch asks the driver which are
   done; only the fifth waits, with `vaSyncSurface`, which also says whether
   the card could decode them.
3. `vaGetImage` copies a surface that is to be shown, and the helper copies the
   image to the frame's memory. Drivers without it let the surface be mapped
   (`vaDeriveImage`).
4. With `KeepOnCard`, and if the card is the one that draws, the surface itself
   is exported as a dma-buf and the renderer imports its two planes. Nothing is
   copied then. The surface isn't decoded to before the frame is released. A
   driver that exports compressed planes or another format gives ordinary
   frames.

## Decisions

- **Slice headers.** Drivers want most of their fields, the lists of references
  and weights included, so `../h264` and `../h265` read them whole. Vulkan
  drivers read them themselves.
- **Missing references.** Old drivers read whatever surface number they get. A
  reference that is missing is replaced by the nearest one that is there, or by
  a surface that holds nothing, and the packet has an error. For VP9 and AV1
  there is no decoding without it.
- **Film grain.** The driver writes the picture twice: for later pictures to
  refer to, and with the grain to show.
- **Refused pictures.** VA-API's errors don't say whether the driver still
  works. After 16 refused pictures in a row the decoder is lost.
- **Not supported:** 4:2:2, 4:4:4 and 12 bits.

## Tests

- `layout_test.go` compares structs and numbers with libva's headers.
- `fake_test.go` runs all codecs over `testdata/fakeva.c`, a driver that knows
  the pictures of the clips by their bitstream and looks at what it is told.
  `testdata/fakedrm.c` makes `/dev/null` a card for libva. Both need a C
  compiler and libva's headers (`libva-dev`).
- `ffmpeg_test.go` runs ffmpeg over the same driver and compares every
  parameter that has a meaning with what this package sends.
- `TestKeepDraw` draws such frames with the renderer over Mesa's software
  driver, which has dma-bufs if there is a file `/dev/udmabuf`; an empty one
  will do.
- `cards_test.go` is for real cards: `go test -run '^TestCards$' -v .`, or the
  kit of `../vkvideo/testdata/kit.sh`.
