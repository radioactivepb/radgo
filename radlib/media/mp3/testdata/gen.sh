#!/bin/sh
# Regenerates the test files with FFmpeg and its libmp3lame (6.1.1 with
# LAME 3.100 was used). The sound comes from a formula, so the files carry
# no third-party content. TestGapless compares with the same formula.
set -e
cd "$(dirname "$0")"
left='0.3*sin(2*PI*440*t)+0.4*sin(2*PI*(3000*t+900*t*t))*exp(-20*mod(t\,0.17))'
right='0.3*sin(2*PI*550*t)+0.4*sin(2*PI*(5000*t-900*t*t))*exp(-30*mod(t\,0.23))'
ff() {
	in=$1
	shift
	ffmpeg -loglevel error -y -f lavfi -i "$in" -fflags +bitexact -flags +bitexact "$@"
}
ff "aevalsrc=exprs=$left|$right:s=44100:d=1.5" -c:a libmp3lame -b:a 128k stereo.mp3
ff "aevalsrc=exprs=$left:s=48000:d=1" -c:a libmp3lame -q:a 4 -id3v2_version 0 vbr.mp3
ff "aevalsrc=exprs=$left|$right:s=22050:d=1" -c:a libmp3lame -b:a 48k -metadata title=Test -write_id3v1 1 mpeg2.mp3
ff "aevalsrc=exprs=$left:s=11025:d=1" -c:a libmp3lame -b:a 24k mpeg25.mp3
ff "aevalsrc=exprs=$left|$right:s=44100:d=0.5" -c:a libmp3lame -b:a 96k track.mka
ff "aevalsrc=exprs=$left|$right:s=44100:d=1" -c:a mp2 -b:a 128k layer2.mp2
ff "aevalsrc=exprs=$left|$right:s=48000:d=0.5" -c:a mp2 -b:a 96k layer2.mka
