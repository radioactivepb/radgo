#!/bin/sh
# Makes the clips of this directory, with ffmpeg 6.1 and libx265 3.5. Run it
# here. A different build gives different bytes: then update the golden files
# with "go test -run TestGolden -update" after TestFFmpegTrace and TestFFmpegOrder have passed.
set -e
x265=info=0:log-level=error:pools=1:frame-threads=1:crf=40

clip() { # name source frames pixelformat x265-parameters
	ffmpeg -v error -f lavfi -i "$2" -frames:v "$3" -pix_fmt "$4" -c:v libx265 \
		-x265-params "$x265:$5" -fflags +bitexact -flags +bitexact -y "$1.mp4"
}

small=testsrc2=s=128x96:r=25
# B pyramid, open GOP (CRA with leading pictures), several references, HRD.
clip opengop $small 40 yuv420p bframes=4:b-pyramid=1:ref=4:keyint=12:min-keyint=12:open-gop=1:scenecut=0:hrd=1:vbv-bufsize=200:vbv-maxrate=200:repeat-headers=1:aud=1:ctu=16
# IDR pictures with leading pictures.
clip idr $small 30 yuv420p bframes=3:ref=3:keyint=10:min-keyint=10:open-gop=0:scenecut=0:ctu=32
# Several slices, other PPS tools, VUI colours.
clip slices $small 12 yuv420p slices=4:wpp=1:ctu=16:tskip=1:constrained-intra=1:cbqpoffs=2:crqpoffs=-3:deblock=2,-1:sar=12\\:11:overscan=show:videoformat=pal:range=full:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:chromaloc=2:display-window=2,2,2,2
# Weighted prediction of P and B slices on a fade.
clip weighted "testsrc2=s=128x96:r=25,fade=t=out:st=0:d=0.8" 20 yuv420p weightp=1:weightb=1:bframes=3:ctu=16
# The default scaling lists, and lists of our own.
clip scaling $small 6 yuv420p scaling-list=default:ctu=32
cat > lists.tmp <<LISTS
$(awk 'BEGIN {
	split("INTRA4X4_LUMA INTRA4X4_CHROMAU INTRA4X4_CHROMAV INTER4X4_LUMA INTER4X4_CHROMAU INTER4X4_CHROMAV", a, " ")
	for (i = 1; i <= 6; i++) { print a[i] " ="; for (j = 0; j < 16; j++) printf "%d,", 6 + (i*7 + j*3) % 40; print "" }
	split("8X8 16X16", s, " ")
	for (z = 1; z <= 2; z++) for (i = 1; i <= 6; i++) {
		n = a[i]; sub("4X4", s[z], n); print n " ="; for (j = 0; j < 64; j++) printf "%d,", 8 + (i + z*5 + j) % 50; print ""
		if (z == 2) { print n "_DC ="; print 9 + i }
	}
	split("INTRA32X32_LUMA INTER32X32_LUMA", t, " ")
	for (i = 1; i <= 2; i++) { print t[i] " ="; for (j = 0; j < 64; j++) printf "%d,", 10 + (i*3 + j) % 60; print ""; print t[i] "_DC ="; print 20 + i }
}')
LISTS
clip lists $small 4 yuv420p scaling-list=lists.tmp:ctu=32
rm lists.tmp
# Higher bit depths and other chroma formats.
clip main10 $small 8 yuv420p10le bframes=2:ctu=16:hdr10=1:master-display=G\(13250,34500\)B\(7500,3000\)R\(34000,16000\)WP\(15635,16450\)L\(10000000,1\):max-cll=1000,400
clip main12 $small 6 yuv420p12le ctu=16
clip r422 $small 6 yuv422p10le ctu=16
clip r444 testsrc2=s=64x64:r=25 3 yuv444p ctu=16:lossless=1:keyint=1
# A size that needs cropping.
clip hd color=c=gray:s=1920x1080:r=25 3 yuv420p ctu=64:bframes=1
# Field pictures with picture timing messages.
clip field testsrc2=s=128x96:r=50 16 yuv420p interlace=tff:ctu=16:bframes=2
# Temporal sub-layers.
clip layers $small 24 yuv420p temporal-layers=1:bframes=4:b-adapt=0:ctu=16
# Recovery points instead of IRAP pictures.
clip refresh $small 30 yuv420p intra-refresh=1:keyint=10:min-keyint=10:bframes=0:ctu=16:repeat-headers=1
