#!/bin/bash
# run-smoke-2.0.sh - v2.0.0 smoke tests as a factory acceptance test (macOS on Apple silicon, Fedora KDE Plasma Wayland x86_64, Raspberry Pi OS Wayland on a Pi 5).
# Source of truth: ../v2.0.0-smoke-tests.md. The instructions for you are read from that file.
#
# Usage:  bash run-smoke-2.0.sh [--auto-only | --manual-only] [--only M3,M9] [--with-optional] [--help]
#   --auto-only      run only the automatic items (no questions; you can walk away)
#   --manual-only    run only the items that need your eyes or hands
#   --only IDS       comma list of item IDs (M1..M13, M6B, MC1..MC6, MP1..MP3, MZ | F1..F13, F8B, F10B, F10C, FX1..FX4, FC1..FC5, FP1..FP6, FZ;
#                    on a Pi the F list minus F5, F6, F13, FC3, FC5 and FX1..FX4; FP5 and FP6 run on the Pi only)
#   --with-optional  also run the items marked optional (they are skipped by default)
#   --start-at ID    start at item ID and skip every item before it in the run order
#                    (a hands item such as M8 also skips all of part 1, the automatic tests)
#
# Dev options (testing the script itself; Josh does not need these):
#   RADTEST_SRC=<dir>          clone from <dir>/<repo> instead of https://git.radon.win/radon/<repo>.git
#   RADTEST_DIR=<dir>          work dir instead of ~/Downloads/radtest-2.0
#   RADTEST_GOTOOLCHAIN=<tc>   instead of go1.26.12
#   RADTEST_DISTRO=<d>         fedora or rpios, instead of detecting it from /etc/os-release
#
# Bash 3.2 compatible (macOS default /bin/bash): no associative arrays, no ${v,,}, no mapfile.
# Everything runs inside main(), which is called on the last line: the script checks out
# other commits of the repository it lives in, and bash has read the whole file by then.

# shellcheck disable=SC2015,SC2012,SC2329
# (note/bad always succeed, so "A && note || bad" is safe; ls only lists
# names the script made; functions are called through "item_$id".)

# The commits under test. Change them here only.
RADLIB_COMMIT=443148b2
RADUI_COMMIT=97f41e0

BASE="${RADTEST_DIR:-$HOME/Downloads/radtest-2.0}"
LOGDIR="$BASE/logs"
BIN="$BASE/bin"
LIB="$BASE/radlib-go"
UI="$BASE/radui-go"
KIT="$BASE/tmp/kit"            # copy of the kit (this file's ../), made before the checkouts move
KIT_MD="$KIT/v2.0.0-smoke-tests.md"
HELPER_DIR=zz_radtest20         # where the helpers' source is copied into a checkout, for a moment
STAMP="$BASE/logs/.run-start"
# Folders the items make under $BASE; all are removed again.
TAB=$(printf '\t')

AUTO_ONLY=0
MANUAL_ONLY=0
WITH_OPT=0
ONLY=""
START_AT=""
while [ $# -gt 0 ]; do
  case "$1" in
    --auto-only) AUTO_ONLY=1 ;;
    --manual-only) MANUAL_ONLY=1 ;;
    --with-optional) WITH_OPT=1 ;;
    --only) shift; ONLY=$(printf '%s' "$1" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    --only=*) ONLY=$(printf '%s' "${1#--only=}" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    --start-at) shift; START_AT=$(printf '%s' "$1" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    --start-at=*) START_AT=$(printf '%s' "${1#--start-at=}" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
    *) echo "Unknown option: $1 (try --help)"; exit 2 ;;
  esac
  shift
done

if [ "$AUTO_ONLY" = 1 ] && [ "$MANUAL_ONLY" = 1 ]; then
  echo "--auto-only and --manual-only cannot be used together."; exit 2
fi

in_list_sa() { case " $2 " in *" $1 "*) return 0 ;; esac; return 1; }
# before_start ID: true when --start-at is set and ID comes before it in the run order.
before_start() {
  [ -z "$START_AT" ] && return 1
  for _x in $AUTO_IDS $MANUAL_IDS $LAST_ID; do
    [ "$_x" = "$START_AT" ] && return 1
    [ "$_x" = "$1" ] && return 0
  done
  return 1
}

# ---------- colours ----------
# Only the instructions for you are cyan (bold bright cyan); PASS is green and FAIL red.
C_INSTR=""; C_PASS=""; C_FAIL=""; C_FAILLINE=""; C_OFF=""
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_INSTR=$'\033[1;96m'; C_PASS=$'\033[32m'; C_FAIL=$'\033[1;91m'; C_FAILLINE=$'\033[1;91m'; C_OFF=$'\033[0m'
fi
# show_instr: prints its stdin in the instruction colour, line by line.
show_instr() {
  while IFS= read -r _l; do printf '%s%s%s\n' "$C_INSTR" "$_l" "$C_OFF"; done
}
# show_out: command output to the screen; a line that reports a failure
# (FAIL, panic:, ERROR) is printed whole in bold red so it stands out.
show_out() {
  while IFS= read -r _l; do
    case "$_l" in
      *FAIL*|*panic:*|*ERROR*) printf '%s%s%s\n' "$C_FAILLINE" "$_l" "$C_OFF" ;;
      *) printf '%s\n' "$_l" ;;
    esac
  done
}
# say: extra hints from the script itself. Plain text, never cyan (cyan is only for the .md text).
say() { printf '%s\n' "$*"; }

# ---------- OS detection ----------
case "$(uname -s)" in
  Darwin) OSNAME=mac ;;
  Linux)  OSNAME=fedora ;;   # every Linux machine: Fedora (DISTRO=fedora) or Raspberry Pi OS (DISTRO=rpios)
  *) echo "Unsupported OS $(uname -s). Use run-smoke-2.0.ps1 on Windows."; exit 2 ;;
esac

# DISTRO and ARCH (Linux): Raspberry Pi OS is told apart by /etc/os-release.
ARCH=$(uname -m)
DISTRO=other; DISTRO_PRETTY=""
if [ "$OSNAME" = fedora ] && [ -r /etc/os-release ]; then
  _id=$(grep -E '^ID=' /etc/os-release | head -1 | cut -d= -f2 | tr -d '"')
  _idlike=$(grep -E '^ID_LIKE=' /etc/os-release | head -1 | cut -d= -f2 | tr -d '"')
  DISTRO_PRETTY=$(grep -E '^PRETTY_NAME=' /etc/os-release | head -1 | cut -d= -f2 | tr -d '"')
  case "$_id" in
    fedora) DISTRO=fedora ;;
    raspbian) DISTRO=rpios ;;
    *) case " $_idlike " in *" fedora "*) DISTRO=fedora ;; esac ;;
  esac
  # Raspberry Pi OS on 64 bit says ID=debian; the Pi model file and the Pi repository tell it apart.
  if [ "$DISTRO" = other ] && { grep -qi 'raspberry pi' /proc/device-tree/model 2>/dev/null || grep -qi raspberry /etc/os-release 2>/dev/null || [ -e /etc/rpi-issue ] || [ -e /etc/apt/sources.list.d/raspi.list ] || [ -e /etc/apt/sources.list.d/raspi.sources ]; }; then DISTRO=rpios; fi
fi
[ -n "${RADTEST_DISTRO:-}" ] && DISTRO=$RADTEST_DISTRO   # dev only: pretend to be fedora or rpios
REPORT_TAG=$OSNAME
[ "$DISTRO" = rpios ] && REPORT_TAG=raspberrypi
# Session and compositor (Linux): printed in the report; labwc on current Pi OS images, Wayfire on older ones.
SESSION_TYPE="${XDG_SESSION_TYPE:-unset}"
COMPOSITOR=""
detect_compositor() {
  local c
  for c in labwc wayfire plasmashell kwin_wayland; do
    if pgrep -x "$c" >/dev/null 2>&1; then COMPOSITOR="$COMPOSITOR${COMPOSITOR:+ }$c"; fi
  done
  [ -z "$COMPOSITOR" ] && COMPOSITOR="${XDG_CURRENT_DESKTOP:-unknown}"
}
[ "$OSNAME" = fedora ] && detect_compositor

# AUTO_IDS run by themselves. MANUAL_IDS need your eyes (EYES) or your hands (HANDS).
if [ "$OSNAME" = mac ]; then
  AUTO_IDS="M1 M2 M6 M6B MC1 MC2 MP1 MP2 MP3"
  MANUAL_IDS="M3 M4 M5 M7 M8 M9 M10 M11 M12 M13 MC3 MC4 MC5 MC6"
  OPTIONAL_IDS="M4 M6B M12 M13 MC1 MC2 MC3 MC4 MC5 MC6"
  LAST_ID=MZ
else
  AUTO_IDS="F1 F2 F4 F8 F8B FX1 FC5 FP1 FP2 FP3 FP4"
  MANUAL_IDS="F3 F5 F6 F7 F9 F10 F10B F10C F11 F12 F13 FX2 FX3 FX4 FC1 FC2 FC3 FC4"
  OPTIONAL_IDS="F3 F4 F6 F8B F12 FC1 FC2 FC3 FC4 FC5"
  LAST_ID=FZ
  PI_SKIP=""
  # FP5 and FP6 are arm only (the Pi); on Fedora they are recorded as SKIP.
  NOTPI_SKIP="FP5 FP6"
  if [ "$DISTRO" = rpios ]; then
    NOTPI_SKIP=""
    # Raspberry Pi 5: the Fedora list minus the KDE, x86 and Fedora-only items, which are recorded as SKIP.
    PI_SKIP="F5 F6 F13 FC3 FC5 FX1 FX2 FX3 FX4"
    AUTO_IDS="F1 F2 F4 F8 F8B FP1 FP2 FP3 FP4 FP5 FP6"
    MANUAL_IDS="F3 F7 F9 F10 F10B F10C F11 F12 FC1 FC2 FC4"
    OPTIONAL_IDS="F3 F4 F8B F12 FC1 FC2 FC4"
  fi
fi
# --start-at: check the ID; a hands item as the start skips part 1 altogether.
if [ -n "$START_AT" ]; then
  if ! in_list_sa "$START_AT" "$AUTO_IDS $MANUAL_IDS $LAST_ID"; then
    echo "--start-at $START_AT: not an item on this machine. Items: $AUTO_IDS $MANUAL_IDS $LAST_ID"; exit 2
  fi
  if in_list_sa "$START_AT" "$MANUAL_IDS"; then MANUAL_ONLY=1; fi
fi
pi_skip_reason() {
  case "$1" in
    F5) echo "Plasma notification actions; not run on the Pi (the freedesktop notify path is tested on Fedora)" ;;
    F6) echo "plasmashell restart; there is no plasmashell on the Pi" ;;
    F13) echo "the Windows-built Notes archive is linux-amd64 and cannot run on arm64" ;;
    FC3) echo "needs kscreen-doctor (KDE); not run on the Pi" ;;
    FC5) echo "the 32-bit x86 loader does not exist on arm64" ;;
    FX1|FX2|FX3|FX4) echo "X11 backend items are Fedora only (Josh's list)" ;;
    FP5|FP6) echo "arm only: they run on the Raspberry Pi (linux/amd64 is what CI runs)" ;;
  esac
}

item_title() {
  case "$1" in
    M1|F1) echo "Short tests, both repos" ;;
    M2) echo "sys/pty on macOS" ;;
    M3) echo "sys/trash in the Finder's Trash" ;;
    M4) echo "sys/trash on a USB stick (optional)" ;;
    M5) echo "sys/notify banner" ;;
    M6) echo "sys/keyring in the login Keychain" ;;
    M6B) echo "TestKeychain (optional)" ;;
    M7) echo "Notes app with the new tray and notify calls (menu bar)" ;;
    M8|F10) echo "#118 CommandPalette" ;;
    M9|F10B) echo "#117 TabBar drag reorder" ;;
    M10|F10C) echo "#123 SpinBox locale" ;;
    M11|F11) echo "#121 dialog buttons and focus" ;;
    M12) echo "VoiceOver on the palette (optional, report only)" ;;
    M13) echo "VoiceOver gallery checklist (optional)" ;;
    MC1) echo "#61 Cocoa password and input-method tests (optional)" ;;
    MC2) echo "#94 Cocoa menu test (optional)" ;;
    MC3) echo "native menu shortcut and VoiceOver (optional)" ;;
    MC4|FC1) echo "#28 copy and paste with another app (optional)" ;;
    MC5|FC2) echo "#28 Japanese input in the code editor (optional)" ;;
    MC6|FC3) echo "#29 #108 superscripts and inline pictures at a larger scale (optional)" ;;
    MZ|FZ) echo "Nothing left behind" ;;
    F2) echo "sys/trash (freedesktop Trash)" ;;
    F3) echo "sys/trash on a USB stick or second disk (optional)" ;;
    F4) echo "sys/trash inside a Flatpak (optional)" ;;
    F5) echo "sys/notify on Plasma: actions, dismiss, icon path, tiny timeout" ;;
    F6) echo "#50 notifications across a panel restart (optional)" ;;
    F7) echo "sys/tray icon, tooltip and menu" ;;
    F8) echo "sys/keyring with the Secret Service (KDE Wallet; none is normal on a Pi)" ;;
    F8B) echo "TestLive against the Secret Service (optional)" ;;
    F9) echo "Notes app with the new tray and notify calls" ;;
    F12) echo "Orca on the palette and the code editor (optional, report only)" ;;
    F13) echo "#185 Notes archive built on Windows runs here" ;;
    FX1) echo "X11 backend under XWayland: window e2e tests" ;;
    FX2) echo "X11 backend under XWayland: window, typing, resize, close" ;;
    FX3) echo "X11 backend under XWayland: copy and paste with a Wayland app" ;;
    FX4) echo "X11 backend under XWayland: menus and popups" ;;
    FC4) echo "#199 PeerUID as root (optional)" ;;
    FC5) echo "#161 32-bit loader (optional)" ;;
    MP1) echo "Cocoa and NSAccessibility window tests (the rest of RADUI_E2E)" ;;
    MP2) echo "race detector on the macOS-only packages (cgo on)" ;;
    MP3|FP3) echo "system fonts: sysfont scan and pdfcanvas with RADUI_REQUIRE_FONTS" ;;
    FP1) echo "Wayland e2e tests in a private headless sway and Weston" ;;
    FP2) echo "Wayland e2e tests on this desktop's compositor" ;;
    FP4) echo "AT-SPI: TestPyatspi with the real registry" ;;
    FP5) echo "sys/ffi on arm64: fake cgo, real cgo and -race" ;;
    FP6) echo "32-bit ARM (GOARCH=arm) short tests, both repos" ;;
  esac
}
item_kind() { # AUTO, EYES or HANDS
  case "$1" in
    M5|F6|F13) echo EYES ;;
    M1|M2|M6|M6B|MC1|MC2|MP1|MP2|MP3|MZ|F1|F2|F4|F8|F8B|FX1|FC5|FP[1-6]|FZ) echo AUTO ;;
    *) echo HANDS ;;
  esac
}

in_list() { # ID LIST
  case " $2 " in *" $1 "*) return 0 ;; esac
  return 1
}
named_in_only() { [ -n "$ONLY" ] && case ",$ONLY," in *",$1,"*) return 0 ;; esac; return 1; }
selected() { # ID -> 0 if selected by --only (or no --only) and not before --start-at
  before_start "$1" && return 1
  [ -z "$ONLY" ] && return 0
  named_in_only "$1"
}
# wanted ID: selected, and not an optional item left out.
wanted() {
  selected "$1" || return 1
  in_list "$1" "$OPTIONAL_IDS" || return 0
  [ "$WITH_OPT" = 1 ] && return 0
  named_in_only "$1"
}

# ---------- state ----------
R_ID=(); R_TITLE=(); R_RES=(); R_NOTE=(); R_LOG=()
CUR_LOG=""; STEP_OUT=""; LAST_RC=0; TIMED_OUT=0
APP_PID=""; APP_KEY=""; APP_LOG=""; APP_MARK=0; BG_PIDS=""
SCALE_OUTPUT=""; SCALE_ORIG=""
DISPLAY_SCALE=""
START_TS=$(date '+%Y-%m-%d %H:%M:%S')
DATE_STAMP=$(date '+%Y-%m-%d')
REPORT="$BASE/smoke-report-$REPORT_TAG-$DATE_STAMP.md"
LIB_REV=""; UI_REV=""; GO_VERSION=""
TRASH_HOME="${XDG_DATA_HOME:-$HOME/.local/share}/Trash"
if [ "$OSNAME" = mac ]; then
  NOTES_REAL="$HOME/Library/Application Support/radui-notes"
else
  NOTES_REAL="${XDG_CONFIG_HOME:-$HOME/.config}/radui-notes ${XDG_DATA_HOME:-$HOME/.local/share}/radui-notes"
fi
NOTES_REAL_BEFORE=""

record() { # id title result notes logfile
  R_ID+=("$1"); R_TITLE+=("$2"); R_RES+=("$3"); R_NOTE+=("$4"); R_LOG+=("$5")
  local c=""
  case "$3" in PASS) c="$C_PASS" ;; FAIL) c="$C_FAIL" ;; esac
  if [ "$3" = FAIL ]; then
    echo "${C_FAILLINE}  -> $1: $3 ${4:+($4)}${C_OFF}"
  else
    echo "  -> $1: ${c}$3${c:+$C_OFF} ${4:+($4)}"
  fi
}
rec() { record "$1" "$(item_title "$1")" "$2" "$3" "${4:-$CUR_LOG}"; }

kill_tree() { # pid
  local c
  for c in $(pgrep -P "$1" 2>/dev/null); do kill_tree "$c"; done
  kill "$1" 2>/dev/null
}
stop_app() {
  if [ -n "$APP_PID" ]; then
    kill_tree "$APP_PID"
    sleep 1
    kill -9 "$APP_PID" 2>/dev/null
    wait "$APP_PID" 2>/dev/null
  fi
  APP_PID=""; APP_KEY=""
}
stop_bg() {
  local p
  for p in $BG_PIDS; do kill_tree "$p"; done
  BG_PIDS=""
}
restore_scale() {
  if [ -n "$SCALE_OUTPUT" ] && [ -n "$SCALE_ORIG" ]; then
    echo "Putting the display scale of $SCALE_OUTPUT back to $SCALE_ORIG ..."
    kscreen-doctor "output.$SCALE_OUTPUT.scale.$SCALE_ORIG" >/dev/null 2>&1
    SCALE_OUTPUT=""
  fi
}
remove_test_dirs() {
  local d
  for d in t t-fp "a b" notes notes2 home arch voiceover wl; do rm -rf "${BASE:?}/$d"; done
  rm -f "$BIN/dbus.test"
}
cleanup() {
  stop_app
  stop_bg
  restore_scale
  [ -n "$STEP_OUT" ] && rm -f "$STEP_OUT"
  rm -rf "${UI:?}/$HELPER_DIR" "${LIB:?}/$HELPER_DIR"
  [ "$OSNAME" = fedora ] && purge_trash_under "$BASE/" >/dev/null 2>&1
  remove_test_dirs
  rm -rf "$KIT"
}
on_int() {
  echo; echo "Interrupted. Writing a partial report."
  cleanup; write_report; exit 130
}

# ---------- command runners ----------
# runlog DIR cmd args...: output goes to screen, CUR_LOG (appended) and STEP_OUT (this command only).
runlog() {
  local d="$1"; shift
  printf '$ (cd %s && %s)\n' "$d" "$*" | tee -a "$CUR_LOG"
  ( cd "$d" && "$@" ) 2>&1 | tee -a "$CUR_LOG" | tee "$STEP_OUT" | show_out
  LAST_RC=${PIPESTATUS[0]}
  printf '[exit %s]\n' "$LAST_RC" | tee -a "$CUR_LOG"
}
# runlimit SECS DIR cmd args...: like runlog, but stops the command after SECS
# seconds (TIMED_OUT=1). macOS has no timeout(1), so this watches it itself.
# The output is shown when the command ends.
runlimit() {
  local secs="$1" d="$2" p i=0; shift 2
  printf '$ (cd %s && %s)   [limit %ss]\n' "$d" "$*" "$secs" | tee -a "$CUR_LOG"
  TIMED_OUT=0
  ( cd "$d" && exec "$@" ) >"$STEP_OUT" 2>&1 </dev/null &
  p=$!
  while kill -0 "$p" 2>/dev/null; do
    sleep 1; i=$((i+1))
    if [ "$i" -ge "$secs" ]; then kill_tree "$p"; sleep 1; kill -9 "$p" 2>/dev/null; TIMED_OUT=1; break; fi
  done
  wait "$p" 2>/dev/null; LAST_RC=$?
  tee -a "$CUR_LOG" < "$STEP_OUT" | show_out
  [ "$TIMED_OUT" = 1 ] && echo "[stopped after $secs s: no answer in time]" | tee -a "$CUR_LOG" | tee -a "$STEP_OUT"
  printf '[exit %s]\n' "$LAST_RC" | tee -a "$CUR_LOG"
}
# result_line: the "RESULT ..." line of the last helper run, without "RESULT ".
result_line() { grep '^RESULT ' "$STEP_OUT" | tail -n 1 | sed 's/^RESULT //'; }
has() { grep -q -- "$1" "$STEP_OUT"; }

# helper SECS ARGS...: runs qa2sys; sets HRES (PASS/FAIL/NOTRUN) and HNOTE.
helper() {
  local secs="$1"; shift
  runlimit "$secs" "$BASE" "$BIN/qa2sys" "$@"
  local r; r=$(result_line)
  HRES=${r%% *}; HNOTE="$1: ${r#* }"
  [ -z "$r" ] && { HRES=FAIL; HNOTE="$1: no RESULT line (exit $LAST_RC)"; }
  [ "$TIMED_OUT" = 1 ] && { HRES=FAIL; HNOTE="$1: hung, stopped after $secs s"; }
  grep -qE 'panic|fatal error|SIGSEGV' "$STEP_OUT" && { HRES=FAIL; HNOTE="$HNOTE; crash text in the output"; }
}
# fold_res: folds HRES/HNOTE into the item's res and notes.
fold_res() {
  case "$HRES" in
    PASS) ;;
    NOTRUN) [ "$res" = PASS ] && res=SKIP ;;
    *) res=FAIL ;;
  esac
  notes="${notes:+$notes; }$HNOTE"
}
bad() { res=FAIL; notes="${notes:+$notes; }$*"; }
note() { notes="${notes:+$notes; }$*"; }

begin_item() { # id
  echo
  echo "[$1] $(item_title "$1")   ($(item_kind "$1"))"
  echo "----------------------------------------------------------------------"
  CUR_LOG="$LOGDIR/$1.log"
  : > "$CUR_LOG"
}

# ---------- setup ----------
setup() {
  # Everything Go writes goes into the work folder too.
  export GOPRIVATE=git.radon.win
  export GOTOOLCHAIN="${RADTEST_GOTOOLCHAIN:-go1.26.12}"
  export CGO_ENABLED=0
  export GOPATH="$BASE/go"
  export GOMODCACHE="$BASE/go/pkg/mod"
  export GOCACHE="$BASE/go/cache"
  export GOTMPDIR="$BASE/tmp"
  export GOFLAGS=-modcacherw
  unset GOARCH GOOS GODEBUG

  if [ "$OSNAME" = mac ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" != 1 ]; then
    echo "This Mac is not Apple silicon. Intel Macs are not supported or tested in 2.0, so this list does not run here."
    exit 2
  fi
  if [ "$OSNAME" = fedora ]; then
    echo "Linux: ${DISTRO_PRETTY:-unknown} (detected as $DISTRO), arch $ARCH, session $SESSION_TYPE, compositor $COMPOSITOR"
    [ "$DISTRO" = other ] && echo "Note: this is not Fedora or Raspberry Pi OS; running the Fedora list anyway."
    if [ "$DISTRO" = rpios ] && [ "$ARCH" != aarch64 ] && [ "$ARCH" != arm64 ]; then
      echo "Note: the Raspberry Pi list is for a 64-bit (arm64) Pi OS; this reports $ARCH."
    fi
    if [ "${XDG_SESSION_TYPE:-}" = x11 ]; then
      if [ "$DISTRO" = rpios ]; then
        echo "This list is for the Wayland session, and this is an X11 session."
        echo "Switch to Wayland: run  sudo raspi-config  then Advanced Options > Wayland > labwc, reboot, log in and run this script again."
      else
        echo "This list is for the Plasma Wayland session, and this is an X11 session."
        echo "Log out, pick 'Plasma (Wayland)' on the login screen, log in and run this script again."
      fi
      exit 2
    fi
    if [ "$DISTRO" = rpios ]; then
      case " $COMPOSITOR " in
        *" labwc "*|*" wayfire "*) ;;
        *) echo "Note: neither labwc nor wayfire is running (compositor: $COMPOSITOR); the report will say so." ;;
      esac
    fi
    # Never fall back to X11 (XWayland) by accident.
    [ -n "${WAYLAND_DISPLAY:-}" ] && export RADUI_BACKEND=wayland
  fi

  if [ "$AUTO_ONLY" = 0 ] && ! ( : </dev/tty ) 2>/dev/null; then
    if [ "$MANUAL_ONLY" = 1 ]; then echo "--manual-only needs a terminal to ask you questions, and none is available."; exit 2; fi
    echo "No terminal available for questions; switching to --auto-only."
    AUTO_ONLY=1
  fi

  if ! command -v go >/dev/null 2>&1; then
    echo "ERROR: 'go' is not installed (or not on PATH)."
    if [ "$OSNAME" = mac ]; then echo "Install it with:  brew install go   then open a new Terminal and re-run."
    elif [ "$DISTRO" = rpios ]; then pi_install_help
    else echo "Install it with:  sudo dnf install -y golang git gcc wl-clipboard orca libsecret glib2 kscreen python3 kwrite sway weston python3-pyatspi"; fi
    exit 1
  fi
  if [ "$DISTRO" = rpios ]; then
    local gv
    gv=$(go env GOVERSION 2>/dev/null | sed 's/^go//' | cut -d. -f1,2)
    case "$gv" in
      1.[0-9]|1.1[0-9]|1.2[0-3]|"")
        echo "ERROR: this Go is $gv; the kit needs Go 1.24 or newer (Pi OS's apt golang is older on some images)."
        pi_go_tarball_help; exit 1 ;;
    esac
    pi_missing_tools
  fi
  if ! command -v git >/dev/null 2>&1; then
    echo "ERROR: 'git' is not installed."
    [ "$DISTRO" = rpios ] && echo "Install it with:  sudo apt install -y git"
    exit 1
  fi

  # Copy the kit (this script's ../: the item texts and the helpers) before
  # the checkouts move: this script may live in $LIB itself.
  local here
  here=$(cd "$(dirname "$0")/.." 2>/dev/null && pwd)
  if [ -z "$here" ] || [ ! -f "$here/v2.0.0-smoke-tests.md" ] || [ ! -d "$here/helpers/qa2sys" ]; then
    echo "ERROR: cannot find v2.0.0-smoke-tests.md and helpers/ next to this script's folder ($here)."
    echo "Run the script from its place in a radlib-go checkout: bash radlib-go/testing/runners/run-smoke-2.0.sh"
    exit 1
  fi
  mkdir -p "$LOGDIR" "$BIN" "$BASE/tmp" || { echo "Cannot create $LOGDIR"; exit 1; }
  rm -rf "$KIT"; mkdir -p "$KIT"
  cp "$here/v2.0.0-smoke-tests.md" "$KIT/" && cp -R "$here/helpers" "$KIT/helpers" || { echo "ERROR: cannot copy the kit to $KIT"; exit 1; }
  STEP_OUT=$(mktemp "$BASE/tmp/step.XXXXXX")
  : > "$STAMP"
  NOTES_REAL_BEFORE=$(notes_real_state)

  echo "== v2.0.0 smoke test ($OSNAME) =="
  echo "Work dir: $BASE"
  echo "Toolchain: GOTOOLCHAIN=$GOTOOLCHAIN (Go may download it on first use; this can take a minute)"
  GO_VERSION=$(go version 2>&1) || { echo "ERROR: 'go version' failed:"; echo "$GO_VERSION"; exit 1; }
  echo "$GO_VERSION"

  sync_repo radlib-go "$RADLIB_COMMIT" || exit 1
  sync_repo radui-go "$RADUI_COMMIT" || exit 1
  LIB_REV=$(git -C "$LIB" rev-parse --short=8 HEAD)
  UI_REV=$(git -C "$UI" rev-parse --short=8 HEAD)
  GO_VERSION=$(go version 2>&1)
}

# Raspberry Pi OS: the exact install commands.
PI_APT_LINE="sudo apt update && sudo apt install -y golang git gcc wl-clipboard orca python3-pyatspi libsecret-tools libglib2.0-bin mousepad sway weston"
pi_go_tarball_help() {
  echo "Install Go from the Go website instead (arm64), in this order:"
  echo "  cd ~/Downloads/radtest-2.0 && curl -fLO https://go.dev/dl/go1.26.12.linux-arm64.tar.gz"
  echo "  sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.12.linux-arm64.tar.gz && rm go1.26.12.linux-arm64.tar.gz"
  echo "  export PATH=/usr/local/go/bin:\$PATH"
  echo "  go version"
  echo "Then re-run this script in the same terminal. (Add the export line to ~/.profile to keep it; the kit does not touch that file.)"
}
pi_install_help() {
  echo "Install the tools with this line, then re-run:"
  echo "  $PI_APT_LINE"
  echo "If 'go version' then says older than 1.24, use the Go website tarball instead:"
  pi_go_tarball_help
}
pi_missing_tools() { # prints the apt line when a tool the items use is missing (nothing stops)
  local t miss=""
  for t in git gcc wl-paste mousepad gio; do command -v "$t" >/dev/null 2>&1 || miss="$miss $t"; done
  if [ -n "$miss" ]; then
    echo "Missing tools:$miss. Install them with:"
    echo "  $PI_APT_LINE"
    echo "(items that need a missing tool say so and skip)"
  fi
}

sync_repo() { # name commit
  local name="$1" commit="$2" url dir="$BASE/$1"
  if [ -n "${RADTEST_SRC:-}" ]; then url="$RADTEST_SRC/$name"; else url="https://git.radon.win/radon/$name.git"; fi
  if [ -d "$dir/.git" ]; then
    echo "Updating $name ..."
    git -C "$dir" fetch -q origin || { echo "ERROR: git fetch failed for $name"; return 1; }
  else
    echo "Cloning $name ..."
    git clone -q "$url" "$dir" || { echo "ERROR: git clone failed for $name (if it asks for a login, use your usual git credentials)"; return 1; }
  fi
  rm -rf "${dir:?}/$HELPER_DIR"
  git -C "$dir" checkout -q --detach "$commit" || { echo "ERROR: cannot check out $commit in $name (local changes?)"; return 1; }
  local full; full=$(git -C "$dir" rev-parse HEAD)
  case "$full" in
    "$commit"*) echo "  $name at $(git -C "$dir" rev-parse --short=8 HEAD) (expected $commit)" ;;
    *) echo "ERROR: $name is at $full, expected $commit"; return 1 ;;
  esac
}

# ---------- programs ----------
# The helpers' source is copied into the checkout under test (so they build
# against exactly that code), built into $BIN, and deleted again at once.
BUILT=""
need_bin() { # name -> 0 when $BIN/name is built (once per run)
  local name="$1" rc
  case " $BUILT " in *" $name "*) return 0 ;; esac
  CUR_LOG="${CUR_LOG:-$LOGDIR/build.log}"
  echo "Building $name ..."
  case "$name" in
    widgets) ( cd "$UI" && go build -o "$BIN/widgets" ./examples/widgets ) ;;
    notes) ( cd "$UI" && go build -o "$BIN/notes" ./apps/notes ) ;;
    qa2ui) rm -rf "${UI:?}/$HELPER_DIR"; mkdir -p "$UI/$HELPER_DIR/qa2ui" && cp "$KIT/helpers/qa2ui/"*.go "$UI/$HELPER_DIR/qa2ui/" &&
           ( cd "$UI" && go build -o "$BIN/qa2ui" "./$HELPER_DIR/qa2ui" ); rc=$?
           rm -rf "${UI:?}/$HELPER_DIR"; (exit $rc) ;;
    qa2sys) rm -rf "${LIB:?}/$HELPER_DIR"; mkdir -p "$LIB/$HELPER_DIR/qa2sys" && cp "$KIT/helpers/qa2sys/"*.go "$LIB/$HELPER_DIR/qa2sys/" &&
            ( cd "$LIB" && go build -o "$BIN/qa2sys" "./$HELPER_DIR/qa2sys" ); rc=$?
            rm -rf "${LIB:?}/$HELPER_DIR"; (exit $rc) ;;
  esac >>"$CUR_LOG" 2>&1
  rc=$?
  if [ "$rc" != 0 ]; then echo "ERROR: building $name failed (see $CUR_LOG)"; tail -n 20 "$CUR_LOG"; return 1; fi
  BUILT="$BUILT $name"
}

# Notes keeps its settings in the user's config folder; the tests point
# that into the work folder, so your real Notes settings are never touched.
notes_env() {
  if [ "$OSNAME" = mac ]; then
    echo "HOME=$BASE/home"
  else
    echo "XDG_CONFIG_HOME=$BASE/home/config XDG_DATA_HOME=$BASE/home/data XDG_STATE_HOME=$BASE/home/state XDG_CACHE_HOME=$BASE/home/cache"
  fi
}
notes_real_state() { # a line per real Notes folder: exists or missing, and files newer than the stamp
  local d
  for d in $NOTES_REAL; do
    [ "$OSNAME" = mac ] && d="$NOTES_REAL"
    if [ -e "$d" ]; then echo "exists $d"; else echo "missing $d"; fi
    [ "$OSNAME" = mac ] && break
  done
}
notes_real_changed() {
  local d
  [ "$(notes_real_state)" = "$NOTES_REAL_BEFORE" ] || { echo "created"; return; }
  if [ "$OSNAME" = mac ]; then
    [ -e "$NOTES_REAL" ] && find "$NOTES_REAL" -newer "$STAMP" 2>/dev/null | head -n 3
  else
    for d in $NOTES_REAL; do [ -e "$d" ] && find "$d" -newer "$STAMP" 2>/dev/null | head -n 3; done
  fi
}

# launch KEY [env...]: starts an app in the background. Sets APP_PID/APP_KEY/APP_LOG.
launch() {
  local key="$1" bin args="" exe; shift
  case "$key" in
    qa2ui)   bin=qa2ui ;;
    widgets) bin=widgets ;;
    notes)   bin=notes; args="-dir $BASE/notes" ;;
    arch)    bin=arch; args="-dir $BASE/notes2" ;;
  esac
  if [ "$bin" = arch ]; then
    exe=$(ls "$BASE"/arch/*/notes 2>/dev/null | head -n 1)
  else
    need_bin "$bin" || return 1
    exe="$BIN/$bin"
  fi
  APP_LOG="$LOGDIR/app-$key.log"
  : > "$APP_LOG"
  APP_MARK=0
  echo "Starting: $* $bin $args"
  # shellcheck disable=SC2086
  ( cd "$BASE" && exec env "$@" "$exe" $args ) </dev/null >"$APP_LOG" 2>&1 &
  APP_PID=$!
  APP_KEY="$key"
  sleep 3
  if ! kill -0 "$APP_PID" 2>/dev/null; then
    echo "WARNING: the app exited right away. Log tail:"; tail -n 15 "$APP_LOG"
    APP_PID=""
  fi
}
ensure_app() { # key [env...]
  if [ "$APP_KEY" != "$1" ] || [ -z "$APP_PID" ] || ! kill -0 "$APP_PID" 2>/dev/null; then stop_app; launch "$@"; fi
}
app_mark() { APP_MARK=$(wc -l < "$APP_LOG" | tr -d ' '); }
app_new() { tail -n +"$((APP_MARK+1))" "$APP_LOG" 2>/dev/null; }

ask_result() { # sets ANS_RES ANS_NOTE
  local a
  while :; do
    printf 'Did every step match its "You should see"? [y]es / [n]o / [s]kip: '
    read -r a </dev/tty
    case "$a" in
      y|Y|yes|YES|Yes|p|P) ANS_RES=PASS; break ;;
      n|N|no|NO|No|f|F) ANS_RES=FAIL; break ;;
      s|S|skip|SKIP|Skip) ANS_RES=SKIP; break ;;
    esac
  done
  ANS_NOTE=""
  if [ "$ANS_RES" = FAIL ]; then
    printf 'What did you see instead? '
    read -r ANS_NOTE </dev/tty
  else
    printf 'Anything to add? (Return for nothing): '
    read -r ANS_NOTE </dev/tty
  fi
}
ask_report() { # report-only items: sets ANS_RES=REPORTED (or SKIP) and ANS_NOTE
  printf 'Write what you heard (or s and Return to skip): '
  read -r ANS_NOTE </dev/tty
  ANS_RES=REPORTED
  case "$ANS_NOTE" in s|S|skip) ANS_RES=SKIP; ANS_NOTE="" ;; esac
}
ask_yesno() { # question -> 0 for yes
  local a
  while :; do
    printf '%s [y/n]: ' "$1"
    read -r a </dev/tty
    case "$a" in y|Y|yes|YES|Yes) return 0 ;; n|N|no|NO|No) return 1 ;; esac
  done
}
pause() { printf '%s' "$1"; read -r _x </dev/tty; }

# item_text ID: the instructions for an item, read from v2.0.0-smoke-tests.md
# ("- **ID.**" up to the next item or heading, without the 2-space indent).
item_text() {
  awk -v id="$1" '
    p && (/^- \*\*/ || /^#/) { exit }
    p { sub(/^  /, ""); if ($0 ~ /^[ \t]*$/) { blank = blank "\n"; next } printf "%s%s\n", blank, $0; blank = "" }
    $0 == "- **" id ".**" { p = 1 }
  ' "$KIT_MD"
}
show_item_text() { # id
  item_text "$1" | show_instr
  echo "----------------------------------------------------------------------"
}
manual_head() { begin_item "$1"; show_item_text "$1"; }

# combine the person's answer with the automatic checks of a manual item.
fold_answer() {
  case "$ANS_RES" in
    FAIL) res=FAIL ;;
    SKIP) [ "$res" = PASS ] && res=SKIP ;;
  esac
  notes="you: $ANS_RES${ANS_NOTE:+ ($ANS_NOTE)}${notes:+; auto: $notes}"
}

# ---------- Trash helpers ----------
urldecode() { local s="${1//\%/\\x}"; printf '%b' "$s"; }
# trash_entries DIR PREFIX: "name<TAB>original path" for every item in the
# freedesktop Trash DIR whose original path starts with PREFIX.
trash_entries() {
  local tdir="$1" prefix="$2" f p name
  [ -d "$tdir/info" ] || return 0
  for f in "$tdir"/info/*.trashinfo; do
    [ -f "$f" ] || continue
    p=$(grep -m1 '^Path=' "$f" | sed 's/^Path=//')
    p=$(urldecode "$p")
    case "$p" in /*) ;; *) p="$(dirname "$tdir")/$p" ;; esac
    case "$p" in
      "$prefix"*) name=$(basename "$f" .trashinfo); printf '%s\t%s\n' "$name" "$p" ;;
    esac
  done
}
trash_remove() { # TRASHDIR NAME: removes one item from the Trash for good
  rm -rf "${1:?}/files/${2:?}" "$1/info/$2.trashinfo"
}
purge_trash_under() { # PREFIX: removes every home-Trash item that came from under PREFIX
  local line name
  trash_entries "$TRASH_HOME" "$1" | while IFS= read -r line; do
    name=${line%%"$TAB"*}
    echo "removing from the Trash: ${line#*"$TAB"}"
    trash_remove "$TRASH_HOME" "$name"
  done
}
mac_trash_readable() { ls "$HOME/.Trash" >/dev/null 2>&1; }
mac_trash_radtest() { local f; for f in "$HOME"/.Trash/radtest*; do [ -e "$f" ] || [ -L "$f" ] && basename "$f"; done; }

# ======================================================================
# Automatic items
# ======================================================================

short_tests() { # id
  local id="$1" bad notes="" res=PASS repo f1="" f2=""
  begin_item "$id"
  [ "$OSNAME" = fedora ] && f1=$(mount | grep -i fuse | sort)
  for repo in radlib-go radui-go; do
    runlog "$BASE/$repo" go test -short -count=1 ./...
    bad=$(grep -cE 'FAIL|panic' "$STEP_OUT")
    if [ "$LAST_RC" -ne 0 ] || [ "$bad" -ne 0 ]; then
      res=FAIL; notes="$notes $repo: exit $LAST_RC, $bad FAIL/panic line(s)."
    fi
  done
  if [ "$OSNAME" = fedora ]; then
    f2=$(mount | grep -i fuse | sort)
    if [ "$f1" != "$f2" ]; then res=FAIL; notes="$notes fuse mounts changed: $(diff <(echo "$f1") <(echo "$f2") | grep '^>' | tr '\n' ' ')"; fi
  fi
  [ "$res" = PASS ] && notes="no FAIL/panic lines in either repo${f1:+; fuse mounts unchanged}"
  rec "$id" "$res" "$notes"
}

item_M2() {
  local id=M2 res=PASS notes="" t
  begin_item "$id"
  runlog "$LIB" go test -count=1 -timeout 5m -v ./sys/pty
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
  for t in TestOpen TestCloseUnblocksRead TestStart TestStartNoCtty TestStartAttrs TestForegroundPgrp; do
    grep -q "^--- PASS: $t " "$STEP_OUT" || bad "$t did not PASS"
  done
  grep -q -- '--- SKIP' "$STEP_OUT" && bad "SKIP lines: $(grep -- '--- SKIP' "$STEP_OUT" | tr '\n' ' ')"
  grep -q 'panic: test timed out' "$STEP_OUT" && bad "a test hung (5 minute limit)"
  [ "$res" = PASS ] && notes="all six tests PASS, no SKIP"
  rec "$id" "$res" "$notes"
}

keyring_leftovers() { # adds to res/notes
  helper 120 keyring-leftovers
  case "$HRES" in
    PASS) note "no test items left in the keyring" ;;
    NOTRUN) note "could not list the keyring to look for leftovers (${HNOTE#*: })" ;;
    *) bad "$HNOTE" ;;
  esac
}

item_keyring() { # M6 F8
  local id="$1" res=PASS notes=""
  begin_item "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  if [ "$OSNAME" = mac ]; then
    say "If the Mac asks whether qa2sys may use the login keychain, click Always Allow (or Allow) and type your Mac password if it asks."
  else
    [ "$DISTRO" = rpios ] && say "Raspberry Pi OS has no Secret Service by default: \"not available\" (a SKIP) is a normal answer here; a keyring service such as gnome-keyring would make it run."
    [ "$DISTRO" != rpios ] && say "If a window titled \"KDE Wallet Service\" asks for your wallet password while this runs, type it and click Open (KDE may ask once; that is normal)."
    if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then
      rec "$id" FAIL "DBUS_SESSION_BUS_ADDRESS is not set; run the script from a terminal inside the Plasma session"; return
    fi
  fi
  helper 180 keyring; fold_res
  if [ "$OSNAME" = mac ]; then
    if security find-generic-password -s radlib-qa2sys >/dev/null 2>&1; then
      bad "security find-generic-password still finds radlib-qa2sys"
      security delete-generic-password -s radlib-qa2sys >/dev/null 2>&1
    else
      note "security finds no radlib-qa2sys item"
    fi
  fi
  keyring_leftovers
  rec "$id" "$res" "$notes"
}

item_M6B() {
  local id=M6B res=PASS notes=""
  begin_item "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  runlog "$LIB" env KEYRING_TEST_KEYCHAIN=1 go test -count=1 -timeout 10m -v -run TestKeychain ./sys/keyring
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
  grep -q '^--- PASS: TestKeychain' "$STEP_OUT" || bad "TestKeychain did not PASS"
  keyring_leftovers
  rec "$id" "$res" "$notes"
}

item_F8B() {
  local id=F8B res=PASS notes=""
  begin_item "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then rec "$id" FAIL "DBUS_SESSION_BUS_ADDRESS is not set"; return; fi
  runlog "$LIB" env KEYRING_TEST_BUS="$DBUS_SESSION_BUS_ADDRESS" go test -count=1 -timeout 10m -v -run 'TestLive$' ./sys/keyring
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
  grep -q '^--- PASS: TestLive ' "$STEP_OUT" || bad "TestLive did not PASS"
  keyring_leftovers
  rec "$id" "$res" "$notes"
}

item_cocoa_e2e() { # MC1 MC2
  local id="$1" res=PASS notes="" pat t tests
  begin_item "$id"
  if [ "$id" = MC1 ]; then pat='TestCocoa(Password|IME)E2E'; tests="TestCocoaPasswordE2E TestCocoaIMEE2E"
  else pat='TestCocoaMenuE2E'; tests="TestCocoaMenuE2E"; fi
  echo "Small windows open and close by themselves. Please do not click or type until this item prints PASS or FAIL."
  runlog "$UI" env RADUI_E2E=1 go test -count=1 -timeout 10m -v -run "$pat" ./window
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
  for t in $tests; do grep -q "^--- PASS: $t " "$STEP_OUT" || bad "$t did not PASS"; done
  [ "$res" = PASS ] && notes="$tests PASS"
  rec "$id" "$res" "$notes"
}

# F2: the freedesktop Trash, checked through the files Dolphin reads.
item_F2() {
  local id=F2 res=PASS notes="" T="$BASE/t" n e name hi="" second="" line gl
  begin_item "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  rm -rf "$T"; mkdir -p "$T/radtest-folder"
  printf 'hi\n' > "$T/radtest-file.txt"; printf 'hi\n' > "$T/radtest-folder/in.txt"
  ln -s radtest-file.txt "$T/radtest-link"; printf 'hi\n' > "$T/radtest-café 1.txt"
  runlimit 120 "$BASE" "$BIN/qa2sys" trash "$T/radtest-file.txt" "$T/radtest-folder" "$T/radtest-link" "$T/radtest-café 1.txt"
  n=$(grep -c '^trashed:' "$STEP_OUT"); [ "$n" = 4 ] || bad "$n of 4 trashed: lines"
  for e in radtest-file.txt radtest-folder radtest-link "radtest-café 1.txt"; do
    { [ -e "$T/$e" ] || [ -L "$T/$e" ]; } && bad "$e is still in t/"
  done
  printf 'second\n' > "$T/radtest-file.txt"
  runlimit 60 "$BASE" "$BIN/qa2sys" trash "$T/radtest-file.txt"
  has '^trashed:' || bad "the second radtest-file.txt was not trashed"
  runlimit 60 "$BASE" "$BIN/qa2sys" trash "$T/radtest-missing"
  has '^ERROR:.*no such file' || bad "trashing a missing file did not say ERROR ... no such file"
  trash_entries "$TRASH_HOME" "$T/" > "$BASE/tmp/f2-entries"
  echo "Trash entries from t/:" | tee -a "$CUR_LOG"; tee -a "$CUR_LOG" < "$BASE/tmp/f2-entries"
  n=$(wc -l < "$BASE/tmp/f2-entries" | tr -d ' ')
  [ "$n" = 5 ] || bad "$n Trash entries came from t/, want 5"
  while IFS= read -r line; do
    name=${line%%"$TAB"*}
    grep -q '^DeletionDate=' "$TRASH_HOME/info/$name.trashinfo" || bad "$name.trashinfo has no DeletionDate"
    case "${line#*"$TAB"}" in
      "$T/radtest-file.txt")
        case "$(cat "$TRASH_HOME/files/$name" 2>/dev/null)" in hi) hi=$name ;; second) second=$name ;; *) bad "files/$name has the wrong text" ;; esac ;;
      "$T/radtest-folder") [ -f "$TRASH_HOME/files/$name/in.txt" ] || bad "in.txt is not inside the trashed folder"; F2_FOLDER=$name ;;
      "$T/radtest-link") [ -L "$TRASH_HOME/files/$name" ] || bad "the trashed link is not a link"; F2_LINK=$name ;;
      "$T/radtest-café 1.txt") F2_CAFE=$name ;;
      *) bad "unexpected original path ${line#*"$TAB"}" ;;
    esac
  done < "$BASE/tmp/f2-entries"
  rm -f "$BASE/tmp/f2-entries"
  { [ -n "$hi" ] && [ -n "$second" ] && [ "$hi" != "$second" ]; } || bad "the two radtest-file.txt are not two separate Trash items"
  [ -n "${F2_CAFE:-}" ] || bad "radtest-café 1.txt is not in the Trash with its decoded name"
  # Independent readers of the same Trash: KDE's own (what Dolphin uses) and GLib's.
  local kc="" k
  for k in kioclient kioclient6 kioclient5; do command -v "$k" >/dev/null 2>&1 && { kc=$k; break; }; done
  if [ -n "$kc" ]; then
    gl=$("$kc" ls trash:/ 2>>"$CUR_LOG")
    printf '%s ls trash:/ :\n%s\n' "$kc" "$gl" >> "$CUR_LOG"
    n=$(printf '%s\n' "$gl" | grep -c 'radtest-')
    [ "$n" = 5 ] && note "KDE ($kc ls trash:/) lists the 5 items" || bad "$kc ls trash:/ shows $n radtest items, want 5"
  else
    note "kioclient missing, no KDE cross-check"
  fi
  if command -v gio >/dev/null 2>&1 && gl=$(gio trash --list 2>>"$CUR_LOG"); then
    gl=$(printf '%s\n' "$gl" | grep -F "$TAB$T/")
    printf 'gio trash --list (from t/):\n%s\n' "$gl" >> "$CUR_LOG"
    n=$(printf '%s' "$gl" | grep -c .)
    [ "$n" = 5 ] && note "gio lists the same 5 items" || bad "gio trash --list shows $n items from t/, want 5"
  else
    note "gio cannot list the Trash here (no gio or no gvfs), no GLib cross-check"
  fi
  # Restore the way a file manager does, and check what comes back.
  if [ -n "$hi" ]; then mv "$TRASH_HOME/files/$hi" "$T/radtest-file.txt" && rm -f "$TRASH_HOME/info/$hi.trashinfo"
    [ "$(cat "$T/radtest-file.txt" 2>/dev/null)" = hi ] || bad "restored radtest-file.txt has the wrong text"; fi
  if [ -n "${F2_FOLDER:-}" ]; then mv "$TRASH_HOME/files/$F2_FOLDER" "$T/radtest-folder" && rm -f "$TRASH_HOME/info/$F2_FOLDER.trashinfo"
    [ -f "$T/radtest-folder/in.txt" ] || bad "restored folder lacks in.txt"; fi
  if [ -n "${F2_LINK:-}" ]; then mv "$TRASH_HOME/files/$F2_LINK" "$T/radtest-link" && rm -f "$TRASH_HOME/info/$F2_LINK.trashinfo"
    { [ -L "$T/radtest-link" ] && [ "$(readlink "$T/radtest-link")" = radtest-file.txt ]; } || bad "restored link is not a link to radtest-file.txt"; fi
  if [ -n "$second" ]; then rm -f "$T/radtest-file.txt"; mv "$TRASH_HOME/files/$second" "$T/radtest-file.txt" && rm -f "$TRASH_HOME/info/$second.trashinfo"
    [ "$(cat "$T/radtest-file.txt" 2>/dev/null)" = second ] || bad "restored second radtest-file.txt has the wrong text"; fi
  purge_trash_under "$T/" | tee -a "$CUR_LOG"
  [ -z "$(trash_entries "$TRASH_HOME" "$T/")" ] || bad "test items are still in the Trash"
  rm -rf "$T"; F2_FOLDER=""; F2_LINK=""; F2_CAFE=""
  [ "$res" = PASS ] && notes="4+1 items trashed with right paths, link kept, folder whole, two radtest-file.txt kept apart, restored and cleaned; $notes"
  rec "$id" "$res" "$notes"
}

item_F4() {
  local id=F4 res=PASS notes="" app T="$BASE/t-fp" e
  begin_item "$id"
  if ! command -v flatpak >/dev/null 2>&1; then rec "$id" SKIP "flatpak is not installed"; return; fi
  app=$(flatpak list --app --columns=application 2>/dev/null | grep -v '^Application' | head -n 1)
  if [ -z "$app" ]; then rec "$id" SKIP "no Flatpak app installed"; return; fi
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  rm -rf "$T"; mkdir -p "$T"; printf 'hi\n' > "$T/fp.txt"; ln -s fp.txt "$T/fp-link"
  echo "Using the Flatpak app $app" | tee -a "$CUR_LOG"
  runlimit 120 "$BASE" flatpak run --filesystem=home --command="$BIN/qa2sys" "$app" trash "$T/fp.txt" "$T/fp-link"
  [ "$TIMED_OUT" = 1 ] && bad "flatpak run hung"
  has "^trashed: $T/fp.txt" || bad "fp.txt was not trashed: $(grep "fp.txt" "$STEP_OUT" | head -n 1)"
  has "^NO TRASH.*fp-link" || bad "the link was not refused with NO TRASH"
  [ -e "$T/fp.txt" ] && bad "fp.txt is still in place"
  [ -L "$T/fp-link" ] || bad "the link was not left in place"
  e=$(trash_entries "$TRASH_HOME" "$T/")
  echo "$e" >> "$CUR_LOG"
  printf '%s' "$e" | grep -q "$TAB$T/fp.txt\$" || bad "fp.txt is not in the Trash with its original path"
  purge_trash_under "$T/" | tee -a "$CUR_LOG"
  rm -rf "$T"
  [ "$res" = PASS ] && notes="through the portal from $app: file trashed with its path, link refused; cleaned"
  rec "$id" "$res" "$notes"
}

# FX1: radui's X11 backend, run against XWayland (the X server of the Wayland session).
item_FX1() {
  local id=FX1 res=PASS notes="" skipped=""
  begin_item "$id"
  if [ "$OSNAME" != fedora ]; then rec "$id" SKIP "Fedora only"; return; fi
  if [ -z "${DISPLAY:-}" ]; then
    rec "$id" FAIL "DISPLAY is not set: XWayland is not running here. Run this from a terminal inside the Plasma Wayland session (not over ssh or from a text console)."; return
  fi
  echo "DISPLAY=$DISPLAY WAYLAND_DISPLAY=${WAYLAND_DISPLAY:-unset} XDG_SESSION_TYPE=${XDG_SESSION_TYPE:-unset}" | tee -a "$CUR_LOG"
  echo "Small windows open and close by themselves. Please do not click or type until this item prints PASS or FAIL."
  runlog "$UI" env RADUI_E2E=1 RADUI_BACKEND=x11 go test -count=1 -timeout 15m -v -run 'TestX11(E2E|PopupE2E|PopupDismissE2E|ScrollE2E|CursorE2E|ClipboardE2E)$' ./window
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
  grep -q '^--- PASS: TestX11E2E ' "$STEP_OUT" || bad "TestX11E2E did not PASS (a SKIP or a cannot-connect error counts as a FAIL)"
  grep -qE '^(--- FAIL|FAIL|panic)' "$STEP_OUT" && bad "FAIL or panic lines"
  skipped=$(grep -o '^--- SKIP: [A-Za-z0-9_]*' "$STEP_OUT" | cut -d' ' -f3 | tr '\n' ' ')
  [ -n "$skipped" ] && note "skipped: $skipped"
  [ "$res" = PASS ] && notes="X11 window tests PASS under XWayland${notes:+; $notes}"
  rec "$id" "$res" "$notes"
}

item_FC5() {
  local id=FC5 res=PASS notes=""
  begin_item "$id"
  if [ ! -e /lib/ld-linux.so.2 ]; then rec "$id" SKIP "no 32-bit loader: sudo dnf install -y glibc.i686, then --only FC5"; return; fi
  if [ "$ARCH" != x86_64 ]; then rec "$id" SKIP "the 32-bit x86 loader is for x86_64 machines (this is $ARCH)"; return; fi
  runlog "$LIB" env GOARCH=386 go test -short -count=1 -v ./sys/ffi/...
  grep -q '^--- PASS: TestDynlink386' "$STEP_OUT" || bad "TestDynlink386 did not PASS"
  grep -qE '^(FAIL|panic)' "$STEP_OUT" && bad "FAIL or panic lines"
  runlog "$LIB" env RADLIB_386_LOADER=/nonexistent GOARCH=386 go test -count=1 -v -run TestDynlink386 ./sys/ffi/dynlink/internal/run386
  grep -q -- '--- SKIP: TestDynlink386' "$STEP_OUT" || bad "with a missing loader TestDynlink386 did not SKIP"
  grep -qi 'install\|glibc' "$STEP_OUT" || bad "the SKIP gives no install hint"
  [ "$res" = PASS ] && notes="TestDynlink386 PASS; SKIP with a hint without the loader"
  rec "$id" "$res" "$notes"
}

# ---------- platform items (MP, FP): tests CI has no runner for ----------
# CI runs linux/amd64 only (go test -race, 386 short tests, Xvfb X11 e2e,
# Mesa ffi). These items run what only a real Mac, a Wayland desktop or an
# arm machine can: the RADUI_E2E window tests, the race detector on code
# CI never compiles, the real system fonts and the real AT-SPI registry.

# expect_pass NAMES...: each named test PASSes in the last go test run; a
# SKIP of any test, a FAIL, a panic or a non-zero exit is a FAIL.
expect_pass() {
  local t s
  for t in "$@"; do grep -qE "^ *--- PASS: $t " "$STEP_OUT" || bad "$t did not PASS"; done
  s=$(grep -oE -- '--- SKIP: [A-Za-z0-9_/.=-]+' "$STEP_OUT" | cut -d' ' -f3 | tr '\n' ' ')
  [ -n "$s" ] && bad "SKIP counts as FAIL here: $s"
  grep -qE '^(--- FAIL|FAIL|panic)' "$STEP_OUT" && bad "FAIL or panic lines"
  [ "$LAST_RC" -ne 0 ] && bad "go test exit $LAST_RC"
}

# plat_pkgs DIR: the packages in DIR whose files on this machine differ
# from linux/amd64's (what CI tests), one import path per line.
plat_pkgs() {
  local f='{{.ImportPath}} {{join .GoFiles ","}} {{join .TestGoFiles ","}} {{join .XTestGoFiles ","}} {{join .SFiles ","}}'
  ( cd "$1" && go list -e -f "$f" ./... | sort > "$BASE/tmp/pl-here" &&
    GOOS=linux GOARCH=amd64 go list -e -f "$f" ./... | sort > "$BASE/tmp/pl-ci" ) 2>>"$CUR_LOG"
  comm -23 "$BASE/tmp/pl-here" "$BASE/tmp/pl-ci" | cut -d' ' -f1
  rm -f "$BASE/tmp/pl-here" "$BASE/tmp/pl-ci"
}

# race_plat: go test -race -short (cgo on) on plat_pkgs of both repos; adds to res/notes.
race_plat() {
  local repo pk n
  for repo in "$LIB" "$UI"; do
    pk=$(plat_pkgs "$repo")
    n=$(printf '%s' "$pk" | grep -c .)
    echo "$(basename "$repo"): $n package(s) with files CI never tests: $(echo $pk | tr '\n' ' ')" | tee -a "$CUR_LOG"
    [ "$n" = 0 ] && continue
    # shellcheck disable=SC2086
    runlog "$repo" env CGO_ENABLED=1 go test -race -short -count=1 -timeout 20m $pk
    [ "$LAST_RC" -ne 0 ] && bad "$(basename "$repo") -race: exit $LAST_RC"
    grep -qE '^(--- FAIL|FAIL|panic)|WARNING: DATA RACE' "$STEP_OUT" && bad "$(basename "$repo") -race: FAIL, panic or DATA RACE lines"
    note "$(basename "$repo"): $n package(s) under -race"
  done
}

item_MP1() {
  local id=MP1 res=PASS notes=""
  begin_item "$id"
  echo "Small windows open and close by themselves, and an Open panel shows for a second. Please do not click or type until this item prints PASS or FAIL."
  runlog "$UI" env RADUI_E2E=1 go test -count=1 -timeout 10m -v -run '^(TestCocoa(Window|Clipboard|Appearance|Popup|FileDialog|CloseComposing|Drop)E2E|TestIssue262ModalKeyStateE2E)$' ./window
  expect_pass TestCocoaWindowE2E TestCocoaClipboardE2E TestCocoaAppearanceE2E TestCocoaPopupE2E TestCocoaFileDialogE2E TestCocoaCloseComposingE2E TestCocoaDropE2E TestIssue262ModalKeyStateE2E
  runlog "$UI" env RADUI_E2E=1 go test -count=1 -timeout 10m -v -run '^(TestNSAccessibility|TestTwoAdaptersFocus|TestCloseReleasesViews|TestTreeRowDisclose)$' ./a11y
  expect_pass TestNSAccessibility TestTwoAdaptersFocus TestCloseReleasesViews TestTreeRowDisclose
  [ "$res" = PASS ] && notes="8 Cocoa window tests and 4 NSAccessibility tests PASS, no SKIP"
  rec "$id" "$res" "$notes"
}

item_MP2() {
  local id=MP2 res=PASS notes=""
  begin_item "$id"
  if ! xcode-select -p >/dev/null 2>&1; then
    rec "$id" SKIP "the race detector needs a C compiler: run  xcode-select --install  then --only MP2"; return
  fi
  race_plat
  rec "$id" "$res" "$notes"
}

# MP3 / FP3: the real system fonts (CI's image has none, so these skip there).
item_fonts() { # id
  local id="$1" res=PASS notes="" m
  begin_item "$id"
  runlog "$LIB" go test -count=1 -v -run '^TestSystem$' ./font/sysfont
  expect_pass TestSystem
  m=$(grep -o 'default sans: .*' "$STEP_OUT" | head -n 1)
  [ -n "$m" ] && note "$m"
  runlog "$UI" env RADUI_REQUIRE_FONTS=1 go test -count=1 -v ./gfx/pdfcanvas
  [ "$LAST_RC" -ne 0 ] && bad "gfx/pdfcanvas exit $LAST_RC"
  grep -qE '^(--- FAIL|FAIL|panic)' "$STEP_OUT" && bad "gfx/pdfcanvas: FAIL or panic lines"
  if has 'missing font'; then
    bad "$(grep -o 'missing font: [^(]*' "$STEP_OUT" | head -n 1)(a CJK or Hebrew font: Fedora google-noto-sans-cjk-fonts, Pi OS fonts-noto-cjk)"
  fi
  [ "$res" = PASS ] && notes="system fonts found; pdfcanvas font tests PASS with RADUI_REQUIRE_FONTS=1${notes:+; $notes}"
  rec "$id" "$res" "$notes"
}

# wl_start KIND DIR: starts a private headless sway or weston with its own
# XDG_RUNTIME_DIR (DIR), never the desktop's. Sets WL_PID and WL_SOCK (an
# absolute path: the tests replace XDG_RUNTIME_DIR with their own).
wl_start() {
  local kind="$1" rt="$2" i s
  mkdir -p "$rt" && chmod 700 "$rt"
  WL_PID=""; WL_SOCK=""
  case "$kind" in
    sway)
      printf 'xwayland disable\n' > "$rt/sway.cfg"
      env -u WAYLAND_DISPLAY -u WAYLAND_SOCKET -u DISPLAY -u SWAYSOCK XDG_RUNTIME_DIR="$rt" \
        WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 WLR_RENDERER=pixman \
        sway -c "$rt/sway.cfg" >"$rt/sway.log" 2>&1 </dev/null & ;;
    weston)
      env -u WAYLAND_DISPLAY -u WAYLAND_SOCKET -u DISPLAY XDG_RUNTIME_DIR="$rt" \
        weston --backend=headless --socket=wayland-radtest --idle-time=0 >"$rt/weston.log" 2>&1 </dev/null & ;;
  esac
  WL_PID=$!; BG_PIDS="$BG_PIDS $WL_PID"
  i=0
  while [ "$i" -lt 50 ]; do
    for s in "$rt"/wayland-*; do case "$s" in *.lock) ;; *) [ -S "$s" ] && WL_SOCK=$s ;; esac; done
    [ -n "$WL_SOCK" ] && return 0
    kill -0 "$WL_PID" 2>/dev/null || break
    sleep 0.2; i=$((i+1))
  done
  echo "$kind did not start; its log:" | tee -a "$CUR_LOG"; tail -n 20 "$rt/$kind.log" | tee -a "$CUR_LOG"
  return 1
}
wl_stop() {
  [ -n "$WL_PID" ] || return 0
  kill_tree "$WL_PID"; sleep 1; kill -9 "$WL_PID" 2>/dev/null; wait "$WL_PID" 2>/dev/null
  WL_PID=""
}

# FP1: radui's Wayland e2e tests, which CI does not run (it has no compositor).
item_FP1() {
  local id=FP1 res=PASS notes="" W="$BASE/wl" miss=""
  begin_item "$id"
  command -v sway >/dev/null 2>&1 || miss="$miss sway"
  command -v weston >/dev/null 2>&1 || miss="$miss weston"
  if [ -n "$miss" ]; then
    rec "$id" SKIP "missing$miss: $([ "$DISTRO" = rpios ] && echo 'sudo apt install -y sway weston' || echo 'sudo dnf install -y sway weston'), then --only FP1"; return
  fi
  rm -rf "$W"; mkdir -p "$W"
  say "Nothing shows on your screen: the compositors are headless and private to this item."
  if wl_start sway "$W/rt-sway"; then
    echo "headless sway at $WL_SOCK" | tee -a "$CUR_LOG"
    runlog "$UI" env -u DISPLAY RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$WL_SOCK" go test -count=1 -timeout 10m -v -run '^Test(Clipboard|Desktop|IME|Popup|PopupPointAnchor)E2E$' ./window
    expect_pass TestClipboardE2E TestDesktopE2E TestIMEE2E TestPopupE2E TestPopupPointAnchorE2E
    runlog "$UI" env -u DISPLAY RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$WL_SOCK" SWAYSOCK="$(ls "$W/rt-sway"/sway-ipc.*.sock 2>/dev/null | head -n 1)" go test -count=1 -timeout 10m -v -run '^Test(Damage|TallMenu|PopupMenus|Issue261ClosedRoot)E2E$' ./widget
    expect_pass TestDamageE2E TestTallMenuE2E TestPopupMenusE2E TestIssue261ClosedRootE2E
  else
    bad "headless sway did not start"
  fi
  wl_stop
  # TestStateE2E needs a compositor that honours maximize: sway tiles.
  if wl_start weston "$W/rt-weston"; then
    echo "headless Weston at $WL_SOCK" | tee -a "$CUR_LOG"
    runlog "$UI" env -u DISPLAY RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$WL_SOCK" go test -count=1 -timeout 10m -v -run '^Test(State|Popup|PopupPointAnchor)E2E$' ./window
    expect_pass TestStateE2E TestPopupE2E TestPopupPointAnchorE2E
  else
    bad "headless Weston did not start"
  fi
  wl_stop
  rm -rf "$W"
  [ "$res" = PASS ] && notes="12 Wayland e2e tests PASS under headless sway and Weston, no SKIP"
  rec "$id" "$res" "$notes"
}

# FP2: the same kind of tests against this desktop's own compositor (KWin, labwc).
item_FP2() {
  local id=FP2 res=PASS notes="" wd="${WAYLAND_DISPLAY:-}"
  begin_item "$id"
  if [ -z "$wd" ] || [ -z "${XDG_RUNTIME_DIR:-}" ]; then
    rec "$id" FAIL "WAYLAND_DISPLAY or XDG_RUNTIME_DIR is not set: run this from a terminal inside the Wayland session"; return
  fi
  case "$wd" in /*) ;; *) wd="$XDG_RUNTIME_DIR/$wd" ;; esac
  echo "compositor: $COMPOSITOR, socket $wd" | tee -a "$CUR_LOG"
  echo "Small windows open, go full screen and maximized for a moment, and close by themselves. Please do not click or type until this item prints PASS or FAIL."
  runlog "$UI" env RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$wd" go test -count=1 -timeout 10m -v -run '^Test(State|Popup|PopupPointAnchor|Desktop)E2E$' ./window
  expect_pass TestStateE2E TestPopupE2E TestPopupPointAnchorE2E TestDesktopE2E
  runlog "$UI" env RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$wd" go test -count=1 -timeout 5m -v -run '^TestIssue261ClosedRootE2E$' ./widget
  expect_pass TestIssue261ClosedRootE2E
  [ "$res" = PASS ] && notes="5 Wayland e2e tests PASS on $COMPOSITOR"
  rec "$id" "$res" "$notes"
}

item_FP4() {
  local id=FP4 res=PASS notes=""
  begin_item "$id"
  runlog "$UI" go test -count=1 -timeout 5m -v -run '^TestPyatspi$' ./a11y
  if has 'no at-spi2-registryd' || has 'no pyatspi'; then
    rec "$id" SKIP "$(grep -oE 'no (at-spi2-registryd|pyatspi)' "$STEP_OUT" | head -n 1): $([ "$DISTRO" = rpios ] && echo 'sudo apt install -y at-spi2-core python3-pyatspi' || echo 'sudo dnf install -y at-spi2-core python3-pyatspi'), then --only FP4"; return
  fi
  expect_pass TestPyatspi
  [ "$res" = PASS ] && notes="TestPyatspi PASS against a private at-spi2 registry"
  rec "$id" "$res" "$notes"
}

# FP5: sys/ffi's arm64 code on real hardware (its README: qemu only so far),
# as CI's ffi-live job does on amd64, then the race detector.
item_FP5() {
  local id=FP5 res=PASS notes="" t
  begin_item "$id"
  runlog "$LIB" go test -count=1 -timeout 10m -v ./sys/ffi/...
  for t in TestFrameLayoutARM64 TestAAPCS64Registers TestLibcCalls TestFloatArgs TestFloat32ArgsAndResult TestThreadsAndGC TestSignalOnCThread; do
    grep -qE "^--- PASS: $t " "$STEP_OUT" || bad "$t did not PASS (fake cgo)"
  done
  grep -qE '^(--- FAIL|FAIL|panic)' "$STEP_OUT" && bad "fake cgo: FAIL or panic lines"
  [ "$LAST_RC" -ne 0 ] && bad "fake cgo: exit $LAST_RC"
  if ! command -v gcc >/dev/null 2>&1; then
    note "no gcc, so real cgo and -race were not run (sudo apt install -y gcc)"; [ "$res" = PASS ] && res=SKIP
    rec "$id" "$res" "$notes"; return
  fi
  runlog "$LIB" env CGO_ENABLED=1 go test -count=1 -timeout 10m ./sys/ffi/...
  [ "$LAST_RC" -ne 0 ] && bad "real cgo: exit $LAST_RC"
  grep -qE '^(--- FAIL|FAIL|panic)' "$STEP_OUT" && bad "real cgo: FAIL or panic lines"
  race_plat
  [ "$res" = PASS ] && notes="arm64 ffi tests PASS with fake and real cgo; $notes"
  rec "$id" "$res" "$notes"
}

# FP6: 32-bit ARM. Pi OS's 64-bit kernel runs 32-bit ARM programs; the
# test binaries are static (CGO_ENABLED=0), so no 32-bit libraries are needed.
item_FP6() {
  local id=FP6 res=PASS notes="" repo bad_n
  begin_item "$id"
  runlog "$LIB" env GOARCH=arm GOARM=7 go test -count=1 ./sys/dirs
  if has 'exec format error'; then rec "$id" SKIP "this kernel cannot run 32-bit ARM programs"; return; fi
  for repo in "$LIB" "$UI"; do
    runlog "$repo" env GOARCH=arm GOARM=7 go test -short -count=1 -timeout 30m ./...
    bad_n=$(grep -cE '^(--- FAIL|FAIL|panic)' "$STEP_OUT")
    if [ "$LAST_RC" -ne 0 ] || [ "$bad_n" -ne 0 ]; then bad "$(basename "$repo"): exit $LAST_RC, $bad_n FAIL/panic line(s)"; fi
  done
  [ "$res" = PASS ] && notes="no FAIL/panic lines in either repo as GOARCH=arm"
  rec "$id" "$res" "$notes"
}

# MZ / FZ: nothing left behind.
item_Z() {
  local id="$1" res=PASS notes="" repo s d c
  begin_item "$id"
  for repo in "$LIB" "$UI"; do
    s=$(git -C "$repo" status --porcelain --ignored 2>&1 | grep -v -E '(^|[ /])\.DS_Store$')
    echo "git status in $repo: ${s:-clean}" >> "$CUR_LOG"
    [ -n "$s" ] && bad "$(basename "$repo") is not clean: $(echo "$s" | head -n 5 | tr '\n' ' ')"
  done
  for d in t t-fp "a b" notes notes2 home arch voiceover wl; do
    [ -e "$BASE/$d" ] && bad "$BASE/$d is still there"
  done
  if [ -x "$BIN/qa2sys" ]; then keyring_leftovers; fi
  if [ "$OSNAME" = fedora ]; then
    s=$(trash_entries "$TRASH_HOME" "$BASE/")
    [ -n "$s" ] && bad "Trash items from the work folder: $(echo "$s" | cut -f2 | tr '\n' ' ')"
    s=$(find "$HOME" -maxdepth 3 \( -path "$BASE" -prune \) -o -newer "$STAMP" \( -name 'radtest*' -o -name 'qa2*' \) -print 2>/dev/null | head -n 5)
    [ -n "$s" ] && bad "new radtest/qa2 files outside the work folder: $(echo "$s" | tr '\n' ' ')"
  elif mac_trash_readable; then
    s=$(mac_trash_radtest | head -n 5)
    [ -n "$s" ] && bad "radtest items in the Trash: $(echo "$s" | tr '\n' ' ') (Finder: right-click, Delete Immediately)"
  else
    note "Terminal cannot list the Trash (no Full Disk Access), so the Trash was not checked here (M3 and M4 had you empty it)"
  fi
  c=$(notes_real_changed)
  [ -n "$c" ] && bad "your real Notes settings folder changed: $(echo "$c" | tr '\n' ' ')"
  [ "$res" = PASS ] && notes="checkouts clean, test folders gone, Trash clean, real Notes settings untouched; $notes"
  rec "$id" "$res" "$notes"
}

# prebuild: builds every program once at the start, so that a build error
# shows early and part 2 starts at once.
prebuild() {
  local b
  CUR_LOG="$LOGDIR/build.log"; : > "$CUR_LOG"
  for b in qa2sys qa2ui widgets notes; do need_bin "$b"; done
}

run_auto() {
  local id
  echo; echo "######## PART 1: AUTOMATIC ITEMS (you can walk away) ########"
  prebuild
  for id in $AUTO_IDS; do
    wanted "$id" || continue
    case "$id" in
      M1|F1) short_tests "$id" ;;
      M6|F8) item_keyring "$id" ;;
      MC1|MC2) item_cocoa_e2e "$id" ;;
      MP3|FP3) item_fonts "$id" ;;
      *) "item_$id" ;;
    esac
  done
}

# ======================================================================
# Items that need your eyes or hands
# ======================================================================

item_M3() {
  local id=M3 res=PASS notes="" T="$BASE/t" n e
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  rm -rf "$T"; mkdir -p "$T/radtest-folder"
  printf 'hi\n' > "$T/radtest-file.txt"; printf 'hi\n' > "$T/radtest-folder/in.txt"
  ln -s radtest-file.txt "$T/radtest-link"; printf 'hi\n' > "$T/radtest-café 1.txt"
  runlimit 120 "$BASE" "$BIN/qa2sys" trash "$T/radtest-file.txt" "$T/radtest-folder" "$T/radtest-link" "$T/radtest-café 1.txt"
  n=$(grep -c '^trashed:' "$STEP_OUT"); [ "$n" = 4 ] || bad "$n of 4 trashed: lines"
  for e in radtest-file.txt radtest-folder radtest-link "radtest-café 1.txt"; do
    { [ -e "$T/$e" ] || [ -L "$T/$e" ]; } && bad "$e is still in t/"
  done
  runlimit 60 "$BASE" "$BIN/qa2sys" trash "$T/radtest-missing"
  has '^ERROR:.*no such file' || bad "trashing a missing file did not say ERROR ... no such file"
  ask_result
  [ "$(cat "$T/radtest-file.txt" 2>/dev/null)" = hi ] && note "radtest-file.txt is back after Put Back" || bad "radtest-file.txt is not back in t/ (Put Back)"
  if mac_trash_readable; then
    e=$(mac_trash_radtest | tr '\n' ' ')
    [ -n "$e" ] && bad "still in the Trash: $e"
  else
    note "could not look inside the Trash (Terminal has no Full Disk Access)"
  fi
  rm -rf "$T"
  fold_answer
  rec "$id" "$res" "$notes"
}

# other_disk_trash: M4, F3 and W3's Mac/Linux part.
item_other_disk() { # id
  local id="$1" res=PASS notes="" m f line d found=""
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  if [ "$OSNAME" = mac ]; then echo "Disks in /Volumes:"; ls -1 /Volumes | sed 's/^/  /'
  else echo "Mounted under /run/media and /mnt:"; ls -d /run/media/"$USER"/* /mnt/* 2>/dev/null | sed 's/^/  /'; fi
  printf 'Name (Mac) or folder (Fedora) of the stick, or s to skip: '
  read -r m </dev/tty
  case "$m" in ""|s|S) rec "$id" SKIP "skipped (no stick)"; return ;; esac
  [ "$OSNAME" = mac ] && case "$m" in /*) ;; *) m="/Volumes/$m" ;; esac
  if [ ! -d "$m" ] || [ ! -w "$m" ]; then rec "$id" FAIL "$m is not a folder this user can write to"; return; fi
  f="$m/radtest-2.0-trash-test.txt"
  printf 'radtest\n' > "$f"
  runlimit 120 "$BASE" "$BIN/qa2sys" trash "$f"
  if has '^trashed:'; then
    [ -e "$f" ] && bad "trashed: but the file is still there"
    found=""
    if [ "$OSNAME" = mac ]; then
      d="$m/.Trashes/$(id -u)"
      [ -e "$d/radtest-2.0-trash-test.txt" ] && found="$d/radtest-2.0-trash-test.txt"
      [ -z "$found" ] && ! ls "$m/.Trashes/$(id -u)" >/dev/null 2>&1 && note "cannot look into $m/.Trashes; you checked the Trash"
      pause "Do step 4 now (Delete Immediately in the Trash), then press Return: "
    else
      for d in "$m/.Trash-$(id -u)" "$m/.Trash/$(id -u)" "$TRASH_HOME"; do
        line=$(trash_entries "$d" "$f" | head -n 1)
        [ -n "$line" ] && { found="$d"; trash_remove "$d" "${line%%"$TAB"*}"; note "found in $d and removed"; }
      done
      [ -z "$found" ] && bad "trashed: but not in any Trash (deleted for good?)"
    fi
  elif has '^NO TRASH'; then
    [ -e "$f" ] && note "NO TRASH and the file stayed in place" || bad "NO TRASH but the file is gone"
  else
    bad "$(grep -m1 . "$STEP_OUT")"
  fi
  rm -f "$f"
  [ "$OSNAME" = mac ] && [ -n "${found:-}" ] && rm -f "$found" 2>/dev/null
  ask_result
  fold_answer
  rec "$id" "$res" "$notes"
}

item_M5() {
  local id=M5 res=PASS notes=""
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  helper 60 notify -title "radtest notification" -body "This is the radlib smoke test." -timeout 30s -wait 0; fold_res
  has '^backend: macos' || bad "backend is not macos: $(grep '^backend' "$STEP_OUT")"
  echo "Sending it once more in 15 seconds ..."; sleep 15
  helper 60 notify -title "radtest notification" -body "This is the radlib smoke test." -timeout 30s -wait 0; fold_res
  ask_result
  fold_answer
  rec "$id" "$res" "$notes"
}

item_notes() { # M7 F9
  local id="$1" res=PASS notes="" i
  manual_head "$id"
  need_bin notes || { rec "$id" FAIL "could not build Notes"; return; }
  rm -rf "${BASE:?}/notes" "${BASE:?}/home"
  pause "Press Return to start Notes: "
  stop_app
  # shellcheck disable=SC2046
  launch notes $(notes_env)
  ask_result
  i=0; while [ -n "$APP_PID" ] && kill -0 "$APP_PID" 2>/dev/null && [ "$i" -lt 5 ]; do sleep 1; i=$((i+1)); done
  if [ -n "$APP_PID" ] && kill -0 "$APP_PID" 2>/dev/null; then bad "Notes was still running after Quit"; else note "Notes ended"; fi
  stop_app
  grep -iE 'tray|notify' "$APP_LOG" | head -n 3 | while IFS= read -r l; do echo "log: $l"; done >> "$CUR_LOG"
  [ -n "$(ls "$BASE/notes" 2>/dev/null)" ] && note "notes folder held: $(ls "$BASE/notes" | tr '\n' ' ')"
  rm -rf "${BASE:?}/notes" "${BASE:?}/home"
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}

# qa2ui items: the window prints "status: ..." for every status-line change.
item_palette() { # M8 F10
  local id="$1" res=PASS notes="" out
  manual_head "$id"
  ensure_app qa2ui
  [ -z "$APP_PID" ] && { rec "$id" FAIL "the qa2 window did not start" "$APP_LOG"; return; }
  app_mark
  ask_result
  out=$(app_new)
  printf '%s\n' "$out" | grep -q 'status: ran View: Zoom In' || bad "the window never ran View: Zoom In"
  printf '%s\n' "$out" | grep -q 'status: ran File: Save' || bad "the window never ran File: Save"
  printf '%s\n' "$out" | grep -q 'BUG' && bad "a disabled command ran"
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}
item_tabs() { # M9 F10B
  local id="$1" res=PASS notes="" out
  manual_head "$id"
  ensure_app qa2ui
  [ -z "$APP_PID" ] && { rec "$id" FAIL "the qa2 window did not start" "$APP_LOG"; return; }
  app_mark
  ask_result
  out=$(app_new)
  printf '%s\n' "$out" | grep -q 'moved three.txt' || bad "no reorder of three.txt seen"
  printf '%s\n' "$out" | grep -q 'moved two.txt' && bad "two.txt moved although Escape was pressed"
  printf '%s\n' "$out" | grep -q 'moved four.txt' || bad "no keyboard move of four.txt seen"
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}
item_spin() { # M10 F10C
  local id="$1" res=PASS notes="" out
  manual_head "$id"
  stop_app
  pause "Press Return to open the window, and watch the number boxes as it appears: "
  launch qa2ui
  [ -z "$APP_PID" ] && { rec "$id" FAIL "the qa2 window did not start" "$APP_LOG"; return; }
  app_mark
  ask_result
  out=$(app_new)
  printf '%s\n' "$out" | grep -q 'spin de-DE changed to 3.14' || bad "de-DE did not read 3.14"
  printf '%s\n' "$out" | grep -q 'spin de-DE changed to 1234.50' || bad "de-DE did not read 1234.50"
  printf '%s\n' "$out" | grep -q 'spin de-DE changed to 1235.50' || bad "Up arrow did not give 1235.50"
  printf '%s\n' "$out" | grep -q 'changed to 314.00' && bad "3.14 was read as 314"
  stop_app
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}

# simple_manual ID KEY [env...]: start the app, show the text, ask.
simple_manual() {
  local id="$1" res=PASS notes=""; shift
  manual_head "$id"
  ensure_app "$@"
  ask_result
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}

item_M12() {
  manual_head M12
  ensure_app qa2ui
  ask_report
  rec M12 "$ANS_RES" "$ANS_NOTE" "$APP_LOG"
}
item_M13() {
  local res=PASS notes=""
  manual_head M13
  mkdir -p "$BASE/voiceover"
  cp "$UI/a11y/VOICEOVER_CHECKLIST.md" "$BASE/voiceover/" 2>/dev/null && open -a TextEdit "$BASE/voiceover/VOICEOVER_CHECKLIST.md"
  ensure_app widgets
  ask_result
  rm -rf "$BASE/voiceover"
  fold_answer
  rec M13 "$res" "$notes" "$APP_LOG"
}
item_MC4() {
  local res=PASS notes=""
  manual_head MC4
  open -a TextEdit
  ensure_app widgets
  ask_result
  fold_answer
  rec MC4 "$res" "$notes" "$APP_LOG"
}
# open_editor: starts the text editor the items call "KWrite": KWrite on Fedora KDE, Mousepad on Raspberry Pi OS. Sets ED_PID.
ED_PID=""
open_editor() {
  local e
  ED_PID=""
  if [ "$DISTRO" = rpios ]; then
    for e in mousepad gedit featherpad; do
      if command -v "$e" >/dev/null 2>&1; then "$e" >/dev/null 2>&1 & ED_PID=$!; say "Opened $e: wherever the text says KWrite, use $e."; return; fi
    done
    say "No text editor found: sudo apt install -y mousepad (then --only this item again). Use any Wayland text editor if you have one."
  else
    if command -v kwrite >/dev/null 2>&1; then kwrite >/dev/null 2>&1 & ED_PID=$!; else say "KWrite is missing; use any text editor that runs on Wayland (for example Kate)."; fi
  fi
}
# FX2..FX4: the widgets demo forced onto the X11 backend (runs through XWayland).
item_FX2() {
  local id=FX2 res=PASS notes=""
  stop_app
  manual_head "$id"
  ensure_app widgets RADUI_BACKEND=x11
  [ -z "$APP_PID" ] && { rec "$id" FAIL "the widgets window did not start on the X11 backend" "$APP_LOG"; return; }
  ask_result
  if [ "$ANS_RES" != SKIP ]; then
    if kill -0 "$APP_PID" 2>/dev/null; then bad "the program was still running after the window was closed"; else note "program ended after the close"; fi
  fi
  stop_app
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}
item_FX3() {
  local id=FX3 res=PASS notes="" kp=""
  stop_app
  manual_head "$id"
  open_editor; kp=$ED_PID
  ensure_app widgets RADUI_BACKEND=x11
  [ -z "$APP_PID" ] && { [ -n "$kp" ] && kill "$kp" 2>/dev/null; rec "$id" FAIL "the widgets window did not start on the X11 backend" "$APP_LOG"; return; }
  ask_result
  [ -n "$kp" ] && kill "$kp" 2>/dev/null
  stop_app
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}
item_FX4() {
  local id=FX4 res=PASS notes="" out
  stop_app
  manual_head "$id"
  ensure_app widgets RADUI_BACKEND=x11
  [ -z "$APP_PID" ] && { rec "$id" FAIL "the widgets window did not start on the X11 backend" "$APP_LOG"; return; }
  ask_result
  stop_app
  fold_answer
  rec "$id" "$res" "$notes" "$APP_LOG"
}

item_FC1() {
  local res=PASS notes="" kp=""
  manual_head FC1
  open_editor; kp=$ED_PID
  ensure_app widgets
  ask_result
  [ -n "$kp" ] && kill "$kp" 2>/dev/null
  fold_answer
  rec FC1 "$res" "$notes" "$APP_LOG"
}

item_F5() {
  local id=F5 res=PASS notes="" png
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then rec "$id" FAIL "DBUS_SESSION_BUS_ADDRESS is not set"; return; fi
  say "Part A: click the button \"Open\" on the notification \"radtest A\" (you have 60 seconds)."
  helper 75 notify -title "radtest A" -body "Part A: click the Open button." -timeout 60s -wait 60s; fold_res
  has '^backend: freedesktop' || bad "backend is not freedesktop: $(grep '^backend' "$STEP_OUT")"
  has 'Action:open' && note "A: got Action:open" || bad "A: no Action:open event"
  say "Part B: click the text of the notification \"radtest B\" (not a button)."
  helper 75 notify -title "radtest B" -body "Part B: click this text." -timeout 60s -wait 60s; fold_res
  has 'Action:default' && note "B: got Action:default" || bad "B: no Action:default event"
  say "Part C: click the X (close) of the notification \"radtest C\"."
  helper 75 notify -title "radtest C" -body "Part C: close me with the X." -timeout 60s -wait 60s; fold_res
  has 'Closed:true Reason:2' && note "C: closed, reason dismissed" || bad "C: no Closed:true Reason:2 event"
  png=$(ls /usr/share/icons/hicolor/48x48/apps/*.png /usr/share/icons/hicolor/64x64/apps/*.png /usr/share/pixmaps/*.png 2>/dev/null | head -n 1)
  if [ -n "$png" ]; then
    mkdir -p "$BASE/a b"; cp "$png" "$BASE/a b/100%#.png"
    echo "(icon copied from $png)" | tee -a "$CUR_LOG"
    say "Part D: look at the notification \"radtest D\" and its picture."
    helper 60 notify -title "radtest D" -body "Part D: icon from a b/100%#.png" -icon "$BASE/a b/100%#.png" -timeout 20s -wait 0; fold_res
  else
    bad "no PNG app icon found to copy for part D"
  fi
  ask_result
  rm -rf "$BASE/a b"
  say "Part E: the script now sends \"radtest E\" with a 0.5 ms timeout. Look at the screen for 5 seconds."
  helper 60 notify -title "radtest E" -body "Part E: 0.5 ms timeout" -timeout 500us -wait 0; fold_res
  sleep 5
  printf 'Part E: did it go away at once, stay like the others, or not show? (type a few words): '
  local e_ans; read -r e_ans </dev/tty
  note "E: $e_ans"
  fold_answer
  rec "$id" "$res" "$notes"
}

item_F6() {
  local id=F6 res=PASS notes="" lp loop
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  if ! ask_yesno "OK to restart the panel now?"; then rec "$id" SKIP "you said no"; return; fi
  lp="$LOGDIR/F6-loop.log"
  "$BIN/qa2sys" notify-loop -n 12 -every 5s > "$lp" 2>&1 &
  loop=$!; BG_PIDS="$BG_PIDS $loop"
  sleep 5
  echo "Restarting plasmashell ..." | tee -a "$CUR_LOG"
  if ! systemctl --user restart plasma-plasmashell.service >>"$CUR_LOG" 2>&1; then
    { kquitapp6 plasmashell; sleep 2; kstart plasmashell; } >>"$CUR_LOG" 2>&1
  fi
  local i=0; while kill -0 "$loop" 2>/dev/null && [ "$i" -lt 150 ]; do sleep 1; i=$((i+1)); done
  kill_tree "$loop" 2>/dev/null; BG_PIDS=""
  cat "$lp" >> "$CUR_LOG"; cat "$lp"; cp "$lp" "$STEP_OUT"
  local r; r=$(result_line); HRES=${r%% *}; HNOTE="loop: ${r#* }"
  [ -z "$r" ] && { HRES=FAIL; HNOTE="loop: no RESULT line (hang?)"; }
  fold_res
  if ! pgrep -x plasmashell >/dev/null 2>&1; then
    ( kstart plasmashell >/dev/null 2>&1 & )
    bad "plasmashell did not come back by itself and was started again by the script"
  fi
  ask_result
  fold_answer
  rec "$id" "$res" "$notes"
}

item_F7() {
  local id=F7 res=PASS notes="" tp pid i
  manual_head "$id"
  need_bin qa2sys || { rec "$id" FAIL "could not build the helper"; return; }
  tp="$LOGDIR/F7-tray.log"
  "$BIN/qa2sys" tray -wait 10m > "$tp" 2>&1 &
  pid=$!; BG_PIDS="$BG_PIDS $pid"
  sleep 2
  grep -q 'no system tray' "$tp" && { kill "$pid" 2>/dev/null; BG_PIDS=""; cat "$tp" >> "$CUR_LOG"; rec "$id" FAIL "no system tray: $(cat "$tp" | head -n 1)"; return; }
  ask_result
  i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 5 ]; do sleep 1; i=$((i+1)); done
  kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; BG_PIDS=""
  cat "$tp" >> "$CUR_LOG"
  grep -q 'activate (left click)' "$tp" || bad "the program did not see the left click"
  grep -q 'Hello clicked' "$tp" || bad "the program did not see Hello"
  grep -q 'checked: true' "$tp" || bad "the program did not see Check me turn on"
  grep -q 'checked: false' "$tp" || bad "the program did not see Check me turn off"
  grep -q 'RESULT PASS' "$tp" || bad "the program did not see Quit"
  fold_answer
  rec "$id" "$res" "$notes"
}

item_F12() {
  local opid
  if ! command -v orca >/dev/null 2>&1; then
    begin_item F12; rec F12 SKIP "Orca is not installed: $([ "$DISTRO" = rpios ] && echo "sudo apt install -y orca" || echo "sudo dnf install -y orca")"; return
  fi
  manual_head F12
  orca --replace >"$LOGDIR/F12-orca.log" 2>&1 &
  opid=$!; BG_PIDS="$BG_PIDS $opid"
  sleep 3
  stop_app; launch qa2ui RADUI_A11Y=1
  pause "Do step 1, then press Return here to open the widgets demo for step 2: "
  stop_app; launch widgets RADUI_A11Y=1
  ask_report
  stop_app
  orca --quit >/dev/null 2>&1; sleep 1; kill_tree "$opid"; BG_PIDS=""
  rec F12 "$ANS_RES" "$ANS_NOTE" "$APP_LOG"
}

item_F13() {
  local id=F13 res=PASS notes="" tgz="$BASE/notes-0.0.1-linux-amd64.tar.gz" exe mode
  begin_item "$id"
  if [ ! -f "$tgz" ]; then
    rec "$id" SKIP "no $tgz: copy it from the Windows work folder (W9), then --only F13"; return
  fi
  show_item_text "$id"
  rm -rf "${BASE:?}/arch" "${BASE:?}/notes2" "${BASE:?}/home"; mkdir -p "$BASE/arch"
  runlog "$BASE" tar xzf "$tgz" -C "$BASE/arch"
  exe=$(ls "$BASE"/arch/*/notes 2>/dev/null | head -n 1)
  if [ -z "$exe" ]; then bad "no */notes in the archive"
  else
    mode=$(ls -l "$exe" | cut -c1-10)
    echo "mode of $exe: $mode" | tee -a "$CUR_LOG"
    [ "$mode" = "-rwxr-xr-x" ] && note "notes is $mode" || bad "notes is $mode, want -rwxr-xr-x (exec bit lost)"
    stop_app
    # shellcheck disable=SC2046
    launch arch $(notes_env)
    [ -z "$APP_PID" ] && bad "the program exited at once"
    ask_result
    stop_app
    fold_answer
  fi
  rm -rf "${BASE:?}/arch" "${BASE:?}/notes2" "${BASE:?}/home"
  [ "$res" != FAIL ] && rm -f "$tgz"
  rec "$id" "$res" "$notes"
}

kscreen_scale() {
  kscreen-doctor -j 2>/dev/null | python3 -c 'import json,sys
d=json.load(sys.stdin)
for o in d.get("outputs",[]):
    if o.get("enabled"):
        print(o["name"], o.get("scale",1)); break' 2>/dev/null
}
item_FC3() {
  local id=FC3 res=PASS notes="" cur
  manual_head "$id"
  if ! command -v kscreen-doctor >/dev/null 2>&1 || ! command -v python3 >/dev/null 2>&1; then
    rec "$id" SKIP "kscreen-doctor or python3 missing (sudo dnf install -y kscreen python3)"; return
  fi
  cur=$(kscreen_scale)
  [ -z "$cur" ] && { rec "$id" SKIP "kscreen-doctor listed no enabled screen"; return; }
  SCALE_OUTPUT=${cur%% *}; SCALE_ORIG=${cur#* }
  echo "Screen $SCALE_OUTPUT is at scale $SCALE_ORIG now." | tee -a "$CUR_LOG"
  pause "Press Return to set 150% (the screen will flicker): "
  runlog "$BASE" kscreen-doctor "output.$SCALE_OUTPUT.scale.1.5"
  sleep 3
  stop_app; launch widgets
  ask_result
  stop_app
  restore_scale
  sleep 2
  cur=$(kscreen_scale)
  [ "${cur#* }" != "$SCALE_ORIG" ] && bad "scale is now ${cur#* }, it was $SCALE_ORIG: put it back in System Settings > Display & Monitor"
  SCALE_ORIG=""
  fold_answer
  rec "$id" "$res" "$notes"
}

item_FC4() {
  local id=FC4 res=PASS notes=""
  manual_head "$id"
  runlog "$LIB" go test -c -o "$BIN/dbus.test" ./sys/dbus
  [ "$LAST_RC" -ne 0 ] && { rec "$id" FAIL "building the test program failed"; return; }
  runlog "$BASE" sudo "$BIN/dbus.test" -test.run PeerUID -test.v -test.count=1
  rm -f "$BIN/dbus.test"
  grep -q '^--- PASS: TestPeerUIDForeign' "$STEP_OUT" || bad "TestPeerUIDForeign did not PASS"
  grep -q -- '--- SKIP' "$STEP_OUT" && bad "a test skipped: $(grep -- '--- SKIP' "$STEP_OUT" | head -n 2 | tr '\n' ' ')"
  [ "$res" = PASS ] && notes="TestPeerUIDForeign PASS as root"
  rec "$id" "$res" "$notes"
}

manual_item() { # id
  local id="$1"
  case "$id" in
    M3|M5|M12|M13|MC4|F5|F6|F7|F12|F13|FX2|FX3|FC1|FC3|FC4) "item_$id" ;;
    M4|F3) item_other_disk "$id" ;;
    M7|F9) item_notes "$id" ;;
    M8|F10) item_palette "$id" ;;
    M9|F10B) item_tabs "$id" ;;
    M10|F10C) item_spin "$id" ;;
    FX4) item_FX4 ;;
    M11|F11|MC3|MC5|MC6|FC2) simple_manual "$id" widgets ;;
  esac
}

run_manual() {
  local id n=0
  for id in $MANUAL_IDS; do wanted "$id" && n=$((n+1)); done
  [ "$n" = 0 ] && return
  echo; echo "######## PART 2: $n ITEMS THAT NEED YOU ########"
  say "For each item: read the cyan text, do the numbered steps, then answer y (it matched), n (it did not) or s (skip). EYES items only need you to look. HANDS items need a few clicks or keys because the system does not let a script do them."
  printf 'Display scale of this machine (e.g. 100%%, 200%%; optional): '
  read -r DISPLAY_SCALE </dev/tty
  for id in $MANUAL_IDS; do
    wanted "$id" && manual_item "$id"
  done
  stop_app
}

record_not_run() {
  local id
  for id in $AUTO_IDS $MANUAL_IDS; do
    selected "$id" || continue
    wanted "$id" && continue
    record "$id" "$(item_title "$id")" "NOT RUN" "optional; --with-optional runs it" ""
  done
}

record_pi_skips() {
  local id
  for id in $PI_SKIP; do
    selected "$id" || continue
    record "$id" "$(item_title "$id")" "SKIP" "not on the Raspberry Pi list: $(pi_skip_reason "$id")" ""
  done
  for id in ${NOTPI_SKIP:-}; do
    selected "$id" || continue
    record "$id" "$(item_title "$id")" "SKIP" "$(pi_skip_reason "$id")" ""
  done
}

# ---------- report ----------
machine_info() {
  if [ "$OSNAME" = mac ]; then
    sw_vers 2>/dev/null | sed 's/^/  /'
    echo "  chip: $(sysctl -n machdep.cpu.brand_string 2>/dev/null) (Apple silicon: $(sysctl -n hw.optional.arm64 2>/dev/null))"
  else
    [ -r /etc/os-release ] && grep -E '^(PRETTY_NAME|VERSION_ID)=' /etc/os-release | sed 's/^/  /'
    echo "  kernel: $(uname -sr)"
    echo "  distro: ${DISTRO_PRETTY:-unknown} (detected as $DISTRO)"
    [ -r /proc/device-tree/model ] && echo "  model: $(tr -d '\0' < /proc/device-tree/model)"
    echo "  XDG_SESSION_TYPE: ${XDG_SESSION_TYPE:-unset}  WAYLAND_DISPLAY: ${WAYLAND_DISPLAY:-unset}  XDG_CURRENT_DESKTOP: ${XDG_CURRENT_DESKTOP:-unset}"
    echo "  compositor: ${COMPOSITOR:-unknown}"
    command -v plasmashell >/dev/null 2>&1 && echo "  $(plasmashell --version 2>/dev/null)"
    command -v labwc >/dev/null 2>&1 && echo "  $(labwc --version 2>/dev/null | head -n 1)"
    command -v wayfire >/dev/null 2>&1 && echo "  $(wayfire --version 2>/dev/null | head -n 1)"
  fi
  echo "  arch: $(uname -m)"
  [ -n "$DISPLAY_SCALE" ] && echo "  display scale: $DISPLAY_SCALE"
}

write_report() {
  local MODE_LABEL=full
  [ "$AUTO_ONLY" = 1 ] && MODE_LABEL=auto-only
  [ "$MANUAL_ONLY" = 1 ] && MODE_LABEL=manual-only
  [ "$WITH_OPT" = 1 ] && MODE_LABEL="$MODE_LABEL, with optional items"
  local i n="${#R_ID[@]}" note log
  mkdir -p "$BASE"
  {
    echo "# v2.0.0 smoke test report ($REPORT_TAG, $ARCH)"
    echo
    echo "- Run started: $START_TS (finished $(date '+%Y-%m-%d %H:%M:%S'))"
    echo "- Mode: ${MODE_LABEL}${ONLY:+, only $ONLY}"
    echo "- Go: $GO_VERSION (GOTOOLCHAIN=$GOTOOLCHAIN)"
    echo "- radlib-go commit: ${LIB_REV:-unknown} (expected $RADLIB_COMMIT)"
    echo "- radui-go commit: ${UI_REV:-unknown} (expected $RADUI_COMMIT)"
    echo "- Machine:"
    echo '```'
    machine_info
    echo '```'
    echo
    echo "| ID | Title | Kind | Result | Notes | Log file |"
    echo "|---|---|---|---|---|---|"
    i=0
    while [ "$i" -lt "$n" ]; do
      note=$(printf '%s' "${R_NOTE[$i]}" | tr '\n|' ' /')
      log="${R_LOG[$i]}"
      echo "| ${R_ID[$i]} | ${R_TITLE[$i]} | $(item_kind "${R_ID[$i]}") | ${R_RES[$i]} | $note | ${log#"$BASE"/} |"
      i=$((i+1))
    done
    echo
    echo "Automatic items: ${AUTO_IDS} ${LAST_ID}. Eyes/hands items: ${MANUAL_IDS}. Optional: ${OPTIONAL_IDS}."
    [ "$AUTO_ONLY" = 1 ] && echo "Eyes/hands items were NOT run (--auto-only)."
    [ "$MANUAL_ONLY" = 1 ] && echo "Automatic items were NOT run (--manual-only)."
    i=0
    while [ "$i" -lt "$n" ]; do
      if [ "${R_RES[$i]}" = FAIL ]; then
        echo
        echo "## FAIL: ${R_ID[$i]} ${R_TITLE[$i]}"
        echo
        echo "Notes: ${R_NOTE[$i]}"
        echo
        echo "Last 40 lines of ${R_LOG[$i]#"$BASE"/}:"
        echo '```'
        tail -n 40 "${R_LOG[$i]}" 2>/dev/null
        echo '```'
      fi
      i=$((i+1))
    done
  } > "$REPORT"
}

main() {
  trap cleanup EXIT
  trap on_int INT
  setup
  if [ "$MANUAL_ONLY" = 0 ]; then run_auto; fi
  if [ "$AUTO_ONLY" = 0 ]; then run_manual; fi
  if [ "$AUTO_ONLY" = 1 ]; then
    for id in $MANUAL_IDS; do
      wanted "$id" && record "$id" "$(item_title "$id")" "NOT RUN" "needs your eyes or hands; --auto-only" ""
    done
  fi
  record_not_run
  record_pi_skips
  stop_app; stop_bg; remove_test_dirs
  if [ "$MANUAL_ONLY" = 0 ] && selected "$LAST_ID"; then item_Z "$LAST_ID"; fi
  write_report

  echo
  echo "=================================================="
  local npass=0 nfail=0 i=0
  while [ "$i" -lt "${#R_RES[@]}" ]; do
    case "${R_RES[$i]}" in PASS) npass=$((npass+1)) ;; FAIL) nfail=$((nfail+1)) ;; esac; i=$((i+1)); done
  echo "Done: $npass pass, $nfail fail, $(( ${#R_RES[@]} - npass - nfail )) other."
  echo "Report: $REPORT"
  echo "Please send this file back."
}

main "$@"; exit $?
