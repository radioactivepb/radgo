#!/usr/bin/env bash
# Installs the outside tools radgo's interop tests drive (mostly radlib/),
# on the GitHub Linux, macOS and Windows runners
# (.github/workflows/ci-desktop.yml). A test whose tool is missing skips, so a package that fails to install is a warning,
# not an error: the job log and the skip count say what didn't run.
# LibreOffice (soffice) is installed only on Linux amd64, and only when
# the workflow sets RADGO_LIBREOFFICE=1 (radgo #9: the office-format
# interop tests in radlib/doc run in their own step there); the Linux-only
# tools (unsquashfs, secret-tool, appstreamcli, ...) are installed on
# Linux only.
# Usage: scripts/ci-install-tools.sh            (Linux: apt; macOS: Homebrew)
#        scripts/ci-install-tools.sh <msys2-dir> (Windows: MSYS2 + Chocolatey)
set -uo pipefail
warn() { echo "::warning::$*"; }

# install_gopls installs gopls for radlib/net/lsp's interop tests into
# $(go env GOPATH)/bin, where they look for it. Pinned so a gopls release
# cannot break CI. Each system calls it early, after only the lines that
# must hold if the step timeout ends the installs. clangd comes from apt
# and MSYS2; macOS runs without it (Homebrew has it only in the large
# llvm formula).
install_gopls() {
	if command -v go >/dev/null; then
		go install golang.org/x/tools/gopls@v0.25.0 >/dev/null 2>&1 || warn "go install gopls failed"
	else
		warn "no go on PATH: gopls not installed"
	fi
}

case "$(uname -s)" in
Linux)
	install_gopls
	# Ubuntu runners. libc6:i386 gives /lib/ld-linux.so.2 for sys/ffi/dynlink's
	# 386 tests (amd64 runner only; the arm64 image has no i386 packages).
	sudo apt-get update -qq || warn "apt-get update failed"
	pkgs=(7zip xz-utils zstd lz4 bzip2 poppler-utils pandoc libimage-exiftool-perl ffmpeg
		mkvtoolnix minisign bsdiff openssl squashfs-tools desktop-file-utils xdg-utils
		libsecret-tools dbus appstream ncurses-bin python3 python3-venv clangd zsh fish
		mesa-vulkan-drivers vulkan-validationlayers libvulkan-dev glslang-tools libva-dev)
	for p in "${pkgs[@]}"; do
		sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends "$p" >/dev/null 2>&1 || warn "apt-get install $p failed"
	done
	# p7zip 16.02 can't read every method the writer uses; the 7zip package
	# (7-Zip 23+) installs 7zz, and may not provide a 7z name.
	if command -v 7zz >/dev/null && { ! command -v 7z >/dev/null || 7z 2>&1 | head -3 | grep -q p7zip; }; then
		sudo ln -sf "$(command -v 7zz)" /usr/local/bin/7z
	fi
	# app/cli's completion script tests (bash, zsh, fish, pwsh) run only
	# with RADGO_SHELL_TESTS=1, and skip a shell that is missing.
	[ -n "${GITHUB_ENV:-}" ] && echo "RADGO_SHELL_TESTS=1" >>"$GITHUB_ENV"
	# Mesa's software Vulkan driver shares memory only if it can open this.
	sudo touch /dev/udmabuf && sudo chmod a+rw /dev/udmabuf || warn "no /dev/udmabuf"
	# gfx/gpu's tests draw with Mesa's software Vulkan driver, and are not
	# to skip here.
	[ -n "${GITHUB_ENV:-}" ] && echo "RADUI_GPU_TEST=need" >>"$GITHUB_ENV"
	# net/mailmsg reads its messages back with Python's email package, and
	# net/mailsubmit sends through aiosmtpd (radgo #18). aiosmtpd goes in
	# a venv, from a requirements file pinned with hashes, not as root.
	if command -v python3 >/dev/null; then
		[ -n "${GITHUB_ENV:-}" ] && echo "RADLIB_MAILMSG_PYTHON=1" >>"$GITHUB_ENV"
		req="$(dirname "$0")/../radlib/internal/interop/requirements-mail.txt"
		# Never a fixed name under /tmp: another user could have made it,
		# and its python would run as us.
		if [ -n "${RUNNER_TEMP:-}" ]; then
			venv="$RUNNER_TEMP/radgo-mail-venv"
		else
			venv=$(mktemp -d) || venv=
		fi
		if [ -n "$venv" ] && python3 -m venv "$venv" >/dev/null 2>&1; then
			"$venv/bin/python" -m pip install -q --require-hashes -r "$req" >/dev/null 2>&1 ||
				warn "aiosmtpd install failed"
			if "$venv/bin/python" -I -c "import aiosmtpd" 2>/dev/null; then
				[ -n "${GITHUB_ENV:-}" ] && echo "RADLIB_SMTP_AIOSMTPD=1" >>"$GITHUB_ENV" &&
					echo "RADLIB_PYTHON=$venv/bin/python" >>"$GITHUB_ENV"
			fi
		else
			warn "aiosmtpd install failed: no venv"
		fi
	fi
	# LibreOffice for radlib/doc's interop tests (radgo #9). Writer and
	# Calc without the GUI; the workflow's own step sets SOFFICE.
	if [ "$(uname -m)" = x86_64 ] && [ "${RADGO_LIBREOFFICE:-}" = 1 ]; then
		sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
			libreoffice-writer-nogui libreoffice-calc-nogui >/dev/null 2>&1 || warn "LibreOffice install failed"
	fi
	if [ "$(uname -m)" = x86_64 ]; then
		sudo dpkg --add-architecture i386 && sudo apt-get update -qq &&
			sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends libc6:i386 >/dev/null 2>&1 ||
			warn "libc6:i386 failed"
	fi
	;;
Darwin)
	export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_ENV_HINTS=1
	# Keg-only: put real OpenSSL ahead of the system LibreSSL. First, so
	# it holds even if the workflow's step timeout ends the installs.
	echo "$(brew --prefix openssl@3)/bin" >>"$GITHUB_PATH"
	echo "$(brew --prefix bzip2)/bin" >>"$GITHUB_PATH"
	install_gopls
	# app/cli's completion script tests: zsh and /bin/bash 3.2 are there.
	echo "RADGO_SHELL_TESTS=1" >>"$GITHUB_ENV"
	# Each formula gets brew_limit seconds. Without a bottle for the
	# runner (Intel Macs), brew builds from source; on macos-15-intel that
	# ran past the job's 60 minutes (Dec 20). On timeout the whole process
	# group (brew and its compilers) is killed and the tests that need the
	# tool skip. macOS has no timeout(1); perl is always there.
	brew_limit=360
	formulas="sevenzip p7zip xz zstd lz4 bzip2 poppler pandoc exiftool ffmpeg mkvtoolnix minisign bsdiff openssl@3"
	# Intel: only what installs in a few minutes. Every other formula ran
	# out the limit, so the step used its whole 25 minutes on one of the
	# account's five macOS slots and never got past pandoc (Dec 21).
	# mac-arm64 has bottles and tests with every tool.
	if [ "$(uname -m)" = x86_64 ]; then formulas="sevenzip p7zip xz bzip2"; fi
	for f in $formulas; do
		echo "$(date -u +%H:%M:%S) brew install $f"
		perl -e '
			my $limit = shift;
			my $pid = fork() // die "fork: $!";
			if ($pid == 0) { setpgrp(0, 0); exec(@ARGV) or exit 127 }
			local $SIG{ALRM} = sub { kill("KILL", -$pid); waitpid($pid, 0); exit 124 };
			alarm $limit;
			waitpid($pid, 0);
			exit($? & 127 ? 128 + ($? & 127) : $? >> 8);
		' "$brew_limit" brew install --quiet "$f" >/dev/null 2>&1
		case $? in
		0) ;;
		124) warn "brew install $f: no result after ${brew_limit}s (building from source?), skipped" ;;
		*) warn "brew install $f failed" ;;
		esac
	done
	;;
MINGW* | MSYS* | CYGWIN*)
	msys=${1:?usage: ci-install-tools.sh <msys2-dir>}
	msys=$(cygpath -u "$msys")
	install_gopls
	if [ "$(uname -m)" = aarch64 ] || [ "${PROCESSOR_ARCHITECTURE:-}" = ARM64 ]; then
		env=clangarm64 pre=mingw-w64-clang-aarch64
	else
		env=ucrt64 pre=mingw-w64-ucrt-x86_64
	fi
	for p in 7zip xz zstd lz4 bzip2 poppler openssl ffmpeg minisign clang-tools-extra; do
		"$msys/usr/bin/pacman.exe" -S --noconfirm --needed "$pre-$p" >/dev/null 2>&1 || warn "pacman $pre-$p failed"
	done
	cygpath -w "$msys/$env/bin" >>"$GITHUB_PATH"
	if command -v choco >/dev/null; then
		for p in pandoc mkvtoolnix exiftool; do
			choco install -y --no-progress "$p" >/dev/null 2>&1 || warn "choco install $p failed"
		done
		echo 'C:\Program Files\MKVToolNix' >>"$GITHUB_PATH"
		echo 'C:\Program Files\Pandoc' >>"$GITHUB_PATH"
	else
		warn "no choco on this image: pandoc, mkvtoolnix, exiftool not installed"
	fi
	;;
*) warn "ci-install-tools.sh: nothing to do on $(uname -s)" ;;
esac
exit 0
