# media/alac provenance

Apple Lossless has no specification. What defines it is the reference code
that Apple published in 2011 under the Apache License 2.0
(<https://github.com/macosforge/alac>), and the format was worked out from
that and from descriptions of it. The Go code, its structure and the loops
of the predictor were written for radgo. No source code of FFmpeg was read;
FFmpeg was only run, to compare the output and to make files.

These parts can't be other than in Apple's code, since they are the format:

| Item | Code |
|---|---|
| Setup data (`ALACSpecificConfig`) and its limits | decoder.go `parseConfig` |
| Elements of a packet, shift of samples with more than 16 bits, mix of left and right | decoder.go `Decode`, `element`, `store` |
| Adaptive Golomb code: change of the mean, runs of zeros, limits, escape | bits.go `residuals` |
| Adaptive predictor: sign rule, order of the coefficients, 31 for plain differences | predict.go, predict_orders.go |
| Places of the channels | decoder.go, the tables on top |

NOTICE, section 28, has the copyright line; the licence is in
[LICENSES/Apache-2.0.txt](../../../LICENSES/Apache-2.0.txt).
