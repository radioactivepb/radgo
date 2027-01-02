# Where the code of this package comes from

The codecs are ITU-T Recommendations G.722 (1988) and G.726 (1990).

| Item | Code |
|---|---|
| G.726 at 24, 32 and 40 kbit/s | g726.go, translated from Sun Microsystems' g72x.c, g721.c, g723_24.c and g723_40.c ("provided for unrestricted use"), taken from the flite 2.2 source package |
| The tables of 16 kbit/s, which Sun does not have | g726.go, the values of the Recommendation |
| G.722 at 64 kbit/s | g722.go, translated from Steve Underwood's g722_decode.c (public domain, based on Carnegie Mellon's unrestricted ADPCM program), taken from the PyPI package G722 1.2.9 |
| Streams, packing of the codes, seeking | stream.go, written for radgo |

NOTICE, section 33, has the notices. SpanDSP (LGPL) and FFmpeg's source
were not read; ffmpeg was run to compare.

## How it was checked

- The samples of codes of random bytes are the same as the C code's: Sun's
  for G.726 of 24, 32 and 40 kbit/s in both packings, and Underwood's for
  G.722. ffmpeg decodes G.722 to the same samples.
- ffmpeg's G.726 decoder differs from Sun's: by small amounts at 24 and 32
  kbit/s, and much at 40 kbit/s, where it leaks the predictor's zeros by
  1/256 where the Recommendation says 1/512.
- 16 kbit/s has no other decoder to compare with sample for sample: what
  ffmpeg encodes comes back as close to the original as ffmpeg's own decode
  of it, or closer.
- Not run: the test sequences of ITU-T for G.726 (Appendix II), which are on
  www.itu.int.
