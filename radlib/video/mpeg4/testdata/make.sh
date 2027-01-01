#!/bin/sh
# Remakes the clips here from synthetic pictures of ffmpeg. Run in this
# directory. Then RADLIB_MPEG4_UPDATE=1 go test -run Reference .. writes
# sums.txt from what ffmpeg decodes. Other versions of the encoders give other
# clips.
set -e
clip() { # NAME SIZE FRAMES, then options of the encoder
	name=$1 size=$2 frames=$3
	shift 3
	ffmpeg -v error -y -f lavfi -i "testsrc2=size=$size:rate=25,noise=alls=3:allf=t$filter" \
		-frames:v "$frames" -pix_fmt yuv420p -threads 1 "$@" -flags "+bitexact$flags" -f m4v "$name"
}
clip simple.m4v 176x144 10 -c:v mpeg4 -q:v 5 -g 6
clip oddsize.m4v 130x98 8 -c:v mpeg4 -q:v 8 -bf 2
clip xvid.m4v 176x144 13 -c:v libxvid -q:v 4 -bf 2 -g 8 -mpeg_quant 1
flags=+qpel+mv4+aic
clip quarter.m4v 176x144 10 -c:v mpeg4 -q:v 4 -bf 2 -g 6
flags=+qpel+mv4
filter=",rotate=0.02*n:ow=iw:oh=ih"
clip global.m4v 176x144 11 -c:v libxvid -q:v 4 -bf 1 -gmc 1
filter=
flags=+ildct+ilme+mv4
clip interlaced.m4v 240x144 10 -c:v mpeg4 -q:v 4 -bf 2 -top 1 -alternate_scan 1
flags=+aic
clip partitions.m4v 176x144 8 -c:v mpeg4 -q:v 5 -data_partitioning 1 -slices 4
