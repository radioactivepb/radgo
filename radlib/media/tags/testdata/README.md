# media/tags test data

Every file here except this README and gen.sh is written by gen.sh with
FFmpeg 6.1.1 from FFmpeg's own sine and colour sources (no third-party
content; same licence as the repository). ffprobe.txt is ffprobe's view
of the same files, the reference the tests' expected values match.
Run `./gen.sh` to regenerate; the tests then need no change unless
FFmpeg changes how it writes tags.
