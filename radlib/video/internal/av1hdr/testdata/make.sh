#!/bin/sh
# Remakes the clips here. Run in this directory with ffmpeg and libaom's
# headers. The encoders are not deterministic across versions, so remake the
# .txt files after with: go test -run Golden -update
set -e
src() { echo "-f lavfi -i testsrc2=rate=30:size=$1:duration=$2"; }
aom="-c:v libaom-av1 -cpu-used 6 -row-mt 0 -threads 1 -b:v 80k"
svt="-c:v libsvtav1 -preset 10 -b:v 80k"

ffmpeg -v error -y $(src 128x96 0.6) -pix_fmt yuv420p $aom -g 60 -auto-alt-ref 1 -lag-in-frames 19 -f ivf altref.ivf
ffmpeg -v error -y $(src 1024x128 0.1) -pix_fmt yuv420p $aom -b:v 40k -aom-params tile-columns=2:tile-rows=1:num-tile-groups=3 -f ivf tiles.ivf
ffmpeg -v error -y $(src 128x96 0.3) -pix_fmt yuv420p $aom -denoise-noise-level 30 -f ivf grain.ivf
ffmpeg -v error -y $(src 96x64 0.1) -pix_fmt yuv420p10le $aom -f ivf 10bit.ivf
ffmpeg -v error -y $(src 320x180 0.1) -pix_fmt yuv420p $aom -aom-params tune-content=screen:enable-intrabc=1 -f ivf screen.ivf
ffmpeg -v error -y $(src 128x96 0.04) -pix_fmt yuv420p $aom -still-picture 1 -frames:v 1 -f ivf still.ivf
ffmpeg -v error -y $(src 128x96 0.3) -pix_fmt yuv420p $aom -aom-params timing-info=model -f ivf timing.ivf
ffmpeg -v error -y $(src 128x96 0.3) -pix_fmt yuv420p $aom -aom-params enable-qm=1:deltaq-mode=1:delta-lf-mode=1:enable-chroma-deltaq=1 -aq-mode 1 -f ivf qm.ivf
ffmpeg -v error -y $(src 128x96 0.6) -pix_fmt yuv420p $svt -g 30 -svtav1-params film-grain=20 -f ivf svt.ivf
# Pictures take their film grain from one that is never shown and has none.
ffmpeg -v error -y -f lavfi -i life=rate=30:size=96x64:mold=10:random_seed=24 -frames:v 20 -pix_fmt yuv420p $aom -crf 63 -b:v 0 -g 10 -lag-in-frames 20 -aom-params film-grain-test=5 -f ivf grainref.ivf
# Its pictures are larger than its sequence header says. From package av1.
ffmpeg -v error -y -f obu -i ../../../av1/testdata/clip-svtoddsr.obu -c copy -f ivf svtodd.ivf

gcc -O2 gen.c -laom -lm -o gen
for m in superres resize fwdkf sframe svc; do ./gen $m $m.ivf; done
rm gen
