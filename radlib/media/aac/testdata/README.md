# media/aac test data

`gen.sh` writes these files from a sound that a formula gives, so they carry
no third-party content; same licence as the repository. `lc.m4a` is plain AAC
in stereo and `surround.aac` with six channels and no container, both from
FFmpeg 6.1.1. `he.m4a` is HE-AAC and `hev2.m4a` HE-AAC v2, from the encoder of
fdk-aac 2.0.3, which was used as a program only. Each .flac file is what
FFmpeg decodes. All other test streams are made by the tests.
