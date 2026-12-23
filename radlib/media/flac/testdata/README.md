# media/flac test data

`tool.flac` and `tool.oga` are written by `gen.sh` with FFmpeg 6.1.1 (its
own noise and sine sources, no third-party content; same licence as the
repository) and the flac 1.4.3 tool. The tests check them by the MD5 of
the samples that the tool stored. All other test streams are made by the
encoder in `synth_test.go`.
