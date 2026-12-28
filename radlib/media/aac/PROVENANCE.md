# media/aac provenance

The tables, and the details of the format that a decoder has to get right,
are from the AAC decoder of OpenCORE by PacketVideo, which was part of
Android, under the Apache License 2.0. Read was the copy in the package
opencore-aacdec of the project opencore-amr on SourceForge: the files
`src/*.c` and `src/*.h`, each of which carries that licence. (The build files
around them are under another one and were not used.) That decoder works with
integers; this one has floating point throughout, and its structure, filter
banks, tables for the codebooks and Fourier transforms were written for
radgo.

No source code of FFmpeg, FAAD2 or fdk-aac was read, and no text of ISO/IEC
14496-3 was at hand. FFmpeg, FAAD2 and the encoder of fdk-aac 2.0.3 were
only run, to make files and to compare the output.

| Item | Code | Source in OpenCORE |
|---|---|---|
| Codebooks for the spectrum, scale factors, SBR and parametric stereo | codebooks.go | the `huffcb`, `sbr_codebook` and `s_huffman` tables, turned into lengths and symbols |
| Band borders for each sample rate, limits for noise shaping | tables.go | sfb.c, get_tns.c |
| Order of the bits: setup data, channels, scale factors, pulses, noise shaping | config.go, channel.go | get_audio_specific_config.c, get_prog_config.c, getics.c, hufffac.c, get_tns.c |
| Noise, intensity and middle/side stereo | spectrum.go | pns_left.c, pns_corr.c, apply_ms_synt.c, pv_normalize.c, intensity_right.c |
| Windows and MDCT | filterbank.go, media/internal/mdct | own work from the formulas |
| SBR: start and stop bands, master bands, patches, limiter bands | sbr.go, sbr_tables.go | get_sbr_startfreq.c, get_sbr_stopfreq.c, sbr_find_start_andstop_band.c, sbr_update_freq_scale.c, sbr_reset_dec.c, sbr_create_limiter_bands.c |
| SBR: envelopes, noise and sines | sbr.go, sbr_levels.go, sbr_high.go | sbr_extract_extended_data.c, sbr_get_envelope.c, sbr_requantize_envelope_data.c, calc_sbr_envelope.c, sbr_inv_filt_levelemphasis.c, sbr_generate_high_freq.c |
| Filter banks of SBR | qmf.go | the window's values from its tables, the odd ones between them by interpolation; the algorithm is own work |
| Parametric stereo | ps.go | ps_*.c for the order of the bits, the bands, the filters and the rules for attacks; tables are worked out from the formulas in their comments |
| Headers of .aac files | adts.go | get_adts_header.c |

Where OpenCORE saves work with less exact sums, for example by leaving out
the aliasing of real filter banks or the finer steps of stereo, the way of
the standard's full decoder was found by comparing with FFmpeg's output.

NOTICE, section 27, has the copyright line; the licence is in
[LICENSES/Apache-2.0.txt](../../../LICENSES/Apache-2.0.txt).
