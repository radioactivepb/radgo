# media/mp3 test data

`gen.sh` writes these files with FFmpeg 6.1.1 and LAME 3.100 from a sound
that a formula gives, so they carry no third-party content; same licence as
the repository. `stereo.mp3` is MPEG-1 at 128 kbit/s, `vbr.mp3` mono with a
variable bit rate, `mpeg2.mp3` MPEG-2 with ID3 tags at both ends,
`mpeg25.mp3` MPEG-2.5, and `track.mka` MP3 in Matroska. `layer2.mp2` and
`layer2.mka` are Layer II from FFmpeg's own encoder. All other test
streams are made by `synth_test.go`.
