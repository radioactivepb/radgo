#!/bin/sh
# Remakes the clips here from synthetic pictures of ffmpeg, and sums.txt from
# what libvpx's vpxdec decodes. Run in this directory; it needs ffmpeg with
# libvpx, and vpxdec. Other versions of the encoder give other clips.
set -e
clip() { # NAME SIZE FRAMES SOURCE, then options of the encoder
	name=$1 size=$2 frames=$3 source=$4
	shift 4
	case $source in
	noise) source="testsrc2=size=$size:rate=30,noise=alls=9:allf=t" ;;
	zoom) source="mandelbrot=size=$size:rate=30:start_scale=2:end_scale=0.2" ;;
	esac
	ffmpeg -v error -y -f lavfi -i "$source,format=yuv420p,trim=end_frame=$frames" \
		-c:v libvpx -threads 1 "$@" -f ivf "$name.ivf"
}
twice() { # as clip, in two passes: that is what gives altref frames
	name=$1
	clip "$@" -pass 1 -passlogfile pass
	clip "$@" -pass 2 -passlogfile pass
	rm -f pass-0.log
}
twice altref 208x144 24 zoom -b:v 250k -cpu-used 1 -auto-alt-ref 1 -lag-in-frames 16
clip partitions 176x146 8 noise -b:v 500k -cpu-used 2 -slices 8
clip fine 130x98 3 noise -crf 4 -b:v 4M -qmin 0 -cpu-used 3
clip segments 161x121 12 zoom -b:v 120k -deadline realtime -cpu-used 6
clip sharp 178x130 8 noise -b:v 200k -cpu-used 3 -sharpness 6
clip resilient 160x120 10 zoom -b:v 80k -cpu-used 4 -error-resilient default+partitions
clip version1 162x122 8 noise -b:v 200k -cpu-used 2 -profile:v 1
clip version2 162x122 8 zoom -b:v 150k -cpu-used 2 -profile:v 2
clip version3 162x122 8 noise -b:v 250k -cpu-used 2 -profile:v 3
clip tiny 2x2 4 noise -b:v 50k
for f in *.ivf; do
	echo "$(vpxdec --rawvideo --md5 "$f" | cut -d' ' -f1) $f"
done >sums.txt
