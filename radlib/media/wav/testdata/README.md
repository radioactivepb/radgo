# media/wav test data

`gen.sh` writes these files with FFmpeg 6.1.1 from a sound that a formula
gives, two sine tones of 440 and 660 Hz, so they carry no third-party
content; same licence as the repository. They hold uncompressed sound and
mu-law in Matroska, MP4 and MOV, for NewTrackReader. All other test files
are built by the tests.

`gaps.mov.gz` is made by a program: its times leave a gap after each byte.

`adpcm-gen.sh` writes the files in `adpcm/`, of ADPCM and A-law, with FFmpeg
6.1.1 and libsndfile, from a sound that a formula gives; same licence.
