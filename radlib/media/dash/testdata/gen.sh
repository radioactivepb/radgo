#!/bin/sh
# The streams that the tests serve, made with ffmpeg.
set -e
cd "$(dirname "$0")"
rm -rf time number file webm vp9
mkdir time number file webm vp9
in="-f lavfi -i testsrc=size=192x128:rate=25:duration=6 -f lavfi -i sine=frequency=440:sample_rate=24000:duration=6"
# Two sizes of the picture, and sound.
maps="-map 0:v -map 0:v -map 1:a -s:v:0 96x64 -s:v:1 192x128"
h264="-pix_fmt yuv420p -c:v libx264 -preset veryslow -b:v:0 20k -b:v:1 60k -g 50 -keyint_min 50 -sc_threshold 0 -c:a aac -b:a 16k -ac 1"
dash="-f dash -seg_duration 2"
ffmpeg -v error $in $maps $h264 $dash -use_timeline 1 -adaptation_sets "id=0,streams=v id=1,streams=a" \
	-init_seg_name 'i$RepresentationID$.mp4' -media_seg_name '$RepresentationID$-$Time$.m4s' time/m.mpd
ffmpeg -v error $in $maps $h264 $dash -use_timeline 0 -adaptation_sets "id=0,streams=v id=1,streams=a" \
	-init_seg_name 'i$RepresentationID$.mp4' -media_seg_name '$RepresentationID$-$Number%03d$.m4s' number/m.mpd
# ffmpeg names the first sound by its padding, and not as its manifest does.
mv time/2--1024.m4s time/2-0.m4s
# One file for each, with an index at its start and a list of ranges in the
# manifest.
ffmpeg -v error $in $maps $h264 $dash -single_file 1 -global_sidx 1 -adaptation_sets "id=0,streams=v id=1,streams=a" file/m.mpd
# VP9 and Opus in WebM, as files with Cues, one of them at its start. The test
# writes the manifest.
vp9="-pix_fmt yuv420p -c:v libvpx-vp9 -deadline good -cpu-used 1 -g 50 -keyint_min 50 -sc_threshold 0 -an"
ffmpeg -v error $in -map 0:v -s 96x64 $vp9 -b:v 20k -dash 1 -cues_to_front 1 webm/0.webm
ffmpeg -v error $in -map 0:v $vp9 -b:v 60k -dash 1 webm/1.webm
ffmpeg -v error $in -map 1:a -c:a libopus -b:a 16k -ac 1 -dash 1 webm/2.webm
# The same codecs in MP4, in segments.
ffmpeg -v error $in $maps -pix_fmt yuv420p -c:v libvpx-vp9 -deadline good -cpu-used 1 -b:v:0 20k -b:v:1 60k -g 50 -keyint_min 50 -sc_threshold 0 \
	-c:a libopus -b:a 16k -ac 1 $dash -dash_segment_type mp4 -use_timeline 1 -adaptation_sets "id=0,streams=v id=1,streams=a" \
	-init_seg_name 'i$RepresentationID$.mp4' -media_seg_name '$RepresentationID$-$Number$.m4s' vp9/m.mpd
