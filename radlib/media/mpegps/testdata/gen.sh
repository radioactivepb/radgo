#!/bin/sh
# Writes the test files of media/mpegps with ffmpeg (6.1.1), and beside each
# what ffmpeg and ffprobe say it holds: a hash of each stream's bytes, and
# the times of the pictures.
set -eu
cd "$(dirname "$0")"
q="-v error -y"
pic="testsrc2=s=160x120:r=25:d=2"

# A DVD's kind of file: MPEG-2 video, AC-3, uncompressed sound and subtitle
# pictures.
ffmpeg $q -f lavfi -i "$pic" -f lavfi -i "sine=f=440:r=48000:d=2" \
	-i ../../subtitle/testdata/vob.mkv -map 0:v -map 1:a -map 1:a -map 2:s -t 8 \
	-c:v mpeg2video -b:v 150k -g 12 -bf 2 -aspect 16:9 \
	-c:a:0 ac3 -ac:a:0 2 -b:a:0 64k -c:a:1 pcm_dvd -ac:a:1 1 -sample_fmt:a:1 s16 \
	-c:s copy -f dvd dvd.vob

# MPEG-1 and MPEG audio, as .mpg files and Video CDs have.
ffmpeg $q -f lavfi -i "$pic" -f lavfi -i "sine=f=440:r=44100:d=2" \
	-c:v mpeg1video -b:v 150k -g 12 -bf 2 -c:a mp2 -b:a 64k -ac 1 -f mpeg movie.mpg

digest() { sha256sum | cut -c1-64; }
picture_times() {
	ffprobe -v error -select_streams v -show_entries packet=pts,dts -of csv=p=0 "$1" |
		awk -F, 'NR==1{b=$2}{print "time", ($1=="N/A" ? "-" : $1-b), $2-b}'
}
{
	echo "e0 $(ffmpeg $q -i dvd.vob -map 0:v -c copy -f mpeg2video - | digest)"
	echo "bd80 $(ffmpeg $q -i dvd.vob -map 0:a:0 -c copy -f ac3 - | digest)"
	echo "bda0 $(ffmpeg $q -i dvd.vob -map 0:a:1 -c:a pcm_s16be -f s16be - | digest)"
	picture_times dvd.vob
} >dvd.txt
{
	echo "e0 $(ffmpeg $q -i movie.mpg -map 0:v -c copy -f mpeg1video - | digest)"
	echo "c0 $(ffmpeg $q -i movie.mpg -map 0:a -c copy -f mp2 - | digest)"
	picture_times movie.mpg
} >movie.txt
