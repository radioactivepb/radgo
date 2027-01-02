#!/bin/sh
# Regenerates the ADPCM and A-law files in adpcm/ with FFmpeg (6.1.1 was
# used) and libsndfile. The sound comes from a formula, so the files carry no
# third-party content. The .s16 files are what FFmpeg decodes from the WAVE
# files, and for QuickTime's ADPCM what libsndfile decodes (see the package's
# documentation for why not FFmpeg there).
set -e
cd "$(dirname "$0")"
mkdir -p adpcm
cd adpcm
src="aevalsrc=exprs=0.9*sin(2*PI*440*t*(1+2*t))|0.8*sin(2*PI*1500*t):s=8000:d=0.15"
ff() {
	out=$1
	shift
	ffmpeg -loglevel error -y -f lavfi -i "$src" -fflags +bitexact -flags +bitexact "$@" "$out"
}
for ext in wav avi mov mkv; do
	ff ima.$ext -c:a adpcm_ima_wav -block_size 256
	ff ms.$ext -c:a adpcm_ms -block_size 256
done
ff qt.mov -c:a adpcm_ima_qt
ff qt.caf -c:a adpcm_ima_qt
ff qt.aifc -f aiff -c:a adpcm_ima_qt
ff alaw.avi -c:a pcm_alaw
ffmpeg -loglevel error -y -i ima.wav -f s16le ima.s16
ffmpeg -loglevel error -y -i ms.wav -f s16le ms.s16
ffmpeg -loglevel error -y -i alaw.avi -f s16le alaw.s16
sndfile-convert -pcm16 qt.aifc qt.wav
ffmpeg -loglevel error -y -i qt.wav -c:a copy -f s16le qt.s16
rm qt.wav
