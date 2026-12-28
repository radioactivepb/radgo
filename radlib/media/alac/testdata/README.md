# media/alac test data

`gen.sh` writes these files with FFmpeg 6.1.1 from a sound that a formula
gives, so they carry no third-party content; same licence as the repository.
`stereo.m4a` has 16 bits and its tables in front, `mono24.mka` 24 bits,
`surround.caf` six channels. All other test streams are made by
`encoder_test.go`.
