#!/bin/sh
# Makes the files of this directory with cjxl and djxl of libjxl 0.14:
#   RADLIB_JXL_PICTURES=/tmp/pictures go test -run WritePictures .
#   testdata/make.sh /tmp/pictures
# Files in lossless are compared with the drawn picture that the name begins
# with, those in lossy with what djxl makes of them.
set -e
cd "$1"
out=$OLDPWD/testdata
cjxl=${CJXL:-cjxl} djxl=${DJXL:-djxl}
mkdir -p "$out/lossless" "$out/lossy/want" "$out/jpeg"

lossless() { in=$1 name=$2; shift 2; $cjxl --quiet "$in.png" "$out/lossless/$in-$name.jxl" -d 0 "$@"; }
lossy() {
	in=$1 name=$2; shift 2
	$cjxl --quiet "$in" "$out/lossy/$name.jxl" "$@"
	$djxl --quiet "$out/lossy/$name.jxl" "$out/lossy/$name.png"
}
# A picture of 16 bits for each color shows small errors, and is small itself
# without loss as JPEG XL.
exact() {
	lossy rgb16.png "$@"
	$cjxl --quiet "$out/lossy/$1.png" "$out/lossy/want/$1.jxl" -d 0 -e 9
	rm "$out/lossy/$1.png"
}

lossless rgb fast -e 1
lossless rgb usual
lossless rgb best -e 10 -I 100 -E 3
lossless rgb wavelet -R 1 -C 6
lossless rgb gradient -P 5 -C 0 -e 4
lossless rgba usual -P 15
lossless rgba fast -e 2
lossless rgba progressive -p
lossless rgba groups -g 0 -e 3 --group_order=1
lossless few palette
lossless few channels --modular_palette_colors=0 -Y 99 -X 99
lossless gray usual
lossless gray16 usual
lossless rgb16 usual
lossless rgb16 container --container=1

lossy rgb.png usual
exact blocks -d 3 -e 9
exact coarse -d 12 --epf=3
exact sharp -d 0.3 -e 8
exact modular -m 1 -d 2
exact fast -e 3 --gaborish=0 --epf=0
exact passes -p --progressive_dc=1
exact passes2 --qprogressive_ac --epf=2
exact half --resampling=2
exact eighth --resampling=8
exact nearest --resampling=2 --already_downsampled --upsampling_mode=0
exact grain --photon_noise_iso=6400
exact dots -d 1.5 -e 8 --patches=1 --dots=1
lossy rgba.png alpha -a 2 --ec_resampling=2
lossy gray.png gray
lossy gray16.png gray16
exact rgb16
lossy wide.png wide --group_order=1
exact p3 -x color_space=DisplayP3
exact pq -x color_space=Rec2100PQ
exact hlg -x color_space=Rec2100HLG
exact linear -x color_space=RGB_D65_SRG_Rel_Lin
exact adobe -x color_space=Adobe98

jpeg() { name=$1; $cjxl --quiet "$name.jpg" "$out/jpeg/$name.jxl" --lossless_jpeg=1; cp "$name.jpg" "$out/jpeg/"; }
convert rgb.png rgb.ppm
cjpeg -quality 80 -restart 2 rgb.ppm >sequential.jpg
cjpeg -quality 90 -progressive -sample 2x1 rgb.ppm >progressive.jpg
cjpeg -quality 75 -sample 1x1 -optimize rgb.ppm >full.jpg
cjpeg -grayscale -progressive rgb.ppm >grayscale.jpg
# This one has metadata that was put in by hand, and bytes after the end.
cp "$out/jpeg/turned.jpg" .
for name in sequential progressive full grayscale turned; do jpeg $name; done

ffmpeg -v error -y -framerate 10 -i frame%d.png -f apng frames.apng
$cjxl --quiet frames.apng "$out/frames.jxl" -d 0
