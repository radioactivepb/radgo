#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used). The sound comes from
# a formula, so the files carry no third-party content. The .flac files are
# what FFmpeg decodes. In the .ac3 files the flags that ask for noise are off,
# since every decoder has its own.
set -e
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
ff() { ffmpeg -loglevel error -y "$@"; }
left='0.25*sin(2*PI*t*(300+4000*t))+0.15*sin(2*PI*11000*t)*sin(2*PI*4*t)+0.05*(random(0)-0.5)'
right='0.25*sin(2*PI*t*(500+2500*t))+0.15*sin(2*PI*9000*t)+0.4*(random(1)-0.5)*lt(mod(t\,0.25)\,0.01)'
ff -f lavfi -i "aevalsrc=exprs='$left|$right':s=48000:d=0.4" -c:a pcm_s16le "$tmp/in.wav"
six="[0]pan=5.1|FL=c0|FR=c1|FC=.5*c0|LFE=.2*c0|BL=.3*c1|BR=.3*c0"
ff -i "$tmp/in.wav" -ar 44100 -c:a ac3 -b:a 128k -fflags +bitexact -flags:a +bitexact stereo.ac3
ff -i "$tmp/in.wav" -t 0.25 -filter_complex "$six" -c:a ac3 -b:a 384k -fflags +bitexact -flags:a +bitexact surround.ac3
ff -i "$tmp/in.wav" -t 0.25 -filter_complex "$six" -c:a eac3 -b:a 192k -movflags +faststart -fflags +bitexact -flags:a +bitexact surround.mp4
RADLIB_AC3_QUIET="$PWD/stereo.ac3 $PWD/surround.ac3" go test -count=1 -run TestQuiet ..
for f in stereo.ac3 surround.ac3 surround.mp4; do ff -i "$f" -c:a flac -compression_level 12 -sample_fmt s16 -bitexact "${f%.*}.${f##*.}.flac"; done
