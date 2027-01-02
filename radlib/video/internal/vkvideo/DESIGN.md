# Video decoding on Linux

`vkvideo` decodes H.264, H.265, VP9 and AV1 on the graphics card, for
`radlib/video/decode`. It gives out `video.Frame`s in ordinary memory, or on
the card with `Options.KeepOnCard`.

## Why Vulkan Video

- It works with NVIDIA's own driver and with Mesa's for AMD and Intel. VA-API
  has no driver from NVIDIA. `../vaapi` is for cards that have only that.
- RadUI draws with Vulkan, so a frame can go to the renderer without leaving
  the card.
- The driver only decodes. Everything about the stream is ours, in plain Go,
  and the same on every card.

A Go program without cgo can't load a C library, so every Vulkan call is made
by the helper process of `internal/chelper`, one for each decoder. The calls
of a frame go over in one batch. A driver that crashes takes the helper with
it, not the app: the decoder then gives `ErrLost`.

## The parts

| Where | What |
|-------|------|
| `internal/h264`, `h265`, `vp9`, `av1hdr` | Headers, reference pictures and output order. They know nothing of Vulkan. |
| `stream.go` | The seam: a `codec` turns a packet into `step`s, each a `picture` to decode and `event`s (show this frame, forget that one). |
| `codec.go`, `h264.go`, `h265.go`, `vp9.go`, `av1.go` | One `codec` for each format. They write the `StdVideo` structs. |
| `open.go`, `caps.go` | The choice of the card, and what its driver can do for a stream. |
| `session.go`, `memory.go` | The session with its images, bitstream buffers and parameters; memory for the frames. |
| `decode.go`, `record.go` | The `Decoder`: sends jobs, watches them, gives out frames. |
| `card.go` | Frames that stay on the card: their images, and loading them after all. |
| `types*.go`, `api.go` | The part of the Vulkan headers that is used. |

## The way of a frame

1. The codec reads the packet's headers and says what to decode, to which
   slot, and from which others. Slices and tiles stay where they are in the
   packet.
2. `send` copies them into shared memory, and the helper from there into a
   buffer that the card reads.
3. One command buffer decodes the picture and copies it to a buffer. If the
   decode queue can't copy, a second one does it on another queue. The two
   fields of a frame go together.
4. If the driver has `VK_EXT_external_memory_host` and takes our memory, that
   buffer is the frame's memory in the app, and nothing else is copied. If
   not, the helper copies once from cached memory. The two differ in speed
   only.
5. The frame comes out when the codec says that it is to be shown and its job
   is done.

Up to four jobs are on their way at once (`maxFlying`). `Decode` returns
without waiting unless four are. A timeline semaphore for each queue counts
the jobs that are done.

Memory of frames is used again after `Release`, and after the garbage
collector found a frame that nobody released. It outlives the decoder.

## Decisions

- **Slot or own output.** Where the driver can show the reference picture
  itself (coincide), that is used: less memory, and no second write. A copy on
  another queue would hold up the next picture then, and film grain would get
  into the references, so these two decode to images of their own (distinct)
  if the driver can.
- **Size.** H.264 and H.265 get a new session when the size changes. VP9 and
  AV1 may refer to pictures of another size, so theirs only grows.
- **Missing references.** H.264 and H.265 decode on with an error for the
  packet, as one can do so after a cut or a loss. VP9 and AV1 can't.
- **Film grain** is the driver's if the profile has it. Otherwise the picture
  comes without it.
- **Layers.** Of the pictures that one packet shows (VP9 and AV1 with layers),
  the last one counts.
- **Not supported:** 4:2:2, 4:4:4 and 12 bits, for which `video.Frame` has no
  layout that drivers give out, and pictures smaller than the driver's
  minimum. That is `ErrUnsupported`, with the driver's name and, for Mesa
  without H.264 and H.265, what to install.

## When things go wrong

Damaged headers give `ErrData` before anything goes to the driver. What the
driver is told always fits: slots exist and are in use, sizes are in range,
offsets are inside the buffer. A picture that the card says it couldn't decode
gives `ErrData` too. A card that takes ten seconds for a picture, a lost
device and a dead helper give `ErrLost`; the caller opens a new decoder.

## Tests

- `layout_test.go` compares structs and numbers with Vulkan's headers, by way
  of `testdata/layout.txt`.
- `names_test.go` changes each field of a parsed header, and looks that the
  field of the same name changes in what the driver gets.
- `fake_test.go` runs all codecs over `testdata/fakevideo.c`: a Vulkan layer
  over Mesa's software driver that claims to decode. It knows the pictures of
  the clips by their bitstream, checks slots, layouts, sizes and the order
  between queues, and writes ffmpeg's pictures where the decoded ones belong.
  Vulkan's validation layer runs above it for H.264 and H.265.
- `cards_test.go` is for real cards. `testdata/kit.sh OUT.tar.gz` packs it.

The fake doesn't decode, so only a real card shows that the numbers in the
`StdVideo` structs make sense to a driver.

## Frames that stay on the card

The renderer has a Vulkan device of its own in another helper. With
`KeepOnCard` step 3 copies the picture into two images, one for each plane, and
their memory is exported as file descriptors (`VK_KHR_external_memory_fd`).
The renderer imports them, which needs the same card and the same driver.
Images of the decoder itself won't do: it has few and wants them back, and most
drivers can't export those.

- A frame comes out when its job is done, so no semaphore goes along.
- `video.Frame.Load` copies the images to ordinary memory. Who asks for that
  once will ask again, so the next 30 frames are ordinary ones from the start.
- `Close` loads the frames that are still out, as nobody could do it later.
- A driver that can't export such images gives ordinary frames.
