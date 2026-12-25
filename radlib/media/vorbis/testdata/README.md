# media/vorbis test data

`gen.sh` writes these files with FFmpeg and libvorbis from sounds that a
formula gives, so they carry no third-party content; same licence as the
repository. `stereo.ogg`, `mono.ogg` and `surround.ogg` (5.1) are Ogg files,
`track.webm` is Vorbis in WebM. `laced.mka` and `laced-ms.mka` (mkvmerge) and
`copied.webm` (FFmpeg) have the packets of `mono.ogg`. The `random` files are streams of
`synth_test.go` with floors, residues and codebooks that no encoder writes
today; the `.flac` beside each holds what libvorbis decodes, in 16 bits. All
other test streams are made by `synth_test.go`.
