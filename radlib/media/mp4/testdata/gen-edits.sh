#!/bin/sh
# Files whose edit lists delay a track or skip the start of one, made with
# ffmpeg 6.1.1, and what its ffprobe says of their times (edits.txt).
set -e
cd "$(dirname "$0")"
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
x="ffmpeg -v error -y"
$x -f lavfi -i testsrc=size=48x32:rate=25:duration=2 -c:v mpeg4 -bf 2 -g 10 -flags +bitexact -fflags +bitexact "$t/v.mp4"
$x -f lavfi -i sine=frequency=440:duration=2:sample_rate=22050 -c:a aac -b:a 32k -flags +bitexact -fflags +bitexact "$t/a.m4a"
f="$x -fflags +bitexact"
frag="-movflags frag_keyframe+empty_moov+delay_moov+default_base_moof"
$f -i "$t/v.mp4" -itsoffset 1.5 -i "$t/a.m4a" -map 0:v -map 1:a -c copy edits-adelay.mp4
$f -itsoffset 0.75 -i "$t/v.mp4" -i "$t/a.m4a" -map 0:v -map 1:a -c copy edits-vdelay.mp4
$f -ss 0.92 -i "$t/v.mp4" -ss 0.92 -i "$t/a.m4a" -map 0:v -map 1:a -c copy edits-skip.mp4
$f -i "$t/v.mp4" -itsoffset 1.5 -i "$t/a.m4a" -map 0:v -map 1:a -c copy $frag edits-frag.mp4
$f -itsoffset 0.75 -i "$t/v.mp4" -i "$t/a.m4a" -map 0:v -map 1:a -c copy $frag edits-vfrag.mp4
{
	echo "# Made by gen-edits.sh: ffprobe 6.1.1's times of each packet, in the track's ticks."
	for n in adelay vdelay skip frag vfrag; do
		echo "$n format $(ffprobe -v error -show_entries format=duration -of csv=p=0 edits-$n.mp4)"
		for s in v a; do
			echo "$n $s $(ffprobe -v error -select_streams $s -show_entries packet=pts -of csv=p=0 edits-$n.mp4 | cut -d, -f1 | tr '\n' ' ')"
		done
	done
} >edits.txt
