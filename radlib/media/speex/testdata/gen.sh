#!/bin/sh
# Makes the files of this folder with ffmpeg, speexenc and speexdec 1.2.1.
# The .ref files hold every 7th sample of what speexdec gives, as 16-bit
# numbers, one to a line.
set -eu
cd "$(dirname "$0")"

# Something like speech: a voice, hiss, a pause and a rising tone.
voice='if(lt(mod(t,1),0.4), 0.2*sin(2*PI*150*t)+0.1*sin(2*PI*300*t)+0.07*sin(2*PI*450*t),
	if(lt(mod(t,1),0.6), 0.1*random(0)-0.05, if(lt(mod(t,1),0.8), 0, 0.4*sin(2*PI*(500+200*t)*t))))'

make() { # name rate channels encoder-options...
	name=$1 rate=$2 ch=$3
	shift 3
	expr=$voice
	[ "$ch" = 2 ] && expr="$voice|0.4*($voice)"
	ffmpeg -v error -y -f lavfi -i "aevalsrc=exprs='$(echo "$expr" | tr -d '\n\t' | sed 's/,/\\,/g')':s=$rate:d=2.5" \
		-c:a pcm_s16le in.wav
	speexenc "$@" in.wav "$name.spx" >/dev/null 2>&1
	speexdec "$name.spx" out.wav >/dev/null 2>&1
	tail -c +45 out.wav | od -An -v -td2 -w2 | awk 'NR%7==1 { print $1 }' >"$name.ref"
	rm in.wav out.wav
}

make nb 8000 1 --narrowband --quality 8
make wb 16000 2 --wideband --stereo --vbr --nframes 3
make uwb 32000 1 --ultra-wideband --vbr --dtx

# A file of FFmpeg, with a page to every few packets.
ffmpeg -v error -y -f lavfi -i "sine=frequency=300:sample_rate=16000:duration=6" -c:a libspeex -page_duration 100000 \
	-f ogg ffmpeg.spx
