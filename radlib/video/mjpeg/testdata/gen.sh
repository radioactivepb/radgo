#!/bin/sh
# Makes the clips of the tests with ffmpeg and libjpeg-turbo's cjpeg, and the
# sums of their frames with ffmpeg. Run in this directory.
set -e
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
f() {
	out=$1 size=$2
	shift 2
	ffmpeg -v error -y -f lavfi -i "testsrc2=size=$size:rate=25" -frames:v 4 -vf noise=alls=8:allf=t "$@" -c:v mjpeg -bitexact -f mjpeg "$out.mjpeg"
}
c() {
	out=$1 size=$2
	shift 2
	ffmpeg -v error -y -f lavfi -i "testsrc2=size=200x200:rate=25" -frames:v 2 -vf "format=rgb24,crop=$(echo $size | tr x :)" "$tmp/%d.ppm"
	: >"$out.mjpeg"
	for i in 1 2; do cjpeg "$@" "$tmp/$i.ppm" >>"$out.mjpeg"; done
}
f 420 160x96 -pix_fmt yuvj420p -q:v 5 -huffman default
f 422 128x80 -pix_fmt yuvj422p -q:v 2
f 444 70x50 -pix_fmt yuvj444p -q:v 9
c 440 75x59 -sample 1x2 -quality 80
c 411 101x43 -sample 4x1 -quality 80
c gray 75x59 -grayscale -quality 95
c rgb 75x59 -rgb -quality 75
c restart 129x69 -restart 3B -sample 2x2 -quality 90
c rows 130x70 -restart 1 -sample 2x1 -quality 60
c fine 64x48 -quality 100 -sample 1x1
c coarse 64x48 -quality 1 -sample 2x2
c scans 75x59 -sample 2x2 -scans scans.txt -quality 85
cjpeg -grayscale "$tmp/1.ppm" >one.jpg
c progressive 75x59 -sample 2x2 -progressive -quality 85
c progressive-gray 75x59 -grayscale -progressive -quality 95
for name in *.mjpeg; do
	case $name in progressive*) continue ;; esac # image/jpeg rounds in another way
	ffmpeg -v error -threads 1 -idct simple -flags bitexact -f mjpeg -i "$name" -f framemd5 - |
		sed -n "s/^0,.*, *\([0-9a-f]*\)$/${name%.mjpeg} \1/p"
done >sums.txt
