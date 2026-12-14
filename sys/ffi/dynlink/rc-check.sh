#!/usr/bin/env bash
# rc-check.sh: run the fake-cgo shim's tests and the Vulkan device demo
# under a named Go toolchain, such as a release candidate:
#
#   sys/ffi/dynlink/rc-check.sh go1.27rc1
#
# Run it from anywhere in radlib-go on linux/amd64 with lavapipe installed
# (Debian/Ubuntu: mesa-vulkan-drivers), Mesa EGL (libegl1 libgles2
# libegl-mesa0) and, for the linux/386 checks, 32-bit glibc with
# /lib/ld-linux.so.2 (Debian/Ubuntu: dpkg --add-architecture i386 &&
# apt-get install libc6:i386), and, for the linux/arm64 checks under
# emulation, qemu-user-static and libc6-arm64-cross. The toolchain is fetched through
# GOTOOLCHAIN. Do it when each Go RC lands (about two months before the
# release) and before adding a release to Verified in versions.go. The
# ffi_unverified_go tag lifts the version guard for this run only.
#
# Exit status: 0 all passed, 1 a check failed, 2 usage or environment.
set -euo pipefail
tc=${1:?usage: rc-check.sh go1.X.0 | go1.XrcN}
cd "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
export GOTOOLCHAIN=$tc CGO_ENABLED=0 GOFLAGS=-tags=ffi_unverified_go
echo "== $(go version)"
[ "$(go env GOOS)/$(go env GOARCH)" = linux/amd64 ] || { echo "needs linux/amd64"; exit 2; }
ls /usr/share/vulkan/icd.d/lvp_icd*.json >/dev/null 2>&1 || echo "warning: lavapipe ICD not found; the Vulkan checks will skip"
ldconfig -p 2>/dev/null | grep -q "libEGL.so.1 " || echo "warning: libEGL.so.1 not found (Debian/Ubuntu: libegl1 libgles2 libegl-mesa0); the EGL check will skip"
fail=0
echo "== fake cgo (CGO_ENABLED=0)"
go vet ./sys/ffi/... || fail=1
go test -count=1 -v ./sys/ffi/... 2>&1 | grep -E '^(---|ok|FAIL|panic)|loader|device' || true
go test -count=1 ./sys/ffi/... >/dev/null || fail=1
go test -count=3 -run 'StackMove|ThreadsAndGC|Signal|Vulkan' ./sys/ffi/dynlink/ >/dev/null || fail=1
echo "== device demo"
st=0; go run ./sys/ffi/dynlink/internal/vkprobe/vkdemo || st=$?
[ "$st" = 0 ] || [ "$st" = 2 ] || fail=1
if [ -e /lib/ld-linux.so.2 ]; then
	echo "== fake cgo, linux/386 (32-bit glibc found)"
	GOARCH=386 go vet ./sys/ffi/... || fail=1
	GOARCH=386 go vet -tags dynlink386 ./sys/ffi/dynlink/ || fail=1
	GOARCH=386 go test -count=1 -tags dynlink386 ./sys/ffi/... || fail=1
else
	echo "warning: no 32-bit glibc (/lib/ld-linux.so.2); the linux/386 checks skip"
fi
sysroot=/usr/aarch64-linux-gnu
if command -v qemu-aarch64-static >/dev/null && [ -e "$sysroot/lib/ld-linux-aarch64.so.1" ]; then
	echo "== fake cgo, linux/arm64 under qemu-aarch64 (emulated, not a real arm64 machine)"
	GOARCH=arm64 go vet ./sys/ffi/... || fail=1
	GOARCH=arm64 go test -count=1 -exec "qemu-aarch64-static -L $sysroot" ./sys/ffi/... || fail=1
else
	echo "warning: no qemu-aarch64-static or arm64 glibc in $sysroot (Debian/Ubuntu: qemu-user-static libc6-arm64-cross); the linux/arm64 checks skip"
fi
if command -v gcc >/dev/null; then
	echo "== real cgo (CGO_ENABLED=1)"
	CGO_ENABLED=1 go test -count=1 ./sys/ffi/dynlink/ || fail=1
fi
if [ "$fail" = 0 ]; then echo "rc-check $tc: PASS"; else echo "rc-check $tc: FAIL"; fi
exit $fail
