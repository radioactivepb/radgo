#!/bin/sh
# Makes the clips of the tests with libtheora. Run in this directory, then
# TestReference with RADLIB_THEORA_UPDATE=1 writes sums.txt.
set -e
f() {
	out=$1 size=$2 frames=$3 format=$4
	shift 4
	ffmpeg -v error -y -f lavfi -i "testsrc2=size=$size:rate=25" -frames:v "$frames" -pix_fmt "$format" -c:v libtheora -bitexact "$@" "$out"
}
f 420.ogv 192x144 30 yuv420p -q:v 4 -g 12
f crop.ogv 148x100 12 yuv420p -q:v 7 -g 8 -vf noise=alls=12:allf=t
f 422.ogv 160x96 12 yuv422p -q:v 3 -g 8
f 444.ogv 112x80 12 yuv444p -q:v 3 -g 8
