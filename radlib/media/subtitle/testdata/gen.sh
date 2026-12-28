#!/bin/sh
# Picture subtitles in containers, made with ffmpeg from a .sup file that the
# tests write.
set -e
cd "$(dirname "$0")"
RADLIB_WRITE_SUP="$PWD/test.sup" go test -count 1 -run TestWriteSUP ..
f="ffmpeg -v error -y -i test.sup -map 0"
$f -c:s copy pgs.mkv
# A Blu-ray stream names the type of its subtitles.
$f -c:s copy -f mpegts -mpegts_m2ts_mode 1 pgs.m2ts
$f -c:s dvdsub -s 320x240 vob.mkv
# MP4 needs to know how long each lasts.
ffmpeg -v error -y -fix_sub_duration -i test.sup -map 0 -c:s dvdsub -s 320x240 vob.mp4
