#!/usr/bin/env bash
# Installs the outside tools radlib-go's interop tests drive, on the GitHub
# macOS and Windows runners (.github/workflows/ci-desktop.yml). A test whose
# tool is missing skips, so a package that fails to install is a warning,
# not an error: the job log and the skip count say what didn't run.
# Linux-only tools (unsquashfs, secret-tool, gdbus, appstreamcli, ...) and
# LibreOffice (soffice) are left out.
# Usage: scripts/ci-install-tools.sh            (macOS: Homebrew)
#        scripts/ci-install-tools.sh <msys2-dir> (Windows: MSYS2 + Chocolatey)
set -uo pipefail
warn() { echo "::warning::$*"; }

case "$(uname -s)" in
Darwin)
	export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_ENV_HINTS=1
	for f in sevenzip p7zip xz zstd lz4 bzip2 poppler pandoc exiftool ffmpeg mkvtoolnix minisign bsdiff openssl@3; do
		brew install --quiet "$f" >/dev/null 2>&1 || warn "brew install $f failed"
	done
	# Keg-only: put real OpenSSL ahead of the system LibreSSL.
	echo "$(brew --prefix openssl@3)/bin" >>"$GITHUB_PATH"
	echo "$(brew --prefix bzip2)/bin" >>"$GITHUB_PATH"
	;;
MINGW* | MSYS* | CYGWIN*)
	msys=${1:?usage: ci-install-tools.sh <msys2-dir>}
	msys=$(cygpath -u "$msys")
	if [ "$(uname -m)" = aarch64 ] || [ "${PROCESSOR_ARCHITECTURE:-}" = ARM64 ]; then
		env=clangarm64 pre=mingw-w64-clang-aarch64
	else
		env=ucrt64 pre=mingw-w64-ucrt-x86_64
	fi
	for p in 7zip xz zstd lz4 bzip2 poppler openssl ffmpeg minisign; do
		"$msys/usr/bin/pacman.exe" -S --noconfirm --needed "$pre-$p" >/dev/null 2>&1 || warn "pacman $pre-$p failed"
	done
	# MSYS-side packages (plain msys2 environment).
	for p in perl-Image-ExifTool; do
		"$msys/usr/bin/pacman.exe" -S --noconfirm --needed "$p" >/dev/null 2>&1 || warn "pacman $p failed"
	done
	cygpath -w "$msys/$env/bin" >>"$GITHUB_PATH"
	if command -v choco >/dev/null; then
		for p in pandoc mkvtoolnix; do
			choco install -y --no-progress "$p" >/dev/null 2>&1 || warn "choco install $p failed"
		done
		echo 'C:\Program Files\MKVToolNix' >>"$GITHUB_PATH"
		echo 'C:\Program Files\Pandoc' >>"$GITHUB_PATH"
	else
		warn "no choco on this image: pandoc, mkvtoolnix not installed"
	fi
	;;
*) warn "ci-install-tools.sh: nothing to do on $(uname -s)" ;;
esac
exit 0
