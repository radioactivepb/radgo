#!/usr/bin/env bash
# Makes the test files with wavpack and ffmpeg. TestFiles and
# testdata_test.go hold the sums of what wvunpack makes of them.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

src() { # name codec channels rate seconds layout
	ffmpeg -v error -y -f lavfi -i "aevalsrc=0.6*sin(2*PI*440*t)+0.2*sin(2*PI*3001*t)+0.01*random(0)|0.5*sin(2*PI*660*t)+0.02*random(1):s=$4:d=$5" \
		-af "aformat=channel_layouts=$3" -c:a "$2" -bitexact "$tmp/$1.wav"
}
src s16 pcm_s16le stereo 8000 0.5
src u8 pcm_u8 mono 8000 0.25
src s24 pcm_s24le stereo 48000 0.05
src s32 pcm_s32le stereo 48000 0.05
src f32 pcm_f32le stereo 44100 0.05
src six pcm_s16le 5.1 44100 0.04

wv() { # name options...
	local name=$1
	shift
	wavpack -q -y -m "$@" -o "$name.wv"
}
wv s16 --blocksize=512 "$tmp/s16.wav"
wv u8 "$tmp/u8.wav"
wv s24 -hh -x4 "$tmp/s24.wav"
wv s32 -h "$tmp/s32.wav"
wv f32 "$tmp/f32.wav"
wv six "$tmp/six.wav"
wv hybrid -b3 -c --blocksize=1000 "$tmp/s16.wav"
ffmpeg -v error -y -i "$tmp/s16.wav" -c:a wavpack -bitexact ff.wv
ffmpeg -v error -y -i s16.wv -c copy -bitexact s16.mka
mkvmerge -q -o hybrid.mka hybrid.wv # with the correction of hybrid.wvc
