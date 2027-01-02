#!/bin/sh
# kit.sh OUT.tar.gz [ARCH]: packs the tests for real cards, with their clips
# and run.sh, for a computer without Go. ARCH is amd64 (default) or arm64.
set -e
out=$(realpath "$1")
video=$(realpath "$(dirname "$0")/../../..")
dir=$(mktemp -d)
trap 'rm -r "${dir:?}"' EXIT
kit=$dir/radgo-video-kit
mkdir -p "$kit/internal/vaapi"
(cd "$video" && tar --exclude=fuzz -cf - internal/vkvideo/testdata internal/h264/testdata internal/h265/testdata \
	internal/vp9/testdata internal/av1hdr/testdata decode/testdata) | tar -C "$kit" -xf -
export CGO_ENABLED=0 GOOS=linux GOARCH="${2:-amd64}"
(cd "$video/internal/vkvideo" && go test -c -trimpath -o "$kit/internal/vkvideo/vkvideo.test" .)
(cd "$video/internal/vaapi" && go test -c -trimpath -o "$kit/internal/vaapi/vaapi.test" .)
(cd "$video/decode" && go test -c -trimpath -o "$kit/decode/decode.test" .)
cat >"$kit/run.sh" <<'RUN'
#!/bin/sh
# Tests the video decoders of this computer's graphics cards. It opens no
# window and takes a few minutes. What it says is in result.txt.
#
# "run.sh damaged" sends damaged video instead. That may make a card's video
# unit hang, and the driver then resets the card, which can take the desktop
# with it: close your work first.
cd "$(dirname "$0")" || exit 1
export RADLIB_VIDEO_TEST=need
out=$PWD/result.txt
if [ "$1" = damaged ]; then
	out=$PWD/result-damaged.txt
	(cd decode && nice ./decode.test -test.v -test.timeout=30m -test.run=Damaged; echo "damaged: exit code $?") >"$out" 2>&1
else
	{
		uname -srm
		(cd internal/vkvideo && nice ./vkvideo.test -test.v -test.timeout=20m -test.run='^(TestCards|TestCardSpeed)$'; echo "cards: exit code $?")
		# Cards without VA-API are no fault.
		(cd internal/vaapi && RADLIB_VIDEO_TEST= nice ./vaapi.test -test.v -test.timeout=20m -test.run='^TestCards$'; echo "va-api: exit code $?")
		(cd decode && nice ./decode.test -test.v -test.timeout=20m -test.skip=Damaged; echo "decode: exit code $?")
	} >"$out" 2>&1
fi
grep -E '^ *--- FAIL|^panic|decoded right|frames a second|NOTE|no card decodes|exit code' "$out"
RUN
chmod +x "$kit/run.sh"
tar -C "$dir" -czf "$out" radgo-video-kit
