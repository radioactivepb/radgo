Clips for the tests of radlib/video/decode, made by gen.sh with ffmpeg 6.1
(libx264, libx265, libvpx, libvpx-vp9, libsvtav1, libxvid) from its testsrc2 pattern, so they
are free to share. Each `.md5` has one line per frame, in the order shown: the
MD5 of the frame's samples as ffmpeg's own decoder gives them (yuv420p, or
yuv420p10le for 10 bits).

| clip | what it is for |
|------|----------------|
| h264.mp4 | B frames that others refer to, cropping, three key frames, BT.709 |
| h264-full.mp4 | samples of the whole range |
| h264-sar.mp4 | pixels that are not square (the Mac's test only) |
| h264-sizes.mp4 | the size changes with parameter sets inside the packets |
| h264-whole.mp4 | B frames without blocks of 16x8 and 8x16, which OpenH264 2.6.0 decodes exactly |
| h264-tv.mp4 | interlaced, the upper field first |
| h265.mp4 | B frames, cropping |
| h265-full.mp4 | samples of the whole range |
| h265-10.mp4 | 10 bits, BT.2020 with PQ |
| h265-fields-tff.mp4 | interlaced, one field in each picture, the upper field first; its sums are of fields woven two by two |
| h265-fields-bff.mp4 | the same, the lower field first |
| vp8.webm | hidden reference frames |
| vp9.webm | no CodecPrivate, hidden reference frames |
| vp9-10.mp4 | 10 bits, vpcC |
| av1.mp4 | av1C |
| mpeg2.mkv | MPEG-2 with B frames, its headers in the CodecPrivate |
| mpeg2-tv.mp4 | interlaced MPEG-2 |
| mpeg1.mkv | MPEG-1 |
| mpeg4.mp4 | MPEG-4 Part 2 with B frames, its headers in the esds |
| mpeg4.mkv | the same, interlaced and with quarter samples, headers in the CodecPrivate |
| xvid.avi | Xvid in AVI with quarter samples, which has no times of its own for B frames |
