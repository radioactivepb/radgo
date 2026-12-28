#!/bin/sh
# Writes the test files of media/flv with ffmpeg (6.1.1), and beside each the
# packets that ffprobe finds in it: kind, PTS, DTS, size and whether it is a
# key one.
set -eu
cd "$(dirname "$0")"
q="-v error -y"
pic="testsrc2=s=160x120:r=25:d=2"
tone() { echo "sine=f=440:r=$1:d=2"; }

list() {
	ffprobe -v error -show_entries packet=codec_type,pts,dts,size,flags -of csv=p=0 "$1" |
		awk -F, '{print $1, $2, $3, $4, substr($5, 1, 1)}' >"${1%.flv}.txt"
}

# H.264 with B pictures and AAC, with the list of key frames that some
# programs add.
ffmpeg $q -f lavfi -i "$pic" -f lavfi -i "$(tone 44100)" -c:v libx264 -g 12 -bf 2 -b:v 100k \
	-c:a aac -b:a 48k -flvflags add_keyframe_index indexed.flv
# H.265, which enhanced RTMP added.
ffmpeg $q -f lavfi -i "$pic" -f lavfi -i "$(tone 48000)" -c:v libx265 -x265-params log-level=error:info=0 -g 12 -b:v 100k \
	-c:a aac -b:a 48k hevc.flv
# What the first FLV had.
ffmpeg $q -f lavfi -i "$pic" -f lavfi -i "$(tone 22050)" -c:v flv1 -g 12 -b:v 100k -c:a libmp3lame -b:a 32k old.flv
for f in indexed hevc old; do list $f.flv; done
