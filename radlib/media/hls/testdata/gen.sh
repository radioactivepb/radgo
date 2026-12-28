#!/bin/sh
# The streams that the tests serve, made with ffmpeg.
set -e
cd "$(dirname "$0")"
rm -rf ts fmp4 split aes
mkdir ts fmp4 split aes
video="-f lavfi -i testsrc=size=96x64:rate=25:duration=6"
sound="-f lavfi -i sine=frequency=440:sample_rate=22050:duration=6"
v="-c:v libx264 -preset veryslow -b:v 30k -g 50 -keyint_min 50 -sc_threshold 0"
a="-c:a aac -b:a 24k -ac 1"
hls="-f hls -hls_time 2 -hls_playlist_type vod"
ffmpeg -v error $video $sound $v $a $hls -hls_segment_filename ts/%d.ts ts/index.m3u8
ffmpeg -v error $video $sound $v $a $hls -hls_segment_type fmp4 -hls_segment_filename fmp4/%d.m4s fmp4/index.m3u8
# Sound kept apart from the pictures, in two languages.
ffmpeg -v error $video $v $hls -hls_segment_filename split/v%d.ts split/video.m3u8
ffmpeg -v error $sound $a $hls -hls_segment_filename split/en%d.ts split/en.m3u8
ffmpeg -v error -f lavfi -i sine=frequency=880:sample_rate=22050:duration=6 $a $hls -hls_segment_type fmp4 -hls_fmp4_init_filename fr-init.mp4 -hls_segment_filename split/fr%d.m4s split/fr.m3u8
cat > split/master.m3u8 <<END
#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="English",LANGUAGE="en",DEFAULT=YES,AUTOSELECT=YES,URI="en.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="Français",LANGUAGE="fr",AUTOSELECT=YES,URI="fr.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="s",NAME="English",LANGUAGE="en",URI="subs.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=90000,RESOLUTION=96x64,CODECS="avc1.64000a,mp4a.40.2",AUDIO="a",SUBTITLES="s"
video.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=960x640,AUDIO="a",SUBTITLES="s"
missing.m3u8
END
# Subtitles in two segments, with a cue that spans both. 126000 is where
# ffmpeg's transport streams begin.
cat > split/subs.m3u8 <<END
#EXTM3U
#EXT-X-TARGETDURATION:3
#EXTINF:3,
s0.vtt
#EXTINF:3,
s1.vtt
#EXT-X-ENDLIST
END
printf 'WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:126000,LOCAL:00:00:00.000\n\n00:00:01.000 --> 00:00:02.000\nOne\n\n00:00:02.500 --> 00:00:03.500\nTwo\n' > split/s0.vtt
printf 'WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:216000,LOCAL:00:00:01.000\n\n00:00:02.500 --> 00:00:03.500\nTwo\n\n00:00:04.000 --> 00:00:05.000\nThree\n' > split/s1.vtt
# Encrypted with AES-128, the IV the segment's number.
printf 'radgo-test-key-1' > aes/key
printf 'key\naes/key\n' > aes/keyinfo
ffmpeg -v error $video $sound $v $a $hls -hls_key_info_file aes/keyinfo -hls_segment_filename aes/%d.ts aes/index.m3u8
rm aes/keyinfo
