#!/bin/bash
# usage: sh1.sh font script dir "hex hex;hex hex"
export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/fmt/gotmp
cd /root/work/fmt/radlib
FONT=$1 SCRIPT=$2 DIR=$3 TEXT="$4" go test -v -count=1 -run TestShapeOne ./internal/zzfmt | grep "^GO"
echo "$4" | tr ';' '\n' | while read l; do dec=$(for h in $l; do printf "%d " 0x$h; done); printf "%s\t%s\t%s\t\t%s\t0\t0\t\n" "$1" "$dec" "$2" "$3"; done | /root/work/fmt/hb/drv | sed 's/^/HB /'
