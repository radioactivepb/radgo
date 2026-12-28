#!/bin/sh
# Remakes the clips here. Run in this directory with ffmpeg and libvpx's
# headers. The encoders are not deterministic across versions, so remake the
# .txt files after with: go test -run Golden -update
set -e
src() { echo "-f lavfi -i testsrc2=rate=30:size=$1:duration=$2"; }
enc="-c:v libvpx-vp9 -cpu-used 4 -b:v 60k -threads 1"

arf="$(src 128x96 0.5) -pix_fmt yuv420p $enc -g 30 -auto-alt-ref 1 -lag-in-frames 16"
ffmpeg -v error -y $arf -pass 1 -passlogfile arf -f ivf first.tmp
ffmpeg -v error -y $arf -pass 2 -passlogfile arf -f ivf altref.ivf
rm -f first.tmp arf-0.log

ffmpeg -v error -y $(src 1088x64 0.1) -pix_fmt yuv420p $enc -tile-columns 2 -tile-rows 2 -f ivf tiles.ivf
ffmpeg -v error -y $(src 64x64 0.1) -pix_fmt yuv420p $enc -lossless 1 -f ivf lossless.ivf
ffmpeg -v error -y $(src 96x64 0.1) -pix_fmt yuv444p10le $enc -colorspace bt2020nc -color_range pc -f ivf 444p10.ivf

gcc -O2 gen.c -lvpx -o gen
for m in resize roi svc intraonly; do ./gen $m $m.ivf; done
rm gen
