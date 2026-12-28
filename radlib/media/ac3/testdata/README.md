# media/ac3 test data

`gen.sh` writes the sound files from a sound that a formula gives, with FFmpeg
6.1.1, so they carry no third-party content; same licence as the repository.
Each .flac file is what FFmpeg decodes. `samples.txt` has a few samples of
random streams that the tests make; `RADLIB_AC3_REF=write go test -run
TestSamples` writes it. Do that only after `TestRandom` has passed, which
compares such streams with FFmpeg.
