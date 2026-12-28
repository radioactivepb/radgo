#!/bin/sh
# Makes the clips for real cards: larger than what any of them refuses, and 4K
# for the speed. Run in this directory, then make the sums anew in the
# package's with
#   go test -run TestSums . -args -update
set -e

f() { ffmpeg -v error -y -f lavfi -i "$@"; }
hd=testsrc2=s=1280x720:r=30
x=info=0:log-level=error:pools=1:frame-threads=1
v="-c:v libvpx-vp9 -b:v 0 -crf 58 -threads 1 -auto-alt-ref 1 -lag-in-frames 16"
f $hd -frames:v 24 -pix_fmt yuv420p -c:v libx264 -preset slow -crf 42 -x264-params threads=1:bframes=3 big-h264.mp4
f testsrc2=s=720x576:r=50 -frames:v 24 -vf interlace=scan=tff:lowpass=0 -pix_fmt yuv420p -c:v libx264 -preset slow -crf 40 \
	-flags +ildct+ilme -x264-params threads=1:tff=1 big-mbaff.mp4
f $hd -frames:v 24 -pix_fmt yuv420p -c:v libx265 -crf 42 -x265-params $x -tag:v hvc1 big-h265.mp4
f $hd -frames:v 24 -pix_fmt yuv420p10le -c:v libx265 -crf 42 -x265-params $x -tag:v hvc1 big-h265-10.mp4
f $hd -frames:v 24 -pix_fmt yuv420p $v big-vp9.mp4
f $hd -frames:v 24 -pix_fmt yuv420p10le $v big-vp9-10.mp4
f $hd -frames:v 24 -pix_fmt yuv420p -c:v libsvtav1 -preset 6 -crf 58 big-av1.mp4
f $hd -frames:v 24 -pix_fmt yuv420p10le -c:v libsvtav1 -preset 6 -crf 58 -svtav1-params film-grain=15 big-av1-10.mp4

uhd=testsrc=s=3840x2160:r=60
f $uhd -frames:v 12 -pix_fmt yuv420p -c:v libx264 -preset slow -crf 45 -x264-params threads=1 4k-h264.mp4
f $uhd -frames:v 12 -pix_fmt yuv420p10le -c:v libx265 -crf 45 -x265-params $x -tag:v hvc1 4k-h265-10.mp4
f $uhd -frames:v 12 -pix_fmt yuv420p -c:v libvpx-vp9 -b:v 0 -crf 60 -cpu-used 4 -threads 2 4k-vp9.mp4
f $uhd -frames:v 12 -pix_fmt yuv420p -c:v libsvtav1 -preset 8 -crf 60 4k-av1.mp4
