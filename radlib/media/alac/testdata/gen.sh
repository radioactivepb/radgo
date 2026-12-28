#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used). The sound comes
# from a formula, so the files carry no third-party content; alac_test.go
# compares with the same formula.
set -e
cd "$(dirname "$0")"
left='0.5*sin(2*PI*440*t)'
right='0.25*sin(2*PI*1000*t)'
ff() {
	out=$1
	exprs=$2
	shift 2
	ffmpeg -loglevel error -y -f lavfi -i "aevalsrc=exprs=$exprs:s=8000:d=1.5" -fflags +bitexact -flags +bitexact -c:a alac "$@" "$out"
}
ff stereo.m4a "$left|$right" -sample_fmt s16p -movflags +faststart
ff mono24.mka "$left" -sample_fmt s32p
ff surround.caf "$left|$right|0|0.1*sin(2*PI*50*t)|$left|$right" -channel_layout 5.1 -sample_fmt s16p
