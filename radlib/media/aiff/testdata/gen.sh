#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used). The sound comes
# from a formula, so the files carry no third-party content; aiff_test.go
# compares with the same formula.
set -e
cd "$(dirname "$0")"
left='0.5*sin(2*PI*440*t)'
right='0.25*sin(2*PI*1000*t)'
ff() {
	out=$1
	exprs=$2
	shift 2
	ffmpeg -loglevel error -y -f lavfi -i "aevalsrc=exprs=$exprs:s=8000:d=0.25" -fflags +bitexact -flags +bitexact "$@" "$out"
}
ff s16.aiff "$left|$right" -c:a pcm_s16be
ff s24.aiff "$left|$right" -c:a pcm_s24be
ff sowt.aifc "$left|$right" -c:a pcm_s16le -f aiff
ff f32.aifc "$left|$right" -c:a pcm_f32be -f aiff
ff ulaw.aifc "$left|$right" -c:a pcm_mulaw -f aiff
ff surround.aiff "$left|$right|$left|$right|$left|$right" -channel_layout 5.1 -c:a pcm_s16be
