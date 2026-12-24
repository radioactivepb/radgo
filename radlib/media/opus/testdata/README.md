# media/opus test data

All sound here was made from formulas (tones, noise and pulses through
filters), so the files carry no third-party content; same licence as the
repository.

- `mono.bit`, `stereo.bit`: packets in the format of the RFC's test program
  (length and final range, 4 bytes each, big endian, before every packet).
  libopus made them with forced changes of the mode, bandwidth, frame size
  and channels.
- `speech.bit`: the same format, 14 packets of 120 ms from libopus. The sound
  is pulses and noise through three moving resonances, like speech.
- `speech20.bit`: the same with 12 packets of 20 ms.
- `short.bit`: the same format, 160 packets of 2.5 ms in the CELT mode, tones
  and noise.
- `mono.flac`, `stereo.flac`: what the decoder in appendix A of RFC 6716,
  with the changes of RFC 8251, makes of them, in 16 bits.
- `a.opus`, `a.webm`: 1.2 seconds of stereo at 48 kbit/s from FFmpeg.
- `surround.opus`: 5.1 channels from FFmpeg, with a tone in each: 1200 Hz
  front left, 1000 Hz front right, 800 Hz centre, 100 Hz LFE, 600 Hz back
  left and 400 Hz back right.

The official test vectors of RFC 8251 are not here, since they have 72 MB.
`TestVectors` reads them from the folder that `RADLIB_OPUS_VECTORS` names.
