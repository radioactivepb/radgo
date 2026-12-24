#!/bin/bash
# run-smoke-0.4.sh - the v0.4 smoke kit for macOS (Apple silicon) and Fedora KDE Plasma Wayland.
#
# Usage:  bash run-smoke-0.4.sh [options]
#   --only IDS      only these items, by name: --only emoji,dialogs
#   --start-at ID   go on from this item
#   --auto-only     only the automatic items (no questions)
#   --hands-only    only the items for you
#   --optional      only the optional items
#   --dry-run       print every item of this machine, start nothing
#   --help
#
# The items, their texts and their order are read from ../v0.4-smoke-tests.md:
# "### name: Title (kind, time)" under this machine's "## " heading. Item
# "name" is run by the function do_name below.
#
# Environment (for work on the runner itself, except the first):
#   RADTEST_REF     branch, tag or commit to test instead of v0.4
#   RADTEST_SRC     clone from this local repo instead of git.radon.win
#   RADTEST_DIR     work folder instead of ~/Downloads/radtest-0.4
#   RADTEST_OS      with --dry-run: mac or fedora
#   RADTEST_ANYWAY  1: run in a session that is not Plasma Wayland
#
# Works with bash 3.2 (macOS). Everything runs from main, called on the last
# line, because the script checks out other commits of the repo it lives in.

# shellcheck disable=SC2329,SC2015
# (Items are called through "do_$id"; bad and note always succeed.)

usage() { sed -n '4,12p' "$0" | sed 's/^# \{0,1\}//'; }

ONLY=""; START_AT=""; MODE=full; DRY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --only) shift; ONLY="${1:-}" ;;
    --only=*) ONLY="${1#--only=}" ;;
    --start-at) shift; START_AT="${1:-}" ;;
    --start-at=*) START_AT="${1#--start-at=}" ;;
    --auto-only) MODE=auto ;;
    --hands-only) MODE=hands ;;
    --optional) MODE=optional ;;
    --dry-run) DRY=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1"; usage; exit 2 ;;
  esac
  shift
done
ONLY=$(printf '%s' "$ONLY" | tr '[:upper:]' '[:lower:]' | tr -d ' ')
START_AT=$(printf '%s' "$START_AT" | tr '[:upper:]' '[:lower:]' | tr -d ' ')

case "$(uname -s)" in
  Darwin) OS=mac ;;
  Linux) OS=fedora ;;
  *) echo "Use run-smoke-0.4.ps1 on Windows."; exit 2 ;;
esac
[ "$DRY" = 1 ] && [ -n "${RADTEST_OS:-}" ] && OS="$RADTEST_OS"
if [ "$OS" = mac ]; then SECTION="## Mac"; else SECTION="## Fedora"; fi

KIT_NAME=v0.4-smoke-tests.md
REF="${RADTEST_REF:-v0.4}"
URL="${RADTEST_SRC:-https://git.radon.win/radon/radgo.git}"
BASE="${RADTEST_DIR:-${HOME:?}/Downloads/radtest-0.4}"
case "$BASE" in
  "$HOME"|"$HOME"/|/) echo "RADTEST_DIR must be a folder of its own."; exit 2 ;;
  /*) ;;
  *) echo "RADTEST_DIR must be a full path."; exit 2 ;;
esac
REPO="$BASE/radgo"; LIB="$REPO/radlib"; UI="$REPO/radui"
BIN="$BASE/bin"; LOGS="$BASE/logs"; TMP="$BASE/tmp"; WORK="$BASE/files"
SHOTS="$HOME/Downloads/radtest-0.4/screenshot"   # where qa2sys writes
SVC=org.radgo.qasvc
APPID=win.radon.qa2sys

C_ASK=""; C_OK=""; C_BAD=""; C_OFF=""
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_ASK=$'\033[1;96m'; C_OK=$'\033[32m'; C_BAD=$'\033[1;91m'; C_OFF=$'\033[0m'
fi

# ---------- the item list ----------
MD="$(cd "$(dirname "$0")/.." 2>/dev/null && pwd)/$KIT_NAME"
[ -f "$MD" ] || { echo "ERROR: $KIT_NAME is not next to the runners folder. Run this script from its place in a radgo checkout."; exit 1; }

load_items() { # sets ITEMS: "id<TAB>class<TAB>title (kind, time)" per line; class: hands, auto, optional
  ITEMS=$(awk -v sec="$SECTION" '
    /^## /{on=(index($0,sec)==1)}
    on && /^### /{
      s=substr($0,5); i=index(s,":"); id=substr(s,1,i-1); t=substr(s,i+2)
      c="hands"; if (t ~ /\(automatic, /) c="auto"; if (t ~ /\(optional, /) c="optional"
      print id "\t" c "\t" t }' "$MD")
  IDS=$(printf '%s\n' "$ITEMS" | cut -f1 | tr '\n' ' ')
}
item_field() { printf '%s\n' "$ITEMS" | awk -F'\t' -v id="$1" -v f="$2" '$1==id{print $f; exit}'; }
item_body() { # id
  awk -v sec="$SECTION" -v id="$1" '
    /^## /{on=(index($0,sec)==1); it=0; next}
    on && (/^### /||/^\*\*/){it=(index($0,"### " id ":")==1); next}
    on && it' "$MD" | sed -e '/./,$!d'
}
in_list() { case " $2 " in *" $1 "*) return 0 ;; esac; return 1; }

wanted() { # id
  local c; c=$(item_field "$1" 2)
  if [ -n "$ONLY" ]; then case ",$ONLY," in *",$1,"*) return 0 ;; esac; return 1; fi
  if [ -n "$START_AT" ] && [ "$STARTED" = 0 ]; then
    [ "$1" = "$START_AT" ] || return 1
    STARTED=1
    # Starting at an optional item means the optional part.
    [ "$MODE" = full ] && [ "$c" = optional ] && MODE=optional
  fi
  case "$MODE" in
    full) [ "$c" != optional ] ;;
    *) [ "$c" = "$MODE" ] ;;
  esac
}

# ---------- results ----------
R_ID=(); R_RES=(); R_NOTE=(); R_LOG=()
CUR=""; LOG=/dev/null; OUT=""; RC=0; TIMED_OUT=0; res=PASS; notes=""
APP_PIDS=""; APP_PID=""; APP_LOG=""
SCALE_OUT=""; SCALE_WAS=""; SUDO_COPY=0; INSTALLED=0; SVC_ON=0; SCREENSHOT_MADE=0; HANDS_STARTED=0
MIMEAPPS_KEPT=0; MIMEAPPS_WAS=""; KEEP_TMP=0
START_TS=$(date '+%Y-%m-%d %H:%M'); STAMP="$LOGS/.start"
REPORT="$BASE/smoke-report-$OS-$(date '+%Y-%m-%d').md"

note() { notes="${notes:+$notes; }$*"; }
bad() { res=FAIL; note "$*"; }
skip() { [ "$res" = FAIL ] || res=SKIP; note "$*"; }
record() { # id result note log
  local c=""
  R_ID+=("$1"); R_RES+=("$2"); R_NOTE+=("$3"); R_LOG+=("$4")
  case "$2" in PASS) c="$C_OK" ;; FAIL) c="$C_BAD" ;; esac
  printf '  -> %s: %s%s%s%s\n' "$1" "$c" "$2" "$C_OFF" "${3:+ ($3)}"
  write_report
}

machine_info() {
  uname -srm
  if [ "$OS" = mac ]; then
    sw_vers 2>/dev/null; sysctl -n hw.model 2>/dev/null
  else
    grep '^PRETTY_NAME=' /etc/os-release 2>/dev/null
    echo "session ${XDG_SESSION_TYPE:-?}, desktop ${XDG_CURRENT_DESKTOP:-?}"
    command -v plasmashell >/dev/null 2>&1 && plasmashell --version 2>/dev/null
  fi
}

write_report() {
  local i=0 n=${#R_ID[@]} text
  {
    echo "# v0.4 smoke test report ($OS)"
    echo
    echo "- Started $START_TS, saved $(date '+%Y-%m-%d %H:%M'); mode $MODE${ONLY:+, only $ONLY}${START_AT:+, from $START_AT}"
    echo "- radgo ${GO_REV:-unknown} ($REF)"
    echo "- ${GO_VERSION:-}"
    echo '```'; machine_info; echo '```'
    echo
    echo "| Item | Result | Notes |"
    echo "|---|---|---|"
    while [ "$i" -lt "$n" ]; do
      text=$(printf '%s' "${R_NOTE[$i]}" | tr '\n|' ' /')
      echo "| ${R_ID[$i]}: $(item_field "${R_ID[$i]}" 3) | ${R_RES[$i]} | $text |"
      i=$((i+1))
    done
    i=0
    while [ "$i" -lt "$n" ]; do
      if [ "${R_RES[$i]}" = FAIL ] && [ -s "${R_LOG[$i]}" ]; then
        echo; echo "## FAIL: ${R_ID[$i]}"; echo; echo "Last 40 log lines:"
        echo '```'; tail -n 40 "${R_LOG[$i]}" | cut -c1-400; echo '```'
      fi
      i=$((i+1))
    done
  } > "$REPORT" 2>/dev/null
}

# ---------- running programs ----------
# run DIR CMD...: output to the item's log and $OUT.
run() {
  local d="$1"; shift
  printf '$ (cd %s && %s)\n' "$d" "$*" >> "$LOG"
  ( cd "$d" && "$@" ) 2>&1 | tee -a "$LOG" > "$OUT"
  RC=${PIPESTATUS[0]}
  printf '[exit %s]\n' "$RC" >> "$LOG"
}
# limit SECS CMD...: like run, stopped after SECS seconds (macOS has no timeout(1)).
limit() {
  local secs="$1" p i=0; shift
  printf '$ %s   [limit %ss]\n' "$*" "$secs" >> "$LOG"
  TIMED_OUT=0
  ( cd "$BASE" && exec "$@" ) > "$OUT" 2>&1 </dev/null &
  p=$!
  while kill -0 "$p" 2>/dev/null; do
    if [ "$i" -ge $((secs*5)) ]; then TIMED_OUT=1; kill_tree "$p"; sleep 1; kill -9 "$p" 2>/dev/null; break; fi
    sleep 0.2; i=$((i+1))
  done
  wait "$p" 2>/dev/null; RC=$?
  cat "$OUT" >> "$LOG"
  printf '[exit %s%s]\n' "$RC" "$([ "$TIMED_OUT" = 1 ] && echo ', stopped: no answer in time')" >> "$LOG"
}
has() { grep -qE -- "$1" "$OUT"; }
# helper SECS ARGS...: qa2sys, judged by its RESULT line.
helper() {
  local secs="$1" r; shift
  limit "$secs" "$BIN/qa2sys" "$@"
  r=$(grep '^RESULT ' "$OUT" | tail -n 1)
  if [ "$TIMED_OUT" = 1 ]; then bad "qa2sys $1: no answer in $secs s"; return 1; fi
  case "$r" in
    "RESULT PASS"*) return 0 ;;
    "RESULT NOTRUN"*) skip "${r#RESULT }"; return 1 ;;
    "") bad "qa2sys $1: no RESULT line (exit $RC)"; return 1 ;;
    *) bad "${r#RESULT }"; return 1 ;;
  esac
}
kill_tree() {
  local c
  for c in $(pgrep -P "$1" 2>/dev/null); do kill_tree "$c"; done
  kill "$1" 2>/dev/null
}
alive() { [ -n "$1" ] && kill -0 "$1" 2>/dev/null; }
# app NAME [VAR=VALUE...] [-- ARGS...]: starts a program from $BIN in the background.
app() {
  local name="$1" envs=() args=(); shift
  while [ $# -gt 0 ] && [ "$1" != -- ]; do envs+=("$1"); shift; done
  [ $# -gt 0 ] && shift
  while [ $# -gt 0 ]; do args+=("$1"); shift; done
  APP_PID=""
  build "$name" || { bad "building $name failed"; return 1; }
  APP_LOG="$LOGS/$CUR-$name.log"
  # Temporary files of the apps (charts PDFs, drag files) stay in the work folder.
  ( cd "$WORK" && exec env TMPDIR="$TMP" ${envs[@]+"${envs[@]}"} "$BIN/$name" ${args[@]+"${args[@]}"} ) </dev/null >>"$APP_LOG" 2>&1 &
  APP_PID=$!
  APP_PIDS="$APP_PIDS $APP_PID"
  sleep 2
  if ! alive "$APP_PID"; then
    cat "$APP_LOG" >> "$LOG"
    if grep -q '^RESULT NOTRUN' "$APP_LOG"; then skip "$(sed -n 's/^RESULT NOTRUN //p' "$APP_LOG")"
    else bad "$name ended right after its start: $(tail -n 1 "$APP_LOG")"; fi
    return 1
  fi
}
stop_apps() {
  local p
  for p in $APP_PIDS; do alive "$p" && kill_tree "$p"; done
  for p in $APP_PIDS; do
    alive "$p" && { sleep 1; kill -9 "$p" 2>/dev/null; }
    wait "$p" 2>/dev/null
  done
  APP_PIDS=""; APP_PID=""
}
# check_logs: a panic in an app's log is a failure, whatever the answer was.
check_logs() {
  local f
  for f in "$LOGS/$CUR"-*.log; do
    [ -f "$f" ] || continue
    if grep -qE '^(panic:|fatal error:)|SIGSEGV' "$f"; then
      cat "$f" >> "$LOG"; bad "crash text in $(basename "$f")"
    fi
  done
}
open_file() { if [ "$OS" = mac ]; then open "$1"; else xdg-open "$1"; fi >/dev/null 2>&1 & }
to_clip() { if [ "$OS" = mac ]; then LC_ALL=en_US.UTF-8 pbcopy; else wl-copy; fi 2>/dev/null; }

BUILT=" "
build() { # name
  local dir="$REPO" pkg
  case "$BUILT" in *" $1 "*) return 0 ;; esac
  case "$1" in
    qa2sys|qasvc) dir="$REPO/testing/helpers/$1"; pkg=. ;;
    macprint) build_macprint; return ;;
    clidemo) pkg=./radlib/internal/clidemo ;;
    notes) pkg=./radui/apps/notes ;;
    mailsmoke) pkg=./radlib/net/mailsubmit/internal/mailsmoke ;;
    davcheck) pkg=./radlib/net/webdav/internal/davcheck ;;
    *) pkg="./radui/examples/$1" ;;
  esac
  ( cd "$dir" && go build -o "$BIN/$1" "$pkg" ) >> "$LOGS/build.log" 2>&1 ||
    { echo "building $1 failed:"; tail -n 5 "$LOGS/build.log"; return 1; }
  BUILT="$BUILT$1 "
}

# ---------- questions ----------
read_tty() { read -r "$@" </dev/tty || { echo; echo "No terminal to read an answer from."; exit 1; }; }
# ask: one answer for the item.
ask() {
  local a w
  while :; do
    printf '%sAll good? y, or what was off (step numbers or a few words), or s to skip:%s ' "$C_ASK" "$C_OFF"
    read_tty a
    case "$a" in
      [yY]|[yY]es) return ;;
      [sS]|[sS]kip) skip "skipped"; return ;;
      ""|[!0-9]) continue ;;
      *[!0-9\ ,]*) bad "$a"; return ;;
      *) printf 'What did you see at %s? ' "$a"; read_tty w; bad "step $a: $w"; return ;;
    esac
  done
}
ask_line() { printf '%s%s%s ' "$C_ASK" "$1" "$C_OFF"; read_tty ANSWER; } # sets ANSWER

# ---------- setup and cleanup ----------
setup() {
  local commit
  export GOPRIVATE=git.radon.win GOTOOLCHAIN="${RADTEST_GOTOOLCHAIN:-auto}" CGO_ENABLED=0
  export GOPATH="$BASE/go" GOCACHE="$BASE/go/cache" GOTMPDIR="$TMP" GOFLAGS=-modcacherw
  export GOMODCACHE="$BASE/go/pkg/mod"
  unset GOARCH GOOS GODEBUG
  command -v go >/dev/null 2>&1 || { echo "ERROR: go is not installed (see the start of $KIT_NAME)."; exit 1; }
  command -v git >/dev/null 2>&1 || { echo "ERROR: git is not installed."; exit 1; }
  if [ "$OS" = mac ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" != 1 ]; then
    echo "This kit is for Apple silicon Macs."; exit 2
  fi
  if [ "$OS" = fedora ] && [ -z "${RADTEST_ANYWAY:-}" ]; then
    if [ -z "${WAYLAND_DISPLAY:-}" ]; then
      echo "Run this in a terminal inside the Plasma Wayland session."; exit 2
    fi
    export RADUI_BACKEND=wayland   # never fall back to X11 unseen
  fi
  if [ "$MODE" != auto ] && ! ( : </dev/tty ) 2>/dev/null; then
    echo "There is no terminal for questions. Use --auto-only."; exit 2
  fi
  if alive "$(cat "$BASE/running" 2>/dev/null)"; then echo "The runner is already running (process $(cat "$BASE/running"))."; exit 2; fi
  mkdir -p "$LOGS" "$BIN" "$TMP" "$WORK" || exit 1
  echo $$ > "$BASE/running"
  rm -f "${LOGS:?}"/*.log
  # The checkout below may be the one this file lives in: keep a copy of the texts.
  cp "$MD" "$TMP/$KIT_NAME" && MD="$TMP/$KIT_NAME"
  OUT=$(mktemp "$TMP/out.XXXXXX"); : > "$STAMP"

  if [ -d "$REPO/.git" ]; then
    git -C "$REPO" fetch -q --prune --tags origin || {
      echo "ERROR: git fetch failed. If git says \"would clobber existing tag\", the copy in"
      echo "$REPO is older than Dec 23, when the copy on GitHub got new history."
      echo "Rename or remove that folder and run this again: it gets a fresh one."; exit 1; }
  else
    git clone -q "$URL" "$REPO" || { echo "ERROR: git clone failed"; exit 1; }
  fi
  commit=$(git -C "$REPO" rev-parse -q --verify "origin/$REF^{commit}" || git -C "$REPO" rev-parse -q --verify "$REF^{commit}")
  [ -n "$commit" ] || { echo "ERROR: no branch, tag or commit $REF"; exit 1; }
  git -C "$REPO" checkout -q --detach "$commit" || { echo "ERROR: cannot check out $REF (local changes in $REPO?)"; exit 1; }
  GO_REV=$commit
  GO_VERSION=$(cd "$REPO" && go version) || exit 1
  echo "Testing radgo $commit ($REF) with $GO_VERSION"
  echo "Work folder: $BASE"
}

build_macprint() { # testing/helpers/macprint.go, built inside radui for a moment
  local d="$UI/zz_macprint" rc=0
  mkdir -p "$d" && sed '/^\/\/go:build ignore$/d' "$REPO/testing/helpers/macprint.go" > "$d/main.go" &&
    ( cd "$d" && go build -o "$BIN/macprint" . ) >> "$LOGS/build.log" 2>&1 || rc=1
  rm -rf "${d:?}"
  [ "$rc" = 0 ] || { echo "building macprint failed:"; tail -n 5 "$LOGS/build.log"; return 1; }
  BUILT="${BUILT}macprint "
}
prebuild() { # what the wanted items need, so that you do not wait between items
  local id list="" pictures=0 office=0
  for id in $RUN; do
    case "$id" in
      macdrag|dragdrop|gallery|emoji|dialogs|monitor2) list="$list widgets" ;;
      smalltext) list="$list widgets" ;;
      fixes) list="$list widgets charts" ;;
      screenreader) list="$list widgets composer" ;;
      charts|composer|dock|terminal) list="$list $id" ;;
      typing|paste) list="$list composer" ;;
      printpanel) list="$list macprint" ;;
      ime) list="$list composer"; [ "$OS" = mac ] && list="$list terminal" ;;
      cli|shells) list="$list clidemo" ;;
      nowplaying|screenshot|install|elevate) list="$list qa2sys" ;;
      reload) list="$list qasvc" ;;
      lsp) list="$list lspedit" ;;
      msoffice) office=1 ;;
    esac
  done
  echo "Building the programs (5 to 10 minutes the first time) ..."
  # An item whose program does not build says so by itself.
  for id in $list; do build "$id"; done
  [ "$office" = 1 ] && make_office
}

kscreen() { # "name scale" of the main screen
  kscreen-doctor -j 2>/dev/null | python3 -c 'import json,sys
on=[o for o in json.load(sys.stdin).get("outputs",[]) if o.get("enabled")]
p=[o for o in on if o.get("priority")==1 or o.get("primary") is True]
for o in (p or on)[:1]: print(o["name"], o.get("scale",1))' 2>/dev/null
}
scale_up() { # 125% for the items for you, when the screen is at 100%
  local s; s=$(kscreen)
  case "${s#* }" in 1|1.0) ;; *) return ;; esac
  echo "Setting the screen to 125%. The screen may flicker."
  SCALE_OUT=${s%% *}; SCALE_WAS=${s#* }
  kscreen-doctor "output.$SCALE_OUT.scale.1.25" >/dev/null 2>&1; sleep 2
}
scale_back() {
  [ -n "$SCALE_OUT" ] || return
  kscreen-doctor "output.$SCALE_OUT.scale.$SCALE_WAS" >/dev/null 2>&1
  SCALE_OUT=""
}
config_dir() { if [ "$OS" = mac ]; then echo "${HOME:?}/Library/Application Support"; else echo "${XDG_CONFIG_HOME:-${HOME:?}/.config}"; fi; }
cache_dir() { if [ "$OS" = mac ]; then echo "${HOME:?}/Library/Caches"; else echo "${XDG_CACHE_HOME:-${HOME:?}/.cache}"; fi; }
remove_dock_layout() {
  local d; d="$(config_dir)/radgo-dock-example"
  rm -f "${d:?}/layout.toml"; rmdir "$d" 2>/dev/null
}
remove_app_files() { # what the examples themselves keep in your settings and cache folders
  local d; d=$(cache_dir)
  remove_dock_layout
  rm -f "${d:?}/clidemo_history"
}
remove_service() {
  [ -x "$BIN/qasvc" ] || return
  "$BIN/qasvc" uninstall >> "$LOG" 2>&1
  [ "$OS" = mac ] && rm -f "${HOME:?}/Library/Logs/$SVC.log"
  SVC_ON=0
}
remove_root_copy() {
  [ "$SUDO_COPY" = 1 ] || return
  sudo rm -f /usr/local/bin/qa2sys && SUDO_COPY=0
}
# disk_leftovers: folders of testing/runners/filesync-disks-mac.sh made in this run
disk_leftovers() { [ "$OS" = mac ] && [ -n "$STAMP" ] && find /tmp/ -maxdepth 1 -name 'fsdisks.*' -newer "$STAMP" 2>/dev/null; }
remove_disks() {
  local d m
  for d in $(disk_leftovers); do
    for m in "$d"/*/; do [ -d "$m" ] && hdiutil detach -force "${m%/}" >/dev/null 2>&1; done
    case "$d" in /tmp/fsdisks.*) rm -rf "${d:?}" ;; esac
  done
  rm -f "${REPO:?}"/fs-*.log
}
cleanup() {
  stop_apps
  remove_disks
  scale_back
  [ "$SVC_ON" = 1 ] && remove_service
  undo_install
  remove_root_copy
  [ "$HANDS_STARTED" = 1 ] && remove_app_files
  [ "$SCREENSHOT_MADE" = 1 ] && rm -rf "${SHOTS:?}"
  rm -rf "${BASE:?}/files"
  [ "$KEEP_TMP" = 1 ] || rm -rf "${BASE:?}/tmp"
  rm -f "${BASE:?}/running"
}
on_int() {
  trap - INT
  echo; echo "Stopped. Cleaning up and writing the report of what was done."
  # Uninstall and compare now, so that the report has the result.
  undo_install
  if [ -n "$CUR" ] && ! in_list "$CUR" "${R_ID[*]:-}"; then
    if [ "$CUR" = install ] && [ "$res" = FAIL ]; then record "$CUR" FAIL "stopped here; $notes" "$LOG"
    else record "$CUR" "NOT RUN" "stopped here" "$LOG"; fi
  fi
  write_report
  echo "Report: $REPORT"
  exit 130
}

# ---------- items for you ----------
do_gallery() { app widgets && ask; }
do_emoji() { app widgets && ask; }
do_dialogs() { app widgets && ask; }

clip_html() { # the clipboard's HTML
  if [ "$OS" = mac ]; then
    osascript -e 'the clipboard as «class HTML»' 2>/dev/null | sed -e 's/^«data HTML//' -e 's/»$//' | xxd -r -p
  else
    wl-paste -t text/html 2>/dev/null
  fi
}
do_composer() {
  html_page "$WORK/paste.html"
  open_file "$WORK/paste.html"
  app composer || return
  ask
  [ "$res" = SKIP ] && return
  clip_html > "$OUT"; cat "$OUT" >> "$LOG"
  if grep -qiE '<(b|strong)[ >]|font-weight' "$OUT" && grep -q 'example.com' "$OUT"; then
    note "copied HTML has the bold text and the link"
  else
    bad "after copying all, the clipboard's HTML has no bold text or no link (or something else was copied since)"
  fi
}
do_dock() {
  local n=0 first
  remove_dock_layout
  app dock || return
  first=$APP_PID
  # Start it again when it is closed; the question below waits for you meanwhile.
  ( while kill -0 "$first" 2>/dev/null; do sleep 1; n=$((n+1)); [ "$n" -gt 1800 ] && exit; done
    cd "$WORK" && exec env TMPDIR="$TMP" "$BIN/dock" ) </dev/null >>"$APP_LOG" 2>&1 &
  APP_PIDS="$! $APP_PIDS"
  ask
  [ "$res" = SKIP ] || [ -f "$(config_dir)/radgo-dock-example/layout.toml" ] || bad "no saved layout file (was the window closed?)"
}
long_line() { # 260 numbered words on the clipboard
  local i=0 t=""
  while [ "$i" -lt 260 ]; do t="$t$(printf 'word%03d ' "$i")"; i=$((i+1)); done
  printf '%s' "$t" | to_clip || note "could not fill the clipboard"
}
do_terminal() {
  printf '┌─┬─┐\n│ │ │\n└─┴─┘\n' > "$WORK/frame.txt"
  long_line
  app terminal HISTFILE=/dev/null && ask
}
do_cli() {
  build clidemo || { bad "building clidemo failed"; return; }
  printf 'héllo 日本 👍🏽 🇺🇸' | to_clip || note "could not fill the clipboard"
  ( cd "$WORK" && "$BIN/clidemo" repl ) </dev/tty >/dev/tty 2>/dev/tty || note "clidemo repl: exit $?"
  ( cd "$WORK" && "$BIN/clidemo" fetch --fake 3 ) </dev/tty >/dev/tty 2>/dev/tty || bad "clidemo fetch: exit $?"
  ask
}

np_check() { # the commands the fake player got
  local w
  for w in "$@"; do grep -qE "^[0-9:.]+ $w" "$APP_LOG" || bad "no '$w' command arrived"; done
}
np_counts() { # playerctl's position moves on between the player's own reports, which come every 5 s
  local name i=0 last="" now
  command -v playerctl >/dev/null 2>&1 || { note "position not checked: playerctl is not installed"; return; }
  name=$(playerctl -l 2>/dev/null | grep -m1 qa2sys)
  [ -n "$name" ] || { bad "playerctl does not list the player"; return; }
  echo "Checking the position for 5 seconds: do not press anything yet."
  while [ "$i" -lt 5 ]; do
    now=$(playerctl -p "$name" position 2>>"$LOG" | tr , .)
    echo "playerctl position: $now" >> "$LOG"
    if [ "$i" -gt 0 ] && ! LC_ALL=C awk -v a="$last" -v b="$now" 'BEGIN{exit !(b-a > 0.5 && b-a < 3)}'; then
      # A line that starts with a time is a command the player got.
      if grep -qE '^[0-9]+:[0-9]+:' "$APP_LOG"; then note "position not checked: the player got a command meanwhile"
      else bad "playerctl position stood still or jumped: $last, then $now a second later"; fi
      return
    fi
    last=$now; i=$((i+1)); sleep 1
  done
  note "playerctl position keeps counting"
}
do_nowplaying() {
  local sound="" i=0
  app qa2sys -- nowplaying || return
  [ "$OS" = fedora ] && np_counts
  ask
  if [ "$OS" = mac ] && [ "$res" = FAIL ]; then
    ask_line "macOS may want a program that plays sound. Try once more with a sound looping? y or n:"
    if [ "$ANSWER" = y ]; then
      ( while :; do afplay /System/Library/Sounds/Submarine.aiff; done ) >/dev/null 2>&1 &
      sound=$!; APP_PIDS="$APP_PIDS $sound"
      ask_line "Better with the sound? y, or what you see:"
      note "with a sound playing: $ANSWER"
      kill_tree "$sound"
    fi
  fi
  if [ "$res" != SKIP ]; then
    np_check pause play next previous
    [ "$OS" = mac ] && np_check position
  fi
  kill -INT "$APP_PID" 2>/dev/null
  while alive "$APP_PID" && [ "$i" -lt 25 ]; do sleep 0.2; i=$((i+1)); done
  cat "$APP_LOG" >> "$LOG"
  grep -q '^closed: <nil>' "$APP_LOG" || bad "the player did not close cleanly"
  [ "$res" = SKIP ] && return
  ask_line "Is its entry gone from the media controls? y or n:"
  case "$ANSWER" in [nN]*) bad "the entry stayed after the player ended" ;; esac
}
shot() { # qa2sys screenshot ARGS: opens the picture; notes and removes the portal's own file
  local png left
  SCREENSHOT_MADE=1
  helper 150 screenshot "$@" || return 1
  grep -E '^image ' "$OUT"
  png=$(sed -n 's/^RESULT PASS .*: wrote //p' "$OUT")
  left=$(sed -n "s/^the portal's file (left in place): //p" "$OUT")
  if [ -n "$left" ]; then
    note "portal file in $(dirname "$left")"
    [ -n "$(find "$left" -newer "$STAMP" 2>/dev/null)" ] && rm -f "${left:?}"
  fi
  [ -n "$png" ] && open_file "$png"
  return 0
}
do_screenshot() {
  build qa2sys || { bad "building qa2sys failed"; return; }
  shot screen; sleep 2
  echo "Step 2: choose a window."; shot pick
  echo '<!doctype html><title>Red</title><body style="background:#f00;margin:0">' > "$WORK/red.html"
  open_file "$WORK/red.html"; sleep 3
  echo "Then click the red page."
  if helper 150 screenshot color; then
    if has 'color (1\.000|0\.9[5-9].) 0\.0.. 0\.0..'; then note "red read as $(sed -n 's/^RESULT PASS color //p' "$OUT")"
    else bad "red was read as: $(tail -n 1 "$OUT")"; fi
  fi
  ask
}


svc() { limit 60 "$BIN/qasvc" "$@"; }
svc_pid() { svc query; sed -n 's/^state=running pid=\([0-9]*\).*/\1/p' "$OUT"; }
svc_wait() { # OLDPID SECS: waits for a running service with another pid; sets PID
  local i=0
  while [ "$i" -lt "$2" ]; do
    PID=$(svc_pid); [ -n "$PID" ] && [ "$PID" != 0 ] && [ "$PID" != "$1" ] && return 0
    sleep 1; i=$((i+1))
  done
  return 1
}
svc_up() { # install and start
  build qasvc || { bad "building qasvc failed"; return 1; }
  SVC_ON=1
  svc install; [ "$RC" = 0 ] || { bad "install: $(tail -n 1 "$OUT")"; return 1; }
  svc start; [ "$RC" = 0 ] || { bad "start: $(tail -n 1 "$OUT")"; return 1; }
  svc_wait 0 10 || { bad "not running 10 s after start"; return 1; }
}

do_install() {
  local app="" f
  build qa2sys || { bad "building qa2sys failed"; return; }
  if [ "$OS" = mac ]; then
    for f in /Applications/qa2sys.app "$HOME/Applications/qa2sys.app"; do
      [ -e "$f" ] && { skip "$f is there already"; return; }
    done
    helper 60 install make-bundle "$WORK" || return
    INSTALLED=1
    limit 120 "$WORK/qa2sys.app/Contents/MacOS/qa2sys" install
    app=$(sed -n 's/^installed in: //p' "$OUT")
    if ! has '^RESULT PASS' || [ ! -d "$app" ]; then
      bad "install: $(tail -n 1 "$OUT")"
      # The app may have moved before the failure: take it away again.
      limit 60 "$BIN/qa2sys" uninstall
      for f in /Applications/qa2sys.app "$HOME/Applications/qa2sys.app"; do [ -e "$f" ] && bad "$f is still there"; done
      INSTALLED=0; return
    fi
    note "installed in $app"
    [ -e "$WORK/qa2sys.app" ] && bad "the downloaded app is still in its old place"
    limit 60 "$app/Contents/MacOS/qa2sys" install status
    has '^running installed copy: yes' || bad "install status does not say it runs from the installed copy"
    has "^opens .qa2 files: $APPID" || bad "macOS does not open .qa2 files with it: $(grep '^opens' "$OUT")"
    limit 120 "$app/Contents/MacOS/qa2sys" uninstall
    if has '^RESULT PASS uninstall'; then INSTALLED=0; else bad "uninstall: $(tail -n 1 "$OUT")"; fi
    [ -e "$app" ] && bad "$app is still there"
    note "qa2sys.app is in your Trash"
    return
  fi
  for f in "$HOME/.local/bin/qa2sys" "$HOME/.local/share/$APPID"; do
    [ -e "$f" ] && { skip "$f is there already"; return; }
  done
  keep_mimeapps || { skip "could not copy your mimeapps.list, so nothing was installed"; return; }
  INSTALLED=1
  helper 120 install -command qa2sys || { undo_install; return; }
  limit 60 "$HOME/.local/bin/qa2sys" install status
  has '^running installed copy: yes' || bad "install status does not say it runs from the installed copy"
  limit 120 "$HOME/.local/bin/qa2sys" uninstall
  if has '^RESULT PASS uninstall'; then INSTALLED=0; else bad "uninstall: $(tail -n 1 "$OUT")"; fi
  f=$(find "$HOME/.local/bin/qa2sys" "$HOME/.local/share/$APPID" "$HOME/.local/share/applications" "$HOME/.local/share/icons" -name '*qa2sys*' 2>/dev/null | head -n 3 | tr '\n' ' ')
  if [ -n "$f" ]; then bad "left after uninstall: $f"; else note "nothing left after uninstall"; fi
  check_desktop_lists
}
# The install items also look inside the files other programs share.
# keep_mimeapps copies your mimeapps.list before the install (and only
# reads it); check_mimeapps compares it afterwards. The file is private:
# neither its lines nor a diff go into the log or the report.
mimeapps_state() { # FILE: what it is, apart from its contents
  if [ -L "$1" ]; then printf 'a link to %s, ending at %s' "$(readlink "$1")" "$(readlink -f "$1")"
  elif [ -e "$1" ]; then printf 'a file'
  else printf 'absent'; fi
  [ ! -e "$1" ] || printf ', mode %s' "$(stat -Lc %a "$1")"
}
keep_mimeapps() { # fails when there is no copy to compare with
  local f
  rm -f "${TMP:?}/mimeapps.before"
  f="$(config_dir)/mimeapps.list"
  MIMEAPPS_WAS=$(mimeapps_state "$f")
  [ ! -e "$f" ] || cp "$f" "$TMP/mimeapps.before" 2>>"$LOG" || return 1
  MIMEAPPS_KEPT=1
}
check_mimeapps() {
  local list now kept same=1
  [ "$MIMEAPPS_KEPT" = 1 ] || return 0
  MIMEAPPS_KEPT=0
  list="$(config_dir)/mimeapps.list"
  now=$(mimeapps_state "$list")
  if [ "$now" != "$MIMEAPPS_WAS" ]; then
    same=0; bad "$list was $MIMEAPPS_WAS before the install and is now $now"
  fi
  [ -e "$TMP/mimeapps.before" ] || { [ "$same" = 0 ] || note "mimeapps.list is as before"; return 0; }
  cmp -s "$TMP/mimeapps.before" "$list" || { same=0; bad "the contents of $list differ from before the install"; }
  if [ "$same" = 1 ]; then note "mimeapps.list is as before"; return 0; fi
  # The copy in the work folder goes away with the run: keep one.
  kept="$LOGS/mimeapps.before-$(date '+%Y-%m-%d-%H%M%S')"
  cp -p "$TMP/mimeapps.before" "$kept" 2>>"$LOG" || { kept="$TMP/mimeapps.before"; KEEP_TMP=1; }
  note "the earlier file is saved in $kept"
  echo "Your mimeapps.list changed. Before the install: $kept  Now: $list"
}
check_desktop_lists() {
  local cache
  cache="${XDG_DATA_HOME:-${HOME:?}/.local/share}/applications/mimeinfo.cache"
  check_mimeapps
  if grep -qF -- "$APPID.desktop" "$cache" 2>/dev/null; then bad "$cache still lists $APPID.desktop"; fi
}
# undo_install: for an install that did not reach its own uninstall.
undo_install() {
  [ "$INSTALLED" = 1 ] && "$BIN/qa2sys" uninstall >/dev/null 2>&1
  INSTALLED=0
  check_mimeapps
}

root_process() { [ -n "$1" ] && [ "$(ps -o user= -p "$1" 2>/dev/null | tr -d ' ')" = root ]; }
wait_line() { # PID FILE REGEX SECS: waits for a line of a program in the background
  local i=0
  while alive "$1" && ! grep -qE -- "$3" "$2" && [ "$i" -lt $(($4*2)) ]; do sleep 0.5; i=$((i+1)); done
  grep -qE -- "$3" "$2"
}
do_elevate() {
  local t=/usr/local/bin/qa2sys i=0 p stay helper log="$LOGS/elevate-sleep.log" slog="$LOGS/elevate-stay.log"
  build qa2sys || { bad "building qa2sys failed"; return; }
  limit 30 "$BIN/qa2sys" elevate whoami
  if has '^refused: helper is in a location the user can change'; then note "refused from the work folder"; else bad "from the work folder: $(tail -n 1 "$OUT")"; fi
  [ -e "$t" ] && { skip "$t is there already"; return; }
  echo "sudo asks for your password to copy the helper to $t:"
  sudo install -m755 "$BIN/qa2sys" "$t" || { skip "could not copy the helper with sudo"; return; }
  SUDO_COPY=1

  echo "First dialog: type your password."
  "$t" elevate whoami -stay </dev/null > "$slog" 2>&1 &
  stay=$!; APP_PIDS="$APP_PIDS $stay"
  if wait_line "$stay" "$slog" '^waiting ' 120 && grep -q '^uid 0$' "$slog" && grep -q '^elevated: yes' "$slog"; then note "whoami: uid 0"
  else bad "first dialog: $(tail -n 1 "$slog")"; fi
  grep -q "^asked by: uid $(id -u)\$" "$slog" || bad "the helper does not name you (uid $(id -u)) as the caller: $(grep '^asked by' "$slog")"

  echo "Second dialog: press Cancel."
  limit 120 "$t" elevate whoami
  if has '^canceled'; then note "Cancel is reported"; else bad "second dialog: $(tail -n 1 "$OUT")"; fi

  echo "Third dialog: type your password."
  "$t" elevate sleep 60 </dev/null > "$log" 2>&1 &
  p=$!; APP_PIDS="$APP_PIDS $p"
  wait_line "$p" "$log" '^waiting: ' 120
  helper=$(sed -n 's/^waiting: the helper (process \([0-9]*\)).*/\1/p' "$log")
  if ! root_process "$helper"; then bad "third dialog: no root helper is running: $(tail -n 1 "$log")"
  else
    # Not Ctrl+C's signal: bash starts background programs with it ignored.
    kill "$p" 2>/dev/null
    while root_process "$helper" && [ "$i" -lt 20 ]; do sleep 0.5; i=$((i+1)); done
    if root_process "$helper"; then bad "the root helper still runs 10 s after its caller ended"; else note "the root helper ended with its caller"; fi
  fi
  ask

  if [ "$res" != SKIP ] && grep -q '^waiting ' "$slog"; then
    alive "$stay" && echo "Waiting until the first helper ends by itself (2 minutes after the first dialog) ..."
    if wait_line "$stay" "$slog" '^RESULT ' 150 && grep -q '^the helper has ended' "$slog" && grep -q '^RESULT PASS' "$slog"; then note "an idle helper ends by itself"
    else bad "idle helper: $(tail -n 1 "$slog")"; fi
  fi
  cat "$slog" "$log" >> "$LOG"
  remove_root_copy
}

make_office() {
  mkdir -p "$WORK/office"
  ( cd "$REPO" && go test -count=1 -run TestSmokeFiles ./radlib/doc/docx ./radlib/doc/xlsx ./radlib/doc/odf -args -smokedir="$WORK/office" ) > "$LOGS/make-office.txt" 2>&1
}
html_page() { # FILE: formatted text to copy into the composer
  cat > "$1" <<'HTML'
<!doctype html><meta charset="utf-8"><title>Copy this page</title>
<h2>A heading</h2>
<p>Some <b>bold</b>, <i>italic</i> and <s>struck</s> words, a mispeled one, <a href="https://example.com/">a link</a> and <span style="color:red;font-family:cursive">red words in an odd font</span>.</p>
<ul><li>first</li><li>second</li></ul>
<script>document.title="Copy this page"</script>
HTML
}
do_screenreader() {
  html_page "$WORK/page.html"
  open_file "$WORK/page.html"
  app widgets && app composer && ask
}

# ---------- 0.4 items ----------
do_macdrag() {
  local d="$WORK/drag"
  mkdir -p "$d"
  app widgets || return
  open_file "$d"
  ask
  [ "$res" = SKIP ] && return
  if [ -f "$d/radui-drag.txt" ]; then note "radui-drag.txt arrived"; else bad "radui-drag.txt is not in the folder"; fi
  if [ -f "$d/image.png" ]; then note "image.png arrived"; else bad "image.png is not in the folder"; fi
}
do_charts() {
  if [ "$OS" = fedora ]; then app charts LC_ALL=de_DE.UTF-8; else app charts; fi && ask
}
do_dragdrop() {
  local d="$WORK/drag"
  mkdir -p "$d"; echo "drop me" > "$d/drop-me.txt"
  app widgets || return
  open_file "$d"
  ask
  [ "$res" = SKIP ] && return
  if [ -f "$d/radui-drag.txt" ]; then note "radui-drag.txt arrived"; else bad "radui-drag.txt is not in the folder"; fi
}
do_fixes() { app widgets && app charts && ask; }
do_typing() { app composer && ask; }
do_paste() { app composer && ask; }
words_file() {
  cat > "$1" <<'TXT'
The quick brown fox jumps over the lazy dog 0123456789
Illinois, minimum, rhythm: il1| O0 rn m
TXT
}
do_smalltext() {
  words_file "$WORK/words.txt"
  app widgets || return
  if [ "$OS" = mac ]; then
    open -e "$WORK/words.txt"
  else
    command -v kdialog >/dev/null 2>&1 || { skip "kdialog is not installed"; return; }
    kdialog --msgbox "$(cat "$WORK/words.txt")" >/dev/null 2>&1 &
    APP_PIDS="$APP_PIDS $!"
  fi
  ask
}
do_printpanel() {
  app macprint || return
  ask
  cat "$APP_LOG" >> "$LOG"
  if grep -q '^print: ' "$APP_LOG"; then
    note "$(grep '^print: ' "$APP_LOG" | tail -n 1)"
    [ "$res" = SKIP ] || awk '/^print: /{k=0} /^window.KeyEvent/{k=1} END{exit !k}' "$APP_LOG" || bad "no key reached the window after the panel closed"
  elif [ "$res" != SKIP ]; then note "the print panel never closed"; fi
}
do_listen() {
  echo "Listen. Each step says what you should hear."
  ( cd "$LIB" && env RADLIB_SOUND_LIVE=ear go test -count=1 -timeout 5m -v -run '^TestEar$' ./sys/sound ) </dev/null 2>&1 | tee -a "$LOG" > /dev/tty
  if ! grep -q -- '^--- PASS: TestEar' "$LOG"; then bad "the sound test did not pass"; fi
  ask
}

# ---------- 0.4 automatic items ----------
fs_bench() {
  run "$REPO" env CGO_ENABLED=0 TMPDIR="$TMP" go test -run '^$' -bench FirstSync ./radlib/storage/filesync
  [ "$RC" = 0 ] || bad "speed test: exit $RC"
  note "$(grep '^Benchmark' "$OUT" | awk '{print $1" "$3" "$4}' | tr '\n' ' ')"
}
do_filesync() {
  local d f n=0
  gotest "$REPO" env CGO_ENABLED=0 TMPDIR="$TMP" go test -count=1 -v -timeout 15m ./radlib/storage/filesync
  count_tests
  if [ "$OS" = mac ]; then
    passed TestSidecarsHere
    echo "Now the test disks (HFS+, case-sensitive APFS, exFAT, FAT32) ..."
    run "$REPO" bash testing/runners/filesync-disks-mac.sh
    d=$(sed -n 's/.*test files: //p' "$OUT")
    for f in "$REPO"/fs-*.log; do
      [ -f "$f" ] || continue
      n=$((n+1))
      grep -q -- '^--- PASS: TestSidecarsHere ' "$f" || bad "TestSidecarsHere did not pass on $(basename "$f" .log)"
      grep -E -- '^--- FAIL' "$f" >> "$LOG"
      mv "$f" "$LOGS/filesync-$(basename "$f")"
    done
    [ "$n" = 4 ] || bad "only $n of 4 test disks ran"
    n=$(grep -c '^== .*: exit 0,' "$OUT"); [ "$n" = 4 ] || bad "tests failed on $((4-n)) of the test disks"
    case "$d" in /tmp/fsdisks.*) rm -rf "${d:?}" ;; esac
  fi
  fs_bench
}
do_usbstick() {
  local d
  ask_line "Path of the stick or network folder (Return to skip):"
  [ -n "$ANSWER" ] || { skip "no stick"; return; }
  [ -d "$ANSWER" ] || { skip "$ANSWER is not a folder"; return; }
  d="$ANSWER/radgo-fstest"
  [ -e "$d" ] && { skip "$d is there already"; return; }
  mkdir "$d" || { skip "cannot write there"; return; }
  run "$REPO" env CGO_ENABLED=0 go test -c -o "$BIN/fstest" ./radlib/storage/filesync
  [ "$RC" = 0 ] || { bad "building the tests failed"; rmdir "$d"; return; }
  echo "Testing on $ANSWER, a few minutes ..."
  gotest "$d" env TMPDIR="$d" "$BIN/fstest" -test.v -test.short -test.count=1 -test.timeout=15m -test.run 'TestReal|TestSync|TestSpelling|TestOldVersions|TestKill'
  count_tests
  rm -rf "${d:?}"
}
svc_log_count() {
  if [ "$OS" = mac ]; then grep -c 'qasvc reload' "$HOME/Library/Logs/$SVC.log" 2>/dev/null
  else journalctl --user -u "$SVC" --since "$SVC_SINCE" 2>/dev/null | grep -c 'qasvc reload'; fi
}
do_reload() {
  local old n
  [ "$OS" = mac ] && rm -f "${HOME:?}/Library/Logs/$SVC.log"
  SVC_SINCE=$(date '+%Y-%m-%d %H:%M:%S')
  svc_up || return
  old=$PID
  svc reload; [ "$RC" = 0 ] || bad "reload: $(tail -n 1 "$OUT")"
  sleep 2
  n=$(svc_log_count); [ "${n:-0}" -ge 1 ] || bad "the service did not log 'qasvc reload'"
  if [ "$OS" = fedora ]; then
    limit 20 systemctl --user reload "$SVC"; [ "$RC" = 0 ] || bad "systemctl reload: $(tail -n 1 "$OUT")"
    sleep 2
    n=$(svc_log_count); [ "${n:-0}" -ge 2 ] || bad "systemctl reload was not logged"
  fi
  [ "$(svc_pid)" = "$old" ] || bad "the process changed with a reload"
  svc stop; [ "$RC" = 0 ] || bad "stop: $(tail -n 1 "$OUT")"
  svc reload; has 'not running' || bad "reload of a stopped service: $(tail -n 1 "$OUT")"
  svc uninstall; [ "$RC" = 0 ] || bad "uninstall: $(tail -n 1 "$OUT")"
  svc reload; has 'not installed' || bad "reload of a removed service: $(tail -n 1 "$OUT")"
  remove_service
  [ "$res" = PASS ] && note "reload works, same process"
}
do_zshresize() {
  command -v zsh >/dev/null 2>&1 || { skip "no zsh"; return; }
  gotest "$UI" go test -count=20 -timeout 15m -v -run '^TestViewResizeShellPrompt$/^zsh2$/^tall$' ./widget/terminal
  grep -q -- '--- PASS: TestViewResizeShellPrompt/zsh2/tall/' "$OUT" || bad "the zsh2/tall test did not run"
  note "$(grep -c -- '--- PASS: TestViewResizeShellPrompt/zsh2/tall/' "$OUT") of 60 runs passed"
}
do_termtests() {
  gotest "$UI" go test -count=3 -timeout 15m -v -run '^Test(ViewTallLine.*|ViewResizeLineTallerThanBoth|ViewResizeShellPrompt)$' ./widget/terminal
  count_tests
}
do_sound() {
  gotest "$LIB" env RADLIB_SOUND_LIVE=1 go test -count=1 -v -timeout 5m -run '^TestLive$' ./sys/sound
  passed TestLive
  note "$(grep -iE 'position call|longest' "$OUT" | head -n 2 | sed 's/^ *//' | tr '\n' ' ')"
}

# ---------- automatic items ----------
# gotest DIR ARGS...: go test -v; failed tests are listed in the notes.
gotest() {
  local d="$1" f; shift
  run "$d" "$@"
  f=$(grep -oE -- '^ *--- FAIL: [^ ]+' "$OUT" | awk '{print $3}' | sort -u | tr '\n' ' ')
  if [ -n "$f" ]; then bad "failed: $f"
  elif [ "$RC" != 0 ]; then bad "go test exit $RC"; fi
}
passed() { # NAMES...: each must have a PASS line (a skip is a failure here)
  local t
  for t in "$@"; do grep -qE -- "^ *--- PASS: $t " "$OUT" || bad "$t did not pass"; done
}
count_tests() { note "$(grep -c -- '^--- PASS' "$OUT") passed, $(grep -c -- '^--- SKIP' "$OUT") skipped"; }

do_e2e() {
  local wd="${WAYLAND_DISPLAY:-}"
  echo "Small windows open and close by themselves. Leave the keyboard and mouse alone."
  if [ "$OS" = mac ]; then
    gotest "$UI" env RADUI_E2E=1 go test -count=1 -timeout 10m -v -run 'E2E$' ./window
    passed TestCocoaOwnedE2E TestCocoaToolWindowE2E TestDialogWindowKeysE2E; count_tests
    # Every emoji of this macOS's own font, as a picker tile and as text (#108).
    gotest "$UI" go test -count=1 -timeout 10m -v -run '^TestSystemEmojiVisible$' ./widget/emojipicker
    passed TestSystemEmojiVisible; count_tests
    gotest "$UI" env RADUI_E2E=1 go test -count=1 -timeout 10m -v -run '^Test(NSAccessibility|TwoAdaptersFocus|CloseReleasesViews|TreeRowDisclose|DialogWindowSubrole)$' ./a11y
    passed TestNSAccessibility TestDialogWindowSubrole; count_tests
    return
  fi
  [ -n "$wd" ] || { skip "no Wayland session"; return; }
  # The tests use a runtime folder of their own: give the full socket path.
  case "$wd" in /*) ;; *) wd="${XDG_RUNTIME_DIR:-}/$wd" ;; esac
  gotest "$UI" env RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$wd" go test -count=1 -timeout 10m -v -run '^Test(State|Popup|PopupPointAnchor|Desktop)E2E$' ./window
  passed TestStateE2E TestPopupE2E TestPopupPointAnchorE2E TestDesktopE2E
  gotest "$UI" env RADUI_E2E=1 RADUI_BACKEND=wayland WAYLAND_DISPLAY="$wd" go test -count=1 -timeout 5m -v -run '^TestIssue261ClosedRootE2E$' ./widget
}
do_shells() {
  gotest "$LIB" env RADGO_SHELL_TESTS=1 go test -count=1 -v -run '^TestShell' ./app/cli
  passed TestShellBash
  [ "$OS" = mac ] && passed TestShellZsh
  count_tests
  build clidemo || { bad "building clidemo failed"; return; }
  limit 60 "$BIN/clidemo" fetch --fake 3
  if [ "$RC" = 0 ] && ! grep -q $'\033' "$OUT" && [ "$(wc -l < "$OUT")" -lt 60 ]; then note "piped progress is plain text"
  else bad "piped progress has control codes, too many lines or exit $RC"; fi
}
do_clean() {
  local s f
  stop_apps; remove_app_files
  s=$(git -C "$REPO" status --porcelain --ignored -uall 2>&1 | grep -v '\.DS_Store$' | head -n 5 | tr '\n' ' ')
  [ -n "$s" ] && bad "the checkout is not clean: $s"
  for f in "$HOME/Library/LaunchAgents/$SVC.plist" "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/"*qasvc*; do
    [ -e "$f" ] && bad "$f is still there"
  done
  pgrep -x 'qa2sys|qasvc' >/dev/null 2>&1 && bad "a helper is still running"
  [ -n "$(disk_leftovers)" ] && bad "a test disk folder is still in /tmp"
  for f in "$HOME/.local/bin/qa2sys" "$HOME/.local/share/$APPID" /Applications/qa2sys.app "$HOME/Applications/qa2sys.app" /usr/local/bin/qa2sys; do
    [ -e "$f" ] && bad "$f is still there"
  done
  [ "$res" = PASS ] && note "nothing found outside $BASE"
}

# ---------- optional items ----------
do_lsp() {
  mkdir -p "$WORK/lsp"
  printf 'module example.com/hello\n\ngo 1.24\n' > "$WORK/lsp/go.mod"
  printf 'package main\n\nimport "fmt"\n\nfunc greet(name string) {\n\tfmt.Println("Hello,", name)\n}\n\nfunc main() {\n\tgreet("Ada")\n\tvar unused int\n}\n' > "$WORK/lsp/main.go"
  echo "Building gopls ..."
  run "$WORK" env GOBIN="$BIN" go install golang.org/x/tools/gopls@v0.25.0
  [ "$RC" = 0 ] || { bad "could not build gopls: $(tail -n 1 "$OUT")"; return; }
  app lspedit PATH="$BIN:$PATH" -- "$WORK/lsp/main.go" || return
  ask
  ask_line "Close the editor window, then press Return:"
  sleep 3
  if pgrep -f "$BIN/gopls" >/dev/null 2>&1; then bad "gopls still runs after the editor closed"; pkill -f "$BIN/gopls"
  else note "gopls ended with the editor"; fi
}
do_msoffice() {
  local f
  [ -d "/Applications/Microsoft Word.app" ] || { skip "Word is not installed"; return; }
  [ -s "$WORK/office/headers.docx" ] || make_office
  cat "$LOGS/make-office.txt" >> "$LOG"
  for f in headers sections comments; do
    [ -s "$WORK/office/$f.docx" ] || { bad "$f.docx was not written"; continue; }
    open -a "Microsoft Word" "$WORK/office/$f.docx"
  done
  ask
}
do_monitor2() { app widgets && ask; }
do_ime() {
  app composer || return
  if [ "$OS" = mac ]; then app terminal || return; fi
  ask
}

# ---------- main ----------
show_item() { # id
  echo; echo "----------------------------------------------------------------------"
  echo "$1: $(item_field "$1" 3)"; echo
  item_body "$1" | while IFS= read -r l; do printf '%s%s%s\n' "$C_ASK" "$l" "$C_OFF"; done
}
# unmerged BRANCH: its fix is not in the commit under test (a deleted branch is merged)
unmerged() {
  git -C "$REPO" rev-parse -q --verify "origin/$1^{commit}" >/dev/null &&
    ! git -C "$REPO" merge-base --is-ancestor "origin/$1" HEAD
}
waits_for() { # id: the branch an item needs
  case "$1" in macdrag) echo v0.4-123-mac-drag-self ;; printpanel) echo v0.4-50-print-ci ;; esac
}
run_item() { # id
  local need
  CUR="$1"; LOG="$LOGS/$1.log"; : > "$LOG"; res=PASS; notes=""; RC=0
  need=$(waits_for "$1")
  if [ -n "$need" ] && unmerged "$need"; then
    echo; echo "$1: left out, its fix ($need) is not in this build yet."
    record "$1" SKIP "$need is not merged yet" "$LOG"; CUR=""; return
  fi
  [ "$(item_field "$1" 2)" = auto ] || HANDS_STARTED=1
  show_item "$1"
  "do_$1"
  stop_apps
  check_logs
  record "$1" "$res" "$notes" "$LOG"
  CUR=""
}

main() {
  local id n=0 c last="" p=0 f=0
  load_items
  [ -n "$IDS" ] || { echo "ERROR: no items for this machine in $MD"; exit 1; }
  for id in $(printf '%s' "$ONLY" | tr ',' ' ') $START_AT; do
    in_list "$id" "$IDS" || { echo "No item '$id' on this machine. Items: $IDS"; exit 2; }
  done
  STARTED=0; RUN=""
  for id in $IDS; do
    [ "$(type -t "do_$id")" = function ] || { echo "ERROR: item $id has no function in this runner"; exit 1; }
    if wanted "$id"; then RUN="$RUN $id"; n=$((n+1)); fi
  done
  if [ "$DRY" = 1 ]; then
    for id in $RUN; do show_item "$id"; done
    echo; echo "Dry run ($OS): $n items, nothing started."
    exit 0
  fi
  setup
  trap cleanup EXIT
  trap on_int INT TERM HUP
  prebuild
  echo "$n items. The report is saved after every item: $REPORT"
  for id in $RUN; do
    c=$(item_field "$id" 2)
    if [ "$c" != "$last" ]; then
      case "$c" in
        hands) [ "$OS" = fedora ] && scale_up ;;
        auto) scale_back; echo; echo "The rest runs by itself. You can walk away." ;;
      esac
      last=$c
    fi
    run_item "$id"
  done
  scale_back
  write_report
  for id in "${R_RES[@]}"; do case "$id" in PASS) p=$((p+1)) ;; FAIL) f=$((f+1)) ;; esac; done
  echo; echo "Done: $p pass, $f fail, $((${#R_RES[@]}-p-f)) skipped."
  echo "Report to paste back: $REPORT"
  echo "To remove everything afterwards, delete the folder $BASE"
}

main; exit $?
