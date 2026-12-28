# media/ac3 provenance

The decoder is written from the specification, ETSI TS 102 366 V1.4.1
(September 2017), "Digital Audio Compression (AC-3, Enhanced AC-3) Standard",
which www.etsi.org gives away. The clauses are named in the comments. The
numbers of these tables are taken from its text:

| Table | Code |
|---|---|
| 6.14, 6.15: logarithmic addition, hearing thresholds | tables.go `logAdd`, `hearing` |
| E.1.9: exponent strategies of a whole frame | tables.go `frameStrategies` |
| E.3.1 to E.3.7: vectors of the hybrid transform | tables.go `vectors` |
| 6.6 to 6.12, 6.16, E.2.1: parameters and pointers of the bit allocation | allocate.go, frame.go |
| E.2.9, defaults of the bands of coupling and spectral extension | frame.go, extension.go |

The other tables are worked out from their formulas: the window, the
quantizers and the attenuation of spectral extension. The transforms are those
of media/internal/mdct, own work.

No source code of FFmpeg, liba52 or another decoder was read. FFmpeg 6.1.1 was
only run, to make files and to compare its output with that of this decoder.
Three things come from that comparison, because the specification leaves them
open or can be read in two ways:

- AC-3 at half and a quarter of the sample rates (versions 9 and 10 of the
  format), which the specification reserves and
  tells decoders to mute, but which other decoders play: the decays of the bit
  allocation are halved and the hearing thresholds are those of the band at
  half the number.
- The changes of the bit allocation for the coupling channel (clause 4.4.3.51)
  count from its first band.
- Where FFmpeg does something else than the specification says, this decoder
  follows the specification. The comments in random_test.go list the places;
  in the largest one, FFmpeg lacks the first row of table E.3.4.
