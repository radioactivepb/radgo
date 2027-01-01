#!/bin/sh
# Remakes the clips here from synthetic pictures of ffmpeg, and sums.txt from
# what libvpx's vpxdec decodes. Run in this directory; it needs ffmpeg with
# libvpx, and vpxdec. Other versions of the encoder give other clips.
set -e
clip() { # NAME SIZE FRAMES SOURCE FORMAT, then options of the encoder
	name=$1 size=$2 frames=$3 source=$4 format=$5
	shift 5
	case $source in
	noise) source="testsrc2=size=$size:rate=30,noise=alls=9:allf=t" ;;
	zoom) source="mandelbrot=size=$size:rate=30:start_scale=2:end_scale=0.2" ;;
	esac
	ffmpeg -v error -y -f lavfi -i "$source,format=$format,trim=end_frame=$frames" \
		-c:v libvpx-vp9 -threads 1 "$@" -f ivf "$name.ivf"
}
twice() { # as clip, in two passes: that is what gives compound prediction
	name=$1
	clip "$@" -pass 1 -passlogfile pass
	clip "$@" -pass 2 -passlogfile pass
	rm -f pass-0.log
}
twice compound 208x144 20 zoom yuv420p -b:v 300k -cpu-used 1 -auto-alt-ref 1 -lag-in-frames 16
twice tiles 528x144 10 noise yuv420p -b:v 500k -cpu-used 2 -tile-columns 1 -tile-rows 1
clip small-blocks 178x130 6 noise yuv420p -b:v 900k -cpu-used 1 -tune-content screen
clip fine 128x96 3 noise yuv420p -crf 2 -b:v 0 -cpu-used 3
clip segments 160x120 12 zoom yuv420p -b:v 150k -deadline realtime -cpu-used 6 -aq-mode 3
clip sharp 161x121 8 zoom yuv420p -b:v 100k -cpu-used 3 -sharpness 6
clip resilient 160x120 8 zoom yuv420p -b:v 100k -cpu-used 4 -error-resilient 1
clip 422 146x98 6 noise yuv422p -b:v 400k -cpu-used 2
clip 440p12 146x98 6 zoom yuv440p12le -b:v 300k -cpu-used 2
clip 420p10 130x98 6 noise yuv420p10le -b:v 400k -cpu-used 2
clip gbr12 98x66 4 noise gbrp12le -b:v 900k -cpu-used 2
clip lossless422p10 66x34 3 noise yuv422p10le -lossless 1
clip tiny 2x2 4 noise yuv420p -b:v 50k
for f in *.ivf ../../internal/vp9/testdata/*.ivf; do
	echo "$(vpxdec --rawvideo --md5 "$f" | cut -d' ' -f1) $f"
done >sums.txt
