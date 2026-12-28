# jpx test data

`picture.png` is a made-up picture of 117 x 83 pixels. The other files hold it
as JPEG 2000, in colours or in grey, written by OpenJPEG 2.5 with different
settings: the names say which (progression orders, block styles, tiles with an
offset, a region of interest, six levels, ...). Those that start with `lossy` were
written with the irreversible filter at 50 dB, or as YCbCr; all others are
lossless. They come from RadTrace, whose decoder this was, and have the licence
of this repository; `gen.py` wrote `cmyk.jp2` and `lossy-ycc.jp2` with Pillow.

The other pictures in the tests come from the encoder in `encoder_test.go`. To
give them to another decoder, write them to a folder:

    JPX_WRITE=/tmp/jpx go test -run TestDecodeCodings ./radlib/image/jpx

Pillow 13 (OpenJPEG 2.5.4) decodes them to the same samples. It scales those
that have not 8 or 16 bits, turns three components of which two are subsampled
from YCbCr into RGB, and does not look at an offset when it upsamples them.
