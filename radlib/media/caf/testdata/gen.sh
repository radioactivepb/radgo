#!/bin/sh
# Regenerates the test files with FFmpeg (6.1.1 with libmp3lame and libopus
# was used). The sound comes from a formula, so the files carry no
# third-party content. The tests compare with the same formula.
set -e
cd "$(dirname "$0")"
two='0.5*sin(2*PI*440*t)|0.4*sin(2*PI*660*t)'
ff() {
	out=$1
	length=$2
	shift 2
	ffmpeg -loglevel error -y -f lavfi -i "aevalsrc=exprs=$two:s=48000:d=$length" -fflags +bitexact -flags +bitexact "$@" "$out"
}
ff s16.caf 0.1 -c:a pcm_s16le
ff s24be.caf 0.05 -c:a pcm_s24be
ff f32.caf 0.05 -c:a pcm_f32be
ff s8.caf 0.05 -c:a pcm_s8
ff ulaw.caf 0.05 -c:a pcm_mulaw
ff surround.caf 0.01 -c:a pcm_s16be -ac 6
ff alac.caf 0.1 -c:a alac -sample_fmt s16p
ff opus.caf 0.1 -c:a libopus -b:a 64k
ff mp3.caf 0.1 -c:a libmp3lame -b:a 64k
ff flac.caf 0.1 -c:a flac -sample_fmt s16
