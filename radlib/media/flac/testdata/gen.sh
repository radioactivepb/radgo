#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used) and the flac
# tool (1.4.3 was used). The sound comes from FFmpeg's own noise and sine
# sources, so the files carry no third-party content.
set -e
cd "$(dirname "$0")"
ffmpeg -loglevel error -y -f lavfi -i "anoisesrc=d=0.6:a=0.2:c=pink:r=8000:seed=1" \
	-f lavfi -i "sine=440:d=0.6:r=8000" -bitexact \
	-filter_complex "[0][1]amerge=inputs=2,pan=stereo|c0=c0+0.5*c1|c1=0.6*c0+c1" -c:a pcm_s16le tmp.wav
flac --silent --force -8 --no-padding --blocksize=1024 --seekpoint=10x -o tool.flac tmp.wav
flac --silent --force -5 --no-padding --ogg --serial-number=1 -o tool.oga tmp.wav
rm tmp.wav
