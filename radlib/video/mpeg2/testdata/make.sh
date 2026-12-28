#!/bin/sh
# Remakes the clips here from synthetic pictures of ffmpeg. Run in this
# directory. Then RADLIB_MPEG2_UPDATE=1 go test -run Reference .. writes
# sums.txt from what ffmpeg decodes. Other versions of the encoder give other
# clips.
set -e
clip() { # NAME SIZE FRAMES, then options of the encoder
	name=$1 size=$2 frames=$3
	shift 3
	ffmpeg -v error -y -f lavfi -i "testsrc2=size=$size:rate=25,noise=alls=3:allf=t" \
		-frames:v "$frames" -threads 1 "$@" -flags +bitexact${flags} -f rawvideo "$name"
}
clip mpeg1.m1v 176x144 12 -c:v mpeg1video -q:v 6 -bf 2 -g 6
clip oneslice.m1v 130x98 6 -c:v mpeg1video -q:v 12 -slices 1
clip progressive.m2v 210x114 10 -c:v mpeg2video -q:v 8 -bf 2 -g 5 -non_linear_quant 1 -qmax 28
flags=+ildct+ilme
clip interlaced.m2v 240x144 12 -c:v mpeg2video -g 6 -q:v 5 -bf 2 -top 1 -alternate_scan 1
clip chroma422.m2v 144x112 6 -c:v mpeg2video -q:v 4 -bf 1 -pix_fmt yuv422p -intra_vlc 1 -dc 10 -top 0
