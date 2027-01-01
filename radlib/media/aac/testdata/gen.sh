#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used) and, for HE-AAC, the
# program aac-enc of fdk-aac 2.0.3, whose path is in $AACENC. The sound comes
# from a formula, so the files carry no third-party content. The .flac files
# are what FFmpeg decodes.
set -e
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
ff() { ffmpeg -loglevel error -y "$@"; }
left='0.25*sin(2*PI*t*(300+4000*t))+0.15*sin(2*PI*11000*t)*sin(2*PI*4*t)+0.05*(random(0)-0.5)'
right='0.25*sin(2*PI*t*(500+2500*t))+0.15*sin(2*PI*9000*t)+0.4*(random(1)-0.5)*lt(mod(t\,0.25)\,0.01)'
ff -f lavfi -i "aevalsrc=exprs='$left|$right':s=44100:d=0.7" -c:a pcm_s16le "$tmp/in.wav"
ff -i "$tmp/in.wav" -c:a aac -b:a 96k -aac_pns 0 -movflags +faststart -fflags +bitexact -flags:a +bitexact lc.m4a
ff -i "$tmp/in.wav" -t 0.25 -filter_complex "[0]pan=5.1|FL=c0|FR=c1|FC=.5*c0|LFE=.2*c0|BL=.3*c1|BR=.3*c0" -ar 48000 -c:a aac -b:a 160k -aac_pns 0 \
	-fflags +bitexact -flags:a +bitexact -f adts surround.aac
"$AACENC" -t 5 -r 48000 "$tmp/in.wav" "$tmp/he.aac"
"$AACENC" -t 29 -r 32000 "$tmp/in.wav" "$tmp/hev2.aac"
for f in he hev2; do ff -i "$tmp/$f.aac" -c copy -movflags +faststart -fflags +bitexact "$f.m4a"; done
for f in lc.m4a he.m4a hev2.m4a surround.aac; do ff -i "$f" -c:a flac -compression_level 12 -sample_fmt s16 -bitexact "${f%.*}.flac"; done
# Files whose delay and padding are stated in the way of iTunes, by fdkaac 1.0.0.
# The second needs a fdk-aac library that has HE-AAC, in the folder $FDKLIB.
ff -f lavfi -i "aevalsrc=0.4*sin(2*PI*(300+2000*t)*t)|0.3*sin(2*PI*900*t):s=44100:d=0.4" -c:a pcm_s16le "$tmp/gapless.wav"
fdkaac -S -p 2 -b 64k -o gapless.m4a "$tmp/gapless.wav"
LD_LIBRARY_PATH="$FDKLIB" fdkaac -S -p 5 -b 32k -o gapless-he.m4a "$tmp/gapless.wav"
