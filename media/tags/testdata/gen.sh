#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used). The files are
# generated from FFmpeg's own sine and colour sources, so they carry no
# third-party content.
set -e
cd "$(dirname "$0")"
ffmpeg -loglevel error -y -f lavfi -i "color=c=red:s=8x8" -frames:v 1 cover.png
SRC="-f lavfi -i sine=frequency=440:sample_rate=44100:duration=1"
SRC48="-f lavfi -i sine=frequency=440:sample_rate=48000:duration=1"
meta() {
	out=$1
	shift
	"$@" -metadata title=Tïtle -metadata artist=Artist -metadata album=Album \
		-metadata album_artist=AlbumArtist -metadata composer=Composer -metadata genre=Rock \
		-metadata date=2019-04-05 -metadata track=3/12 -metadata disc=1/2 -metadata comment=Hello \
		-metadata "REPLAYGAIN_TRACK_GAIN=-6.50 dB" "$out"
}
meta v23.mp3 ffmpeg -loglevel error -y $SRC -i cover.png -map 0:a -map 1 -c:a libmp3lame -b:a 32k -ac 1 \
	-id3v2_version 3 -write_id3v1 1 -metadata:s:v comment="Cover (front)" -metadata:s:v title=desc
meta v24.mp3 ffmpeg -loglevel error -y $SRC -c:a libmp3lame -b:a 32k -ac 1 -write_xing 0 -id3v2_version 4
meta t.flac ffmpeg -loglevel error -y $SRC -i cover.png -map 0:a -map 1 -c:a flac -c:v png -disposition:v attached_pic \
	-metadata:s:v comment="Cover (front)"
meta t.ogg ffmpeg -loglevel error -y $SRC -c:a libvorbis -ac 1 -q:a 0
meta t.oga ffmpeg -loglevel error -y $SRC -c:a flac
meta t.opus ffmpeg -loglevel error -y $SRC48 -c:a libopus -b:a 16k
meta t.m4a ffmpeg -loglevel error -y $SRC -i cover.png -map 0:a -map 1 -c:a aac -b:a 32k -ac 1 -c:v png \
	-disposition:v attached_pic
# moov ahead of mdat, as for streaming.
ffmpeg -loglevel error -y $SRC -c:a aac -b:a 32k -ac 1 -movflags +faststart -metadata title=Fast \
	-metadata artist=Artist -metadata track=2/9 fast.m4a
meta t.mka ffmpeg -loglevel error -y $SRC48 -c:a libopus -b:a 16k -attach cover.png \
	-metadata:s:t mimetype=image/png -metadata:s:t filename=cover.png
# The reference values the tests compare against.
for f in v23.mp3 v24.mp3 t.flac t.ogg t.oga t.opus t.m4a t.mka; do
	echo "== $f"
	ffprobe -v error -show_entries format=duration:format_tags:stream_tags -of compact "$f"
done > ffprobe.txt
