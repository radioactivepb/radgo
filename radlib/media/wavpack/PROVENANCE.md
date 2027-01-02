# media/wavpack provenance

WavPack is described by "WavPack 5 Library Documentation" and "WavPack 4 & 5
Binary File / Block Format" (David Bryant), which give the blocks and their
parts but not the arithmetic inside them. That is defined by the reference
library, WavPack 5.6.0, which is under the three-clause BSD licence
(<https://github.com/dbry/WavPack>), and it was worked out from its source.
The Go code and its structure were written for radgo. No source code of
FFmpeg was read; FFmpeg and wvunpack were run, to make files and to compare
the output.

These parts can't be other than in the reference library, since they are the
format:

| Item | Code |
|---|---|
| Header, parts of a block, block checksum, configuration | block.go |
| Median-based Golomb code, hybrid bit rate and error limit, logarithms | entropy.go |
| Decorrelation passes, joint stereo, noise shaping, checks, 32-bit and float forms | decode.go |
| Scaling of float files made by Adobe Audition | scale.go |
| Blocks in a Matroska packet | track.go |

NOTICE, section 31, has the copyright line; the licence is in
[LICENSES/BSD-3-Clause-WavPack.txt](../../../LICENSES/BSD-3-Clause-WavPack.txt).

## Patents

None are known to apply, and no one is known to have claimed any on the
format, which dates from 1998 (looked up in January 2027; this is no legal
advice).
