#!/bin/sh
# Regenerates the test files with FFmpeg and libvorbis (FFmpeg 6.1.1 with
# libvorbis 1.3.7 was used). The sound comes from a formula and the random
# streams from synth_test.go, so the files carry no third-party content. The
# .flac files are what libvorbis decodes.
set -e
cd "$(dirname "$0")"
left='0.3*sin(2*PI*440*t)+0.4*sin(2*PI*(3000*t+900*t*t))*exp(-20*mod(t\,0.17))'
right='0.3*sin(2*PI*550*t)+0.4*sin(2*PI*(5000*t-900*t*t))*exp(-30*mod(t\,0.23))'
ff() {
	in=$1
	shift
	ffmpeg -loglevel error -y -f lavfi -i "$in" -fflags +bitexact -flags +bitexact -c:a libvorbis "$@"
}
ff "aevalsrc=exprs=$left|$right:s=44100:d=1.5" -q:a 6 stereo.ogg
ff "aevalsrc=exprs=$left:s=22050:d=1" -q:a 3 mono.ogg
ff "aevalsrc=exprs=0.5*sin(2*PI*300*t)|0.5*sin(2*PI*400*t)|0.5*sin(2*PI*500*t)|0.5*sin(2*PI*60*t)|0.5*sin(2*PI*600*t)|0.5*sin(2*PI*700*t):s=48000:d=0.2:c=5.1" -q:a 5 surround.ogg
ff "aevalsrc=exprs=$left|$right:s=48000:d=1" -q:a 3 track.webm
# The packets of mono.ogg again: several in a block, with the times in ns and
# in ms (mkvmerge 82), and one in a block, some with a wrong time (FFmpeg).
mkvmerge -q --deterministic 1 -o laced.mka mono.ogg
mkvmerge -q --deterministic 1 --timestamp-scale 1000000 -o laced-ms.mka mono.ogg
ffmpeg -loglevel error -y -i mono.ogg -c copy -fflags +bitexact copied.webm
RADLIB_VORBIS_GEN=1 go test -count=1 -run TestRandomFiles ..
for f in random*.ogg; do
	ffmpeg -loglevel error -y -c:a libvorbis -i "$f" -fflags +bitexact -flags +bitexact -c:a flac -compression_level 12 "${f%.ogg}.flac"
done
