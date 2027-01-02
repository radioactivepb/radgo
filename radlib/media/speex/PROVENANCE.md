# media/speex provenance

Speex is described by "The Speex Codec Manual" (Jean-Marc Valin) and
RFC 5574, which say what a frame holds and how it travels in Ogg and RTP, but
give neither the codebooks nor the arithmetic of the decoder. Those are
defined by the reference library, libspeex 1.2.1, which is under the
three-clause BSD licence (<https://gitlab.xiph.org/xiph/speex>). This decoder
follows its floating-point decoder, so that it gives the same samples. The Go
code and its structure were written for radgo. No source code of FFmpeg was
read; FFmpeg, speexenc and speexdec were run, to make files and to compare
the output.

| Taken from libspeex | Code |
|---|---|
| Codebooks of the line spectral frequencies, pitch gains and excitation (numbers) | tables.go |
| Narrowband frames: modes, requests, pitch predictor, excitation, the 2,150 bit/s mode | narrow.go |
| High bands of wideband and ultra-wideband | wide.go |
| Intensity stereo | stereo.go |
| Synthesis and high-pass filters, perceptual enhancement, filter bank | filters.go |

The Ogg times of Speex (in media/ogg) were measured with speexenc, speexdec
and FFmpeg.

NOTICE, section 32, has the copyright lines; the licence is in
[LICENSES/BSD-3-Clause-Speex.txt](../../../LICENSES/BSD-3-Clause-Speex.txt).

## Patents

Xiph.Org made Speex to be free of patents. It says that it knows of no patent
that applies and holds none, and gives no warranty
(<https://svn.xiph.org/trunk/speex/html/patents.html>, looked up in January
2027; this is no legal advice).
