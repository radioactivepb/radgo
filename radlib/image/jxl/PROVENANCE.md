# Where image/jxl comes from

The reference is libjxl (https://github.com/libjxl/libjxl, three-clause BSD,
`LICENSES/BSD-3-Clause-libjxl.txt`), main branch of December 2026, version
0.14. No other implementation was read.

| Here | libjxl, under `lib/jxl` |
| --- | --- |
| `bits.go`, `entropy.go`, `huffman.go` | `dec_bit_reader.h`, `dec_ans.cc`, `dec_huffman.cc`, `huffman_table.cc`, `dec_context_map.cc`, `ans_common.cc` |
| `header.go`, `frame.go` | `headers.cc`, `image_metadata.cc`, `frame_header.cc`, `toc.cc`, `loop_filter.cc`, `dec_frame.cc` |
| `icc.go` | `icc_codec.cc`, `icc_codec_common.cc` |
| `modular.go`, `transform.go`, `weights.go` | `modular/`, `dec_modular.cc` |
| `quant.go`, `idct.go`, `dct.go` | `quant_weights.cc`, `quantizer.h`, `dct-inl.h`, `dec_transforms-inl.h`, `ac_strategy.cc`, `coeff_order.cc`, `dec_group.cc`, `compressed_dc.cc`, `chroma_from_luma.h` |
| `filter.go`, `features.go`, `render.go` | `epf.cc`, `render_pipeline/`, `dec_patch_dictionary.cc`, `splines.cc`, `dec_noise.cc` |
| `color.go` | `dec_xyb.cc`, `opsin_params.h`, `cms/` |
| `jpeg.go` | `jpeg/jpeg_data.cc`, `jpeg/dec_jpeg_data.cc`, `jpeg/dec_jpeg_data_writer.cc`, `decode_to_jpeg.cc` |

How the work is ordered differs: whole planes of a frame instead of a pipeline
of stages, tables for transfer functions, and coefficients that are only
touched where they are not zero.

The files in `testdata` are of pictures that the tests draw, packed by cjxl
(`testdata/make.sh`). The official conformance files
(https://github.com/libjxl/conformance) are not in the repository;
`RADLIB_JXL_CONFORMANCE` names a directory with them for `TestConformance`.
