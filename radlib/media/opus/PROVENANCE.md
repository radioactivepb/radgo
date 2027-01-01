# media/opus provenance

This package is written from the text of RFC 6716 ("Definition of the Opus
Audio Codec"), RFC 8251 (its updates) and RFC 7845 (Opus in Ogg). RFC 6716
says that the source code in its appendix A is part of the specification and
decides where the text and the code differ. What the text leaves out was
taken from that code, as the RFC contains it, with the changes that RFC 8251
prints. No later version of libopus, no source code of FFmpeg and no other
Opus decoder was read.

The code of appendix A is under the BSD licence in
[LICENSES/Opus-RFC6716.txt](../../../LICENSES/Opus-RFC6716.txt). NOTICE,
section 25, says so too.

Programs were used as black boxes only: the decoder of appendix A to compare
the output, and FFmpeg and libopus 1.4 to make streams.

## Range decoder and packets

| Item | Code | Source |
|---|---|---|
| Packet header, frame sizes, padding, self-delimited packets | packet.go | RFC 6716 sections 3.1 to 3.4, Tables 2 to 5, appendix B; RFC 8251 section 4 |
| Range decoder, raw bits, uniform numbers, bits used | rangedec.go | section 4.1 |

## SILK

| Item | Code | Source |
|---|---|---|
| Probabilities and codebooks | silk_tables.go | Tables 6 to 53 of section 4.2.7 |
| Order of the symbols, stereo weights, gains, pitch lags, pulses, signs | silk.go `decode`, `read`, `readExcitation`, `stereoWeights2` | sections 4.2.2 to 4.2.7.8 |
| Line spectral frequencies to filter: stages, stabilizing, interpolation, conversion, limits | silk_lsf.go | sections 4.2.7.5.1 to 4.2.7.5.8 |
| Rounding of the synthesis: gains as mantissa and shift, change of the residual with the gain, whitening, both filters | silk.go `synthesize`, `scale`, `divide`, `invert`, `whiten`, `filter`, `shortTerm` | the text (4.2.7.9) allows floating point; the integer arithmetic is that of `silk_decode_core`, `silk_DIV32_varQ` and `silk_INVERSE32_varQ`, appendix A |
| Middle and side to left and right | silk.go `unmix` | section 4.2.8; rounding of `silk_stereo_MS_to_LR`, appendix A |
| Conversion to 48 kHz: coefficients, delays, rounding | resample.go | `silk_resampler`, `silk_resampler_private_up2_HQ`, `silk_resampler_private_IIR_FIR` and resampler_rom.c, appendix A; the text (4.2.9) only gives the delay |
| Limits against overflow in the filter and the frequencies | silk_lsf.go `stable`, `shrink`, `stabilize` | RFC 8251 sections 6 and 7 |
| Reset of the stereo state at a change of the mode | silk.go `reset` | RFC 8251 section 3 |

## CELT

| Item | Code | Source |
|---|---|---|
| Band edges, allocation, trim, spread, tapset, time-frequency changes | celt_tables.go `bandEdge`, `allocation`, `trimICDF`, `spreadICDF`, `tapsetICDF`, `tfAdjust` | Tables 55 to 63 |
| Taps of the post-filter | celt_tables.go `combGains` | section 4.3.7.1 |
| Prediction and probabilities of the coarse energy, mean energies | celt_tables.go `energyFreq`, `energyTime`, `energyProb`, `energyMean` | quant_bands.c, appendix A |
| Widths, limits and pulse costs of the bands | celt_tables.go `bandLog`, `capTable`, `pulseIndex`, `pulseBits` | static_modes_float.h, appendix A |
| log2 of small numbers | celt_tables.go `log2Frac` | rate.c, appendix A |
| Order of the symbols | celt.go `decode` | section 4.3, Table 56; details from celt.c, appendix A |
| Laplace code of the energies | celt.go `laplace` | laplace.c, appendix A |
| Division of the bits | celt_alloc.go | section 4.3.3; rounding of `compute_allocation` and `interp_bits2pulses` in rate.c, appendix A |
| Shapes: splits, angles, copying of bands, spreading, order of short blocks | celt_bands.go | section 4.3.4; bands.c and vq.c, appendix A |
| Number of the pulse vectors | celt_bands.go `counts`, `pyramid` | section 4.3.4.2 |
| Noise in empty short blocks | celt.go `fillBlocks` | section 4.3.5; `anti_collapse` in bands.c, appendix A |
| Inverse MDCT and Fourier transform | celt_mdct.go, fft_*.go, fft_*.s | own work from the formula of section 4.3.7 |
| Limit of the energy, first copied band in hybrid frames | celt.go `amplitude`, celt_bands.go `run` | RFC 8251 sections 8 and 9 |
| No inversion of the side for mono output | celt_bands.go `flat` | RFC 8251 section 10 |

## Both layers

| Item | Code | Source |
|---|---|---|
| Changes between the modes, redundant frames, resets | stream.go | section 4.5; opus_decoder.c, appendix A |
| Lost packets | conceal.go | own work; the RFC leaves it open (section 4.4) |
| First SILK frame after a loss: softer filters, no limit for the gain | silk.go `soften`, conceal.go | `silk_decode_parameters`, `silk_bwexpander` and `silk_Decode`, appendix A |
| Several streams, order of the channels, gain, start and end | head.go, decoder.go, track.go | RFC 7845 sections 4 and 5 |

## Tests

| Item | Code | Source |
|---|---|---|
| Measure of the quality | vectors_test.go `quality` | opus_compare.c, appendix A |
| Test streams | testdata | see [testdata/README.md](testdata/README.md) |
