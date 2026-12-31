# Reproducing Vulkan Video frame mismatches

Use the bundled fixtures on Linux. Run from the RadGo root with a physical device and its Vulkan driver installed. Leave the fake layer disabled. The commands select the physical card by the name printed by TestCards. Adjust the name filter if needed.

## NVIDIA AV1 (issue #800)

```sh
CGO_ENABLED=0 go test -count=2 -v -run '^TestCards$/NVIDIA/plain/av1/^(sframe.ivf|big-av1.mp4)$' ./radlib/video/internal/vkvideo
```

On an RTX 4090 with driver 620.85.02, sframe.ivf differed at frames 4–9 of 10. big-av1.mp4 differed at 5–7, 9–15, 17, 19, 21 and 23 of 24. Both runs on 617da2189 gave the same frame indices. Compare the first differing frame to the last matching frame, including the reference slots used for prediction.

## AMD VP9 10-bit (issue #801)

```sh
CGO_ENABLED=0 go test -count=2 -v -run '^TestCards$/AMD/plain/vp9/^vp9-10.mp4$' ./radlib/video/internal/vkvideo
```

On RADV RAPHAEL_MENDOCINO with Mesa 26.3.2, only frames 0 and 16 matched in both runs on 617da2189. The same differences appeared with distinct images, a separate copy queue and import disabled. Compare against the 8-bit VP9 clip and check luma and chroma separately.

## Interpreting a run

Check the individual clip results. A skipped clip or a filter matching no devices gives no evidence of correct decoding. A mismatch identifies a difference from the reference frames. Whether the driver or RadGo causes it remains open. Keep the reference checks enabled.

For the complete physical matrix run `CGO_ENABLED=0 go test -count=1 -v -run '^TestCards$' ./radlib/video/internal/vkvideo`. The simulated layer instead copies predecoded frames. Its tests cover queue, memory and API behavior and cannot verify a hardware decoder's output.

## First mismatch diagnostics

The first mismatch in each clip reports the actual and expected checksums and whether another output has the same checksum. For the three clips above, the test also compares luma and interleaved chroma separately. A P010 mismatch gets a second comparison with the six unused bits masked. If only that comparison matches, investigate padding before changing prediction or reference handling. The raw comparison still fails.

On sframe.ivf, output 4 is a switch frame that refreshes all eight reference entries. Check that output before investigating later differences. Use TestReferenceOrder to map displayed outputs to decoded pictures, including hidden references.

Run `go test -run '^TestPlaneSums$' .` from this package with ffmpeg installed to verify testdata/planes.txt. The physical test kit uses the stored values directly.
