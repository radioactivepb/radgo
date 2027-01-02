#!/bin/sh
# Makes the clips of the tests and the MD5 of each of their frames, which
# ffmpeg's own decoders give: H.264, H.265, VP8, VP9 and AV1 are exact, so every
# decoder must give the same samples. Run in this directory. Another version
# of an encoder gives other clips; the sums are always made from the clips.
set -e

f() { ffmpeg -v error -y "$@"; }
src() { echo "-f lavfi -i testsrc2=size=$1:rate=30 -frames:v $2"; }

# sums FILE PIXFMT [OPTION...]: the MD5 of the samples of each frame, in the order shown.
sums() {
	file=$1 fmt=$2
	shift 2
	ffmpeg -v error "$@" -i "$file" -map 0:v:0 -fps_mode passthrough -pix_fmt "$fmt" -f framemd5 - |
		awk -F', *' '!/^#/ {print $6}'
}

# H.264, avcC, with B frames that others refer to, a size that needs cropping
# and three key frames.
f $(src 150x98 40) -pix_fmt yuv420p -c:v libx264 -preset slow -crf 34 -bf 3 -g 16 \
	-x264-params b-pyramid=normal:keyint=16:min-keyint=16:scenecut=0:threads=1 \
	-color_primaries bt709 -color_trc bt709 -colorspace bt709 -color_range tv h264.mp4
sums h264.mp4 yuv420p >h264.mp4.md5

# H.264 of the whole range of values.
f $(src 128x96 8) -vf scale=out_range=full -pix_fmt yuvj420p -c:v libx264 -crf 34 -bf 0 -color_range pc h264-full.mp4
sums h264-full.mp4 yuvj420p >h264-full.mp4.md5

# H.264 whose pixels are not square, which the SPS says.
f $(src 128x96 4) -vf setsar=4/3 -pix_fmt yuv420p -c:v libx264 -crf 34 -bf 0 h264-sar.mp4

# H.264 whose size changes, with the new parameter sets inside the packets
# (avc3): two streams one after the other.
x="-pix_fmt yuv420p -c:v libx264 -crf 34 -bf 0 -g 6 -x264-params repeat-headers=1:scenecut=0:threads=1 -f h264"
f $(src 128x96 10) $x a.264
f $(src 176x144 10) $x b.264
cat a.264 b.264 >ab.264
f -r 30 -i ab.264 -c copy h264-sizes.mp4
{ sums a.264 yuv420p; sums b.264 yuv420p; } >h264-sizes.mp4.md5
rm a.264 b.264 ab.264

# H.264 of interlaced video, the upper field first.
f $(src 160x96 24) -vf setfield=tff -pix_fmt yuv420p -c:v libx264 -crf 34 -bf 2 -g 12 -flags +ildct+ilme \
	-x264-params keyint=12:min-keyint=12:scenecut=0:threads=1 h264-tv.mp4
sums h264-tv.mp4 yuv420p >h264-tv.mp4.md5

# H.265, hvcC, 8 and 10 bits, with B frames and closed groups.
p="bframes=4:b-pyramid=1:keyint=16:min-keyint=16:scenecut=0:no-open-gop=1:log-level=error:pools=1:frame-threads=1:info=0"
f $(src 150x98 40) -pix_fmt yuv420p -c:v libx265 -crf 34 -x265-params $p -tag:v hvc1 h265.mp4
sums h265.mp4 yuv420p >h265.mp4.md5
f $(src 128x96 8) -vf scale=out_range=full -pix_fmt yuvj420p -c:v libx265 -crf 34 -x265-params $p:range=full -tag:v hvc1 -color_range pc h265-full.mp4
sums h265-full.mp4 yuvj420p >h265-full.mp4.md5
f $(src 144x96 24) -pix_fmt yuv420p10le -c:v libx265 -crf 34 -x265-params $p:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc \
	-tag:v hvc1 h265-10.mp4
sums h265-10.mp4 yuv420p10le >h265-10.mp4.md5

# VP9 in WebM, which has no CodecPrivate, with hidden reference frames; and
# 10 bits in MP4, which has a vpcC.
v="-c:v libvpx-vp9 -b:v 0 -crf 45 -g 16 -auto-alt-ref 1 -lag-in-frames 16 -threads 1 -row-mt 0"
f $(src 150x98 40) -pix_fmt yuv420p $v vp9.webm
sums vp9.webm yuv420p >vp9.webm.md5
f $(src 144x96 24) -pix_fmt yuv420p10le $v vp9-10.mp4
sums vp9-10.mp4 yuv420p10le >vp9-10.mp4.md5

# AV1, av1C.
f $(src 150x98 32) -pix_fmt yuv420p -c:v libsvtav1 -preset 6 -crf 45 -g 16 av1.mp4
sums av1.mp4 yuv420p >av1.mp4.md5

# H.264 with B frames in order of importance but without blocks of 16x8 and
# 8x16, which OpenH264 before 2.7.0 gets slightly wrong in B frames.
f $(src 150x98 40) -pix_fmt yuv420p -c:v libx264 -preset slow -crf 34 -bf 3 \
	-x264-params b-pyramid=normal:partitions=none:keyint=16:min-keyint=16:scenecut=0:threads=1 h264-whole.mp4
sums h264-whole.mp4 yuv420p >h264-whole.mp4.md5

# VP8 in WebM, with hidden reference frames.
f $(src 150x98 40) -pix_fmt yuv420p -c:v libvpx -b:v 300k -crf 40 -g 16 -auto-alt-ref 1 -lag-in-frames 10 -threads 1 vp8.webm
sums vp8.webm yuv420p >vp8.webm.md5

# MPEG-2 with B frames and closed groups, whose headers Matroska has apart from the packets;
# interlaced in MP4; and MPEG-1.
f $(src 160x96 40) -pix_fmt yuv420p -c:v mpeg2video -flags +cgop -q:v 12 -bf 2 -g 16 -sc_threshold 1000000000 -threads 1 -bitexact mpeg2.mkv
sums mpeg2.mkv yuv420p >mpeg2.mkv.md5
f $(src 160x96 24) -pix_fmt yuv420p -c:v mpeg2video -q:v 12 -bf 2 -g 12 -sc_threshold 1000000000 -flags +cgop+ildct+ilme -top 1 -threads 1 -bitexact mpeg2-tv.mp4
sums mpeg2-tv.mp4 yuv420p >mpeg2-tv.mp4.md5
f $(src 150x98 24) -pix_fmt yuv420p -c:v mpeg1video -flags +cgop -q:v 12 -bf 2 -g 12 -sc_threshold 1000000000 -threads 1 -bitexact mpeg1.mkv
sums mpeg1.mkv yuv420p >mpeg1.mkv.md5

# MPEG-4 Part 2: ffmpeg's encoder in MP4, with its headers in the esds, and in
# Matroska, interlaced and with quarter samples; and Xvid's in AVI, which has no headers
# apart and no times for the B frames. Samples depend on the inverse transform, so it is named.
# The second has to say who wrote it: ffmpeg predicts such fields in its own way.
# With several threads ffmpeg 6.1 decodes interlaced pictures in other ways each time.
m4() { sums "$1" yuv420p -threads 1 -idct simple -flags bitexact >"$1.md5"; }
m="-pix_fmt yuv420p -q:v 9 -bf 2 -threads 1"
f $(src 150x98 40) $m -c:v mpeg4 -flags +cgop+mv4 -g 16 -sc_threshold 1000000000 -bitexact mpeg4.mp4
m4 mpeg4.mp4
f $(src 160x96 24) $m -c:v mpeg4 -flags +cgop+qpel+ildct+ilme -g 12 -sc_threshold 1000000000 mpeg4.mkv
m4 mpeg4.mkv
f $(src 160x96 24) $m -c:v libxvid -flags +qpel+mv4 -g 12 xvid.avi
m4 xvid.avi

# Theora in Ogg and Matroska; and Motion JPEG as cameras have it: 4:2:0 in
# QuickTime, and 4:2:2 in AVI.
f $(src 150x98 40) -pix_fmt yuv420p -c:v libtheora -q:v 3 -g 16 -bitexact theora.ogv
sums theora.ogv yuv420p >theora.ogv.md5
f $(src 150x98 24) -pix_fmt yuv444p -c:v libtheora -q:v 1 -g 12 -bitexact theora.mkv
sums theora.mkv yuv444p >theora.mkv.md5
mj() { sums "$1" "$2" -threads 1 -idct simple -flags bitexact >"$1.md5"; }
f $(src 150x98 18) -pix_fmt yuvj420p -c:v mjpeg -q:v 12 -bitexact mjpeg.mov
mj mjpeg.mov yuvj420p
f $(src 160x96 18) -pix_fmt yuvj422p -c:v mjpeg -q:v 12 -huffman default -bitexact mjpeg.avi
mj mjpeg.avi yuvj422p

# H.265 of interlaced video, each picture one field, the upper field first and
# the lower one first. ffmpeg's decoder gives out the fields, so its sums are of
# fields put together two by two.
fp="interlace=1:keyint=16:min-keyint=16:scenecut=0:no-open-gop=1:bframes=3:log-level=none:pools=1:frame-threads=1:info=0:repeat-headers=0"
for o in tff:1:top bff:2:bottom; do
	n=${o%%:*}
	first=${o##*:}
	i=${o#*:}
	f $(src 160x128 24) -vf setfield=$n,separatefields -pix_fmt yuv420p -c:v libx265 -crf 34 \
		-x265-params $(echo $fp | sed "s/interlace=1/interlace=${i%%:*}/") -tag:v hvc1 h265-fields-$n.mp4
	ffmpeg -v error -i h265-fields-$n.mp4 -map 0:v:0 -vf weave=first_field=$first -fps_mode passthrough -pix_fmt yuv420p -f framemd5 - |
		awk -F', *' '!/^#/ {print $6}' >h265-fields-$n.mp4.md5
done
