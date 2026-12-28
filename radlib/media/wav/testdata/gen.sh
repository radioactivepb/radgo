#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 was used). The sound comes
# from a formula, so the files carry no third-party content. The tests
# compare with the same formula.
set -e
cd "$(dirname "$0")"
two='0.5*sin(2*PI*440*t)|0.4*sin(2*PI*660*t)'
ff() {
	out=$1
	rate=$2
	shift 2
	ffmpeg -loglevel error -y -f lavfi -i "aevalsrc=exprs=$two:s=$rate:d=0.1" -fflags +bitexact -flags +bitexact "$@" "$out"
}
ff s16.mka 44100 -c:a pcm_s16le
ff s24be.mov 48000 -c:a pcm_s24be
ff s16le.mp4 48000 -c:a pcm_s16le
ff s8.mov 8000 -c:a pcm_s8
ff f32le.mov 8000 -c:a pcm_f32le
ff ulaw.mov 8000 -c:a pcm_mulaw
