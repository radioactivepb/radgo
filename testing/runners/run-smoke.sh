#!/bin/bash
# run-smoke.sh - v1.2.0 smoke tests as a factory acceptance test (macOS and Fedora/Linux).
# Source of truth: v1.2.0-smoke-tests.md. Commands are copied from it unchanged.
#
# Usage:  bash run-smoke.sh [--auto-only | --manual-only] [--only M3,M5] [--help]
#   --auto-only   run only the automatic items (no prompts, no windows)
#   --manual-only run only the visual (manual) items, skip the automatic ones
#   --only IDS    comma list of item IDs (M1..M10, MG1..MG5 | F1..F4, FG1..FG5)
#
# Dev options (testing the script itself; Josh does not need these):
#   RADTEST_SRC=<dir>          clone from <dir>/<repo> instead of https://git.radon.win/radon/<repo>.git
#   RADTEST_DIR=<dir>          work dir instead of ~/radtest-1.2
#   RADTEST_GOTOOLCHAIN=<tc>   instead of go1.26.12
#
# Bash 3.2 compatible (macOS default /bin/bash): no associative arrays, no ${v,,}, no mapfile.

RADLIB_COMMIT=8829a367
RADUI_COMMIT=09ba441
BASE="${RADTEST_DIR:-$HOME/radtest-1.2}"
LOGDIR="$BASE/logs"
LIB="$BASE/radlib-go"
UI="$BASE/radui-go"

AUTO_ONLY=0
MANUAL_ONLY=0
ONLY=""
while [ $# -gt 0 ]; do
  case "$1" in
    --auto-only) AUTO_ONLY=1 ;;
    --manual-only) MANUAL_ONLY=1 ;;
    --only) shift; ONLY=$(printf '%s' "$1" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    --only=*) ONLY=$(printf '%s' "${1#--only=}" | tr "[:lower:]" "[:upper:]" | tr -d ' ') ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) echo "Unknown option: $1 (try --help)"; exit 2 ;;
  esac
  shift
done

if [ "$AUTO_ONLY" = 1 ] && [ "$MANUAL_ONLY" = 1 ]; then
  echo "--auto-only and --manual-only cannot be used together."; exit 2
fi

# ---------- colours ----------
# Only the manual instructions are cyan (bold bright cyan); PASS is green and FAIL red.
# Colours are used only when the screen is a terminal, and not when NO_COLOR is set.
C_INSTR=""; C_PASS=""; C_FAIL=""; C_OFF=""
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_INSTR=$'\033[1;96m'; C_PASS=$'\033[32m'; C_FAIL=$'\033[31m'; C_OFF=$'\033[0m'
fi
# show_instr: reads instruction text on stdin, wraps it and prints it in the instruction colour.
show_instr() {
  fold -s -w 96 | while IFS= read -r _l; do printf '%s%s%s\n' "$C_INSTR" "$_l" "$C_OFF"; done
}

# ---------- OS detection ----------
case "$(uname -s)" in
  Darwin) OSNAME=mac; P=M ;;
  Linux)  OSNAME=fedora; P=F ;;
  *) echo "Unsupported OS $(uname -s). Use run-smoke.ps1 on Windows."; exit 2 ;;
esac
if [ "$OSNAME" = fedora ] && [ -r /etc/os-release ]; then
  id_like=$(grep -E '^ID=' /etc/os-release | head -1 | cut -d= -f2 | tr -d '"')
  [ "$id_like" = fedora ] || echo "Note: this is '$id_like', not Fedora; running the Fedora list anyway."
fi

if [ "$AUTO_ONLY" = 0 ] && ! ( : </dev/tty ) 2>/dev/null; then
  if [ "$MANUAL_ONLY" = 1 ]; then echo "--manual-only needs a terminal to ask you questions, and none is available."; exit 2; fi
  echo "No terminal available for prompts; switching to --auto-only."
  AUTO_ONLY=1
fi

if [ "$OSNAME" = mac ]; then
  AUTO_IDS="M1 M9 M10"
  MANUAL_IDS="M2 M3 M4 M5 M6 M7 M8 MG1 MG2 MG3 MG4 MG5"
else
  AUTO_IDS="F1 F2 F3 F4"
  MANUAL_IDS="FG1 FG2 FG3 FG4 FG5"
fi

selected() { # ID -> 0 if selected by --only (or no --only)
  [ -z "$ONLY" ] && return 0
  case ",$ONLY," in *",$1,"*) return 0 ;; esac
  return 1
}

# ---------- state ----------
R_ID=(); R_TITLE=(); R_RES=(); R_NOTE=(); R_LOG=(); R_KIND=()
CUR_LOG=""; STEP_OUT=""; LAST_RC=0
CF_DIR=""; APP_PID=""; APP_KEY=""
DISPLAY_SCALE=""
START_TS=$(date '+%Y-%m-%d %H:%M:%S')
DATE_STAMP=$(date '+%Y-%m-%d')
REPORT="$BASE/smoke-report-$OSNAME-$DATE_STAMP.md"

record() { # id title result notes logfile kind
  R_ID+=("$1"); R_TITLE+=("$2"); R_RES+=("$3"); R_NOTE+=("$4"); R_LOG+=("$5"); R_KIND+=("$6")
  local c=""
  case "$3" in PASS) c="$C_PASS" ;; FAIL) c="$C_FAIL" ;; esac
  echo "  -> $1: ${c}$3${c:+$C_OFF} ${4:+($4)}"
}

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
cleanup() {
  stop_app
  [ -n "$CF_DIR" ] && rm -rf "$CF_DIR"
  [ -n "$STEP_OUT" ] && rm -f "$STEP_OUT"
}
on_int() {
  echo; echo "Interrupted. Writing a partial report."
  cleanup; write_report; exit 130
}
trap cleanup EXIT
trap on_int INT

# ---------- command runner ----------
# runlog DIR cmd args...: output goes to screen, CUR_LOG (appended) and STEP_OUT (this command only).
runlog() {
  local d="$1"; shift
  printf '$ (cd %s && %s)\n' "$d" "$*" | tee -a "$CUR_LOG"
  ( cd "$d" && "$@" ) 2>&1 | tee -a "$CUR_LOG" | tee "$STEP_OUT"
  LAST_RC=${PIPESTATUS[0]}
  printf '[exit %s]\n' "$LAST_RC" | tee -a "$CUR_LOG"
}

begin_item() { # id title
  echo
  echo "[$1] $2   (AUTOMATIC)"
  CUR_LOG="$LOGDIR/$1.log"
  : > "$CUR_LOG"
}

# ---------- header checks and setup ----------
export GOPRIVATE=git.radon.win
export GOTOOLCHAIN="${RADTEST_GOTOOLCHAIN:-go1.26.12}"
export CGO_ENABLED=0

if ! command -v go >/dev/null 2>&1; then
  echo "ERROR: 'go' is not installed (or not on PATH)."
  if [ "$OSNAME" = mac ]; then echo "Install it with:  brew install go   then open a new Terminal and re-run."
  else echo "Install it with:  sudo dnf install -y golang git gcc   (gcc only for -race)"; fi
  exit 1
fi
if ! command -v git >/dev/null 2>&1; then echo "ERROR: 'git' is not installed."; exit 1; fi

mkdir -p "$LOGDIR" || { echo "Cannot create $LOGDIR"; exit 1; }
STEP_OUT=$(mktemp "${TMPDIR:-/tmp}/radsmoke-step.XXXXXX")

echo "== v1.2.0 smoke test ($OSNAME) =="
echo "Work dir: $BASE"
echo "Toolchain: GOTOOLCHAIN=$GOTOOLCHAIN (Go may download it on first use; this can take a minute)"
GO_VERSION=$(go version 2>&1)
if [ $? -ne 0 ]; then echo "ERROR: 'go version' failed:"; echo "$GO_VERSION"; exit 1; fi
echo "$GO_VERSION"

sync_repo() { # name commit
  local name="$1" commit="$2" url dir="$BASE/$1"
  if [ -n "$RADTEST_SRC" ]; then url="$RADTEST_SRC/$name"; else url="https://git.radon.win/radon/$name.git"; fi
  if [ -d "$dir/.git" ]; then
    echo "Updating $name ..."
    git -C "$dir" fetch -q origin || { echo "ERROR: git fetch failed for $name"; return 1; }
  else
    echo "Cloning $name from $url ..."
    git clone -q "$url" "$dir" || { echo "ERROR: git clone failed for $name (if it asks for a login, use your usual git credentials)"; return 1; }
  fi
  git -C "$dir" checkout -q --detach "$commit" || { echo "ERROR: cannot check out $commit in $name (local changes?)"; return 1; }
  local full; full=$(git -C "$dir" rev-parse HEAD)
  case "$full" in
    "$commit"*) echo "  $name at $(git -C "$dir" rev-parse --short=8 HEAD) (expected $commit)" ;;
    *) echo "ERROR: $name is at $full, expected $commit"; return 1 ;;
  esac
}
sync_repo radlib-go "$RADLIB_COMMIT" || exit 1
sync_repo radui-go "$RADUI_COMMIT" || exit 1
LIB_REV=$(git -C "$LIB" rev-parse --short=8 HEAD)
UI_REV=$(git -C "$UI" rev-parse --short=8 HEAD)
GO_VERSION=$(go version 2>&1)

# ---------- automatic items ----------
short_tests() { # id title
  local id="$1" title="$2" bad notes="" res=PASS repo
  begin_item "$id" "$title"
  for repo in radlib-go radui-go; do
    runlog "$BASE/$repo" go test -short -count=1 ./...
    bad=$(grep -E 'FAIL|panic' "$STEP_OUT" | wc -l | tr -d ' ')
    if [ "$LAST_RC" -ne 0 ] || [ "$bad" -ne 0 ]; then
      res=FAIL; notes="$notes $repo: exit $LAST_RC, $bad FAIL/panic line(s)."
    fi
  done
  [ "$res" = PASS ] && notes="no FAIL/panic lines in either repo"
  [ "$OSNAME" = mac ] && [ "$res" = FAIL ] && notes="$notes (If macOS asked for access, say so.)"
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

item_M9() {
  local id=M9 title="sys/fileop on a case-insensitive disk" res=PASS notes="" n t
  begin_item "$id" "$title"
  CF_DIR=$(mktemp -d "$BASE/casefold.XXXXXX")
  runlog "$LIB" env RADLIB_FILEOP_CASEFOLD_DIR="$CF_DIR" go test -count=1 -v -run CaseInsensitive ./sys/fileop
  n=$(grep -c '^--- PASS' "$STEP_OUT")
  if [ "$LAST_RC" -ne 0 ]; then res=FAIL; notes="go test exit $LAST_RC."; fi
  for t in TestCaseInsensitiveDestination TestCaseInsensitiveMerge TestCaseInsensitiveExistingFolderIsAsked; do
    grep -q "^--- PASS: $t " "$STEP_OUT" || { res=FAIL; notes="$notes $t did not PASS."; }
  done
  if grep -q 'SKIP' "$STEP_OUT"; then res=FAIL; notes="$notes SKIP seen (disk may be case-sensitive; say so)."; fi
  [ "$res" = PASS ] && notes="$n PASS lines, no SKIP"
  rm -rf "$CF_DIR"; CF_DIR=""
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

item_M10() {
  local id=M10 title="sys/ffi on darwin and PeerUID (#199)" res=PASS notes=""
  begin_item "$id" "$title"
  runlog "$LIB" go test -count=1 -v ./sys/ffi
  if [ "$LAST_RC" -ne 0 ] || ! grep -q '^ok' "$STEP_OUT"; then res=FAIL; notes="ffi: exit $LAST_RC, no ok line."; fi
  if ! grep -q '^--- PASS: TestLive' "$STEP_OUT"; then res=FAIL; notes="$notes no passing TestLive* test seen."; fi
  runlog "$LIB" go test -count=1 -v -run PeerUID ./sys/dbus
  if [ "$LAST_RC" -ne 0 ]; then res=FAIL; notes="$notes PeerUID: exit $LAST_RC."; fi
  [ "$res" = PASS ] && notes="ffi ok with TestLive passing; PeerUID $(grep -c '^--- SKIP' "$STEP_OUT") skipped"
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

fuse_mounts() { mount | grep -i fuse | sort; }

item_F2() {
  local id=F2 title="[was v1.1.1] #185 and #50 regression (real session untouched)" res=PASS notes="" before after n a
  begin_item "$id" "$title"
  if ! command -v gcc >/dev/null 2>&1; then
    echo "gcc missing: -race needs cgo. Install with: sudo dnf install -y gcc" | tee -a "$CUR_LOG"
    record "$id" "$title" SKIP "gcc not installed (sudo dnf install -y gcc)" "$CUR_LOG" auto
    return
  fi
  before=$(fuse_mounts)
  runlog "$LIB" env CGO_ENABLED=1 go test -race -count=1 ./sys/notify ./sys/tray ./sys/portal
  n=$(grep -c '^ok' "$STEP_OUT")
  if [ "$LAST_RC" -ne 0 ] || [ "$n" -ne 3 ]; then res=FAIL; notes="exit $LAST_RC, $n ok line(s), expected 3."; fi
  after=$(fuse_mounts)
  if [ "$before" != "$after" ]; then
    res=FAIL; notes="$notes new fuse mounts after test."
    { echo "--- fuse mounts before:"; echo "$before"; echo "--- after:"; echo "$after"; } >> "$CUR_LOG"
  fi
  if [ "$AUTO_ONLY" = 0 ]; then
    printf 'While that test ran, did a window asking about KDE shortcuts, a pop-up notification, or a new icon in the system tray (bottom right of the screen) appear? [y/N]: '
    read -r a </dev/tty
    case "$a" in y|Y|yes|YES) res=FAIL; notes="$notes visible prompt/notification/tray icon appeared." ;; esac
    [ "$res" = PASS ] && notes="3 ok, no leftover fuse mounts, nothing visible"
  else
    [ "$res" = PASS ] && notes="3 ok, no leftover fuse mounts; visual part (no prompt/notification/tray) NOT checked"
  fi
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

item_F3() {
  local id=F3 title="#199 PeerUID as normal user" res=PASS notes=""
  begin_item "$id" "$title"
  runlog "$LIB" go test -count=1 -v -run PeerUID ./sys/dbus
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="exit $LAST_RC."; }
  if [ "$(id -u)" -eq 0 ]; then notes="$notes running as root, TestPeerUIDForeign check not meaningful."
  elif ! grep -q '^--- SKIP: TestPeerUIDForeign' "$STEP_OUT"; then res=FAIL; notes="$notes TestPeerUIDForeign was not SKIP."; fi
  [ "$res" = PASS ] && [ "$(id -u)" -ne 0 ] && notes="passes; TestPeerUIDForeign SKIP"
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

item_F4() {
  local id=F4 title="#161 32-bit ffi" res=PASS notes=""
  begin_item "$id" "$title"
  runlog "$LIB" env GOARCH=386 go test -short -count=1 ./sys/ffi/...
  if [ "$LAST_RC" -ne 0 ] || ! grep -q '^ok' "$STEP_OUT"; then
    res=FAIL; notes="exit $LAST_RC."
    grep -qi 'loader' "$STEP_OUT" && notes="$notes Needs the 32-bit loader: sudo dnf install glibc.i686 and repeat."
  else notes="$(grep -c '^ok' "$STEP_OUT") ok line(s)"; fi
  record "$id" "$title" "$res" "$notes" "$CUR_LOG" auto
}

run_auto() {
  local id
  echo; echo "######## AUTOMATIC ITEMS ########"
  for id in $AUTO_IDS; do
    selected "$id" || continue
    case "$id" in
      M1) short_tests M1 "Short tests, both repos" ;;
      F1) short_tests F1 "Short tests, both repos" ;;
      M9) item_M9 ;;
      M10) item_M10 ;;
      F2) item_F2 ;;
      F3) item_F3 ;;
      F4) item_F4 ;;
    esac
  done
}

# ---------- manual items ----------
manual_title() {
  case "$1" in
    M2) echo "#94 native menu bar" ;;
    M3) echo "#94 shortcuts" ;;
    M4) echo "#94 dialogs and start-up" ;;
    M5) echo "[was v1.1.1] #61 password and input source" ;;
    M6) echo "[was v1.1.1] #61 Cmd-W" ;;
    M7) echo "[was v1.1.1] #81 debug log" ;;
    M8) echo "[was v1.1.1] #109 Notes menu-bar item" ;;
    ?G1) echo "G1 #27 right to left" ;;
    ?G2) echo "G2 #27 controls (same run as G1)" ;;
    ?G3) echo "G3 #112 wrapping" ;;
    ?G4) echo "G4 #28/#113/#114 code editor" ;;
    ?G5) echo "G5 #29/#108 superscript and images" ;;
  esac
}

manual_instr() {
  case "$1" in
    M2) cat <<'EOF'
What to do (the "widgets" demo window is already open):
1. Look at the very top of the screen (the Mac menu bar, the one with the Apple logo at its left end).
2. Click the bold app name just right of the Apple logo (it reads "widgets"). Look at the list, then press the Escape key.
3. Click Edit in that same top bar. Look at the list, then press Escape.
4. Click File in that top bar, then click New in the list.
5. Look at the window itself: the thin grey strip along the bottom edge is the status bar. Look at the text in it.
6. Look at the window just under its title bar. You will see a row with small picture buttons (new file, folder, down arrow, undo, redo, B, I, link), a box saying "Search", a trash can and a gear. That row is a toolbar that is part of this demo on purpose: it shows what a toolbar looks like. It is not a menu bar, so do not count it as a second menu.
You should see:
- Step 1: after the app name come File, Edit, View, Window and Help, in that order.
- Step 2: the list shows About, Services, Hide, Hide Others, Show All and Quit (the names may have "widgets" after them).
- Step 3: the list has Emoji & Symbols exactly once. (macOS may add its own extra lines such as Start Dictation; ignore those.)
- Step 5: the status bar now says: New
- Step 6: the window has no row of menu names (File, View, Help) of its own.
It's a FAIL if:
- the window has its own second menu row with File, View, Help under the title bar;
- Emoji & Symbols is missing or appears twice in Edit;
- the status bar does not say New, or the File menu is missing from the top bar.
EOF
    ;;
    M3) cat <<'EOF'
What to do (the "radui desktop smoke" window is already open; the black-on-white list along its bottom is the Event log):
1. Click the tab named "2 Keys & text" (second tab from the left, under the title bar).
2. Click inside the single-line box labelled "Text field" (it shows grey text "Type here, also with an input method"). Type: abc
3. Press Cmd-Z. If letters are left, press Cmd-Z again (up to three times) until the box is empty.
4. Press Cmd-Shift-Z (hold Cmd and Shift, tap Z) until abc is back in the box.
5. Look through the Event log at the bottom of the window for any line that contains the word Redo.
6. Click on a blank part of the page, for example the empty space right of the heading "Keyboard shortcuts" (not in any box). Press Cmd-Shift-Z once. Look at the newest line in the Event log.
7. Press Cmd-F once. Look at the newest line in the Event log.
You should see:
- Step 3 and 4: the typed letters disappear and come back.
- Step 5: no line with the word Redo.
- Step 6: exactly one new log line: shortcut/menu: Redo (Primary+Shift+Z)
- Step 7: exactly one new log line: shortcut/menu: Find (Primary+F)
It's a FAIL if:
- undo or redo does nothing in the box;
- a Redo line appears in step 5;
- the line in step 6 or 7 appears twice, or not at all.
EOF
    ;;
    M4) cat <<'EOF'
Part 1. What to do (the "widgets" window is open):
1. Click Help in the top bar of the screen, then click About. A small box titled About opens over the window; it has a sentence starting "radui-go: a pure-Go UI toolkit" and an OK button.
2. Leave the box open. Click File in the top bar of the screen. Look at the list, then press Escape to close the list.
3. Click the bold "widgets" name at the left of the top bar. Look at the Hide and Quit lines, then press Escape. (Do not click them.)
4. Click OK in the About box.
5. Click File, then Open... (three dots). A file-chooser window slides down over the widgets window.
6. With the chooser open, click the bold "widgets" name in the top bar and look at the Quit line, then press Escape. Then press Cmd-Q once.
7. Click Cancel in the file chooser.
You should see:
- Step 2: the File entries (New, Open..., Save As..., Recent) are grey, you cannot choose them.
- Step 3: Hide and Quit are in normal black text.
- Step 6: Quit is grey, and Cmd-Q does nothing: the window stays open.
- Step 7: the chooser closes and the widgets window is still there.
It's a FAIL if:
- File entries can be chosen while the About box is open;
- Quit is black in step 6, or Cmd-Q closes the window while the chooser is open.
EOF
    ;;
    M4B) cat <<'EOF'
Part 2 (after you answer part 1, this script closes the demo, asks you to press Return and counts down 10 seconds before starting it again). What to do:
1. Press Return in this Terminal window when asked.
2. Right away click the Finder icon in the Dock (or click the empty desktop) so that Finder is the front app. The top bar should now say Finder, File, Edit, View, Go, Window, Help.
3. Wait without clicking anything else. After about 10 seconds the widgets window opens.
You should see:
- Within about 2 seconds after the window opens, the top bar changes by itself to the demo's menus: bold "widgets", File, Edit, View, Window, Help (there is no "Go" menu).
It's a FAIL if:
- the top bar keeps showing Finder's menus until you click on the widgets window yourself.
EOF
    ;;
    M5) cat <<'EOF'
What to do (the "widgets" window is open):
1. Look at the top right of the screen for the small input-source icon (it shows A or ABC, or a flag). Click it and choose Japanese (Romaji / Hiragana). The icon should now show a Japanese character. (If Japanese is not in the list: System Settings > Keyboard > Input Sources > Edit... > + > Japanese.)
2. In the widgets window click the tab "Text" (second tab). Click the box that says "Your name". Type: nihon
3. Press Return to accept the kana, then press Cmd-A and Delete to empty the box.
4. Click the box that says "Password" (right of "Your name"). Look at the input icon at the top right of the screen, then type: nihon
5. Click the "Your name" box again. Look at the icon, then type: nihon
You should see:
- Step 2: the box shows the Japanese letters for nihon (kana), and the icon is Japanese.
- Step 4: the icon changes to A or ABC when the Password box gets the cursor, and typing nihon gives five plain dots, with no kana and no candidate list.
- Step 5: the icon goes back to Japanese, and typing nihon gives kana again.
It's a FAIL if:
- the icon stays on A/ABC after you click back in the "Your name" box;
- kana or a candidate list show up in the Password box;
- the Password box shows anything other than dots.
EOF
    ;;
    M6) cat <<'EOF'
What to do (the "widgets" window is open; this is the same demo as the last check):
1. Look at the input-source icon at the top right of the screen and remember what it shows now.
2. In the widgets window click the tab "Text". Click the box "Your name". Press the Tab key once: the blue outline moves to the Password box. Type: abc (three dots appear).
3. With the cursor still in the Password box press Cmd-W.
4. Look at the screen: the window, and the input icon at the top right.
You should see:
- The widgets window closes right away; no spinning wheel, no error box.
- The input icon at the top right shows what it showed in step 1 (it is not blank and not stuck on something different). Clicking into any other app and typing gives normal letters.
It's a FAIL if:
- the window does not close, or the window freezes;
- the input icon is blank or different from step 1 and typing in another app is wrong.
EOF
    ;;
    M7) cat <<'EOF'
When you have read this, the script first runs a check by itself (a small window may flash; do not click anything). Its result prints below as "(password check: ...)". Then the widgets window opens.
What to do (the "widgets" window is open; this script saves its Terminal text to a file, you do not need to look at it):
1. Click the tab "Text". Click the box labelled "Password" (right of "Your name").
2. Press Control-Cmd-Space (hold Control and Cmd, tap Space). If the emoji picker opens, double-click any yellow face. If the picker is still open, press Escape.
3. Look at the Password box.
4. Click the box "Your name". Press Cmd-A, then the Delete key. The box is now empty (no letters in it).
5. Press Control-Cmd-Space. The emoji picker opens. Double-click any yellow face (a smiley). If the picker is still open, press Escape. Look at the "Your name" box: one more face is in it.
6. Do step 5 four more times (5 tries in all). Count the faces in the "Your name" box.
7. Close the widgets window (click the red dot at its top left), then answer below.
You should see:
- Step 3: the Password box looks the same as before step 2: no new dot and no emoji. (macOS does not let the emoji picker type into password boxes. The picker may not open at all there; that is fine.)
- Step 6: exactly 5 faces in the "Your name" box, one for each try.
It's a FAIL if:
- a dot or an emoji appears in the Password box in step 3;
- the "Your name" box holds any number of faces other than 5 at the end. Write how many there were in the notes. The script adds the matching log lines to the report by itself.
EOF
    ;;
    M8) cat <<'EOF'
Part 1. [md]Start it with: cd ~/radtest-1.2/radui-go && go run ./apps/notes -dir ~/radtest-1.2/notes
What to do (the "Notes" window is open; its notes are stored in ~/radtest-1.2/notes):
1. Look at the right half of the top bar of the screen (near the clock). Find the small Notes icon that appeared when the app started, and click it. A small list opens with New Note and Quit.
2. Click New Note.
3. Look at the Notes window. Do not type anything.
4. Click the Notes icon in the top bar again and click Quit.
You should see:
- Step 2: within about 2 seconds a new note named Untitled appears in the Notes window (a new tab with the name Untitled, and Untitled in the list at the left), with the name selected.
- Step 4: the Notes window closes at once, within about 2 seconds. No box asks whether to save (Notes saves by itself).
It's a FAIL if:
- New Note does nothing, or the Notes icon is not in the top bar;
- Quit does nothing, or takes more than a few seconds;
- a box asks "save changes?" or the app shows a spinning wheel.
EOF
    ;;
    M8B) cat <<'EOF'
Part 2 (this script restarts Notes after you answer part 1). What to do:
1. When the Notes window is open, press Cmd-W once. Look at the tabs along the top of the note editor.
2. Keep pressing Cmd-W, one press at a time, until no tab is left.
3. Press Cmd-W one more time.
You should see:
- Each press in steps 1 and 2 closes exactly one tab (one note).
- The press in step 3 closes the Notes window and the app quits (its Dock icon goes away, no spinning wheel).
It's a FAIL if:
- one press closes the whole window while tabs are still open;
- the window stays open after step 3, or the app freezes.
EOF
    ;;
    MG1) cat <<'EOF'
What to do (the "radui-go widgets" window opens in right-to-left mode, which is a mirror image of the normal layout):
1. Look at the row of tabs under the toolbar. Look at the first rows of buttons in the Controls tab.
2. Click the tab "Controls". Press the Left arrow key once, then once more. Press the Right arrow key once.
3. Click the tab "Lists". Look at the three lists: a long list of "Row 1, Row 2, ...", a small tree (src, docs, go.mod) and a short list of five tasks. Move the mouse wheel over the long list once so its thin scroll bar shows.
4. Click the tab "Controls". Right-click on empty page space near the left edge of the window (for example beside the "Buttons" heading, at the far left).
5. Press Escape to close any menu that opened.
6. On the Mac the menus are in the top bar of the screen and are never mirrored, so skip this step.
7. Click View in the top bar of the screen, then click "Right to left" (it has a tick mark). Look at the window. Click View, then "Right to left" again.
You should see:
- Step 1: the tab order runs from the right: Controls is the right-most tab, then Text, Lists, Data, Markdown, Code, More, and Theme at the far left. In the Controls tab the first button row starts at the right (Normal is right-most), and the headings are at the right. The toolbar starts at the right too (new-file icon at the right end, gear at the left end).
- Step 2: after the first Left arrow the Text tab is selected, after the second the Lists tab, then Right goes back to Text: the arrows move the selection the way the tabs look on screen.
- Step 3: the long list is the right-most of the three, the tasks list the left-most; the scroll bar sits on the left edge of the long list.
- Step 4: a small box with one entry, "Context menu item", opens next to the mouse and is completely visible inside the screen.
- Step 7: the first click turns the window into the normal left-to-right layout (Controls is the left-most tab, the status bar at the bottom says "Left to right"); the second click mirrors it again (status bar: "Right to left: rows, forms, tabs, menus and scroll bars are mirrored").
It's a FAIL if:
- the tabs, button rows, headings or toolbar read left to right instead of from the right;
- Left or Right selects the tab on the opposite side from the arrow you pressed;
- the box in step 4 is cut off by the screen edge or does not open;
- the View > Right to left tick does not switch the layout.
EOF
    ;;
    FG1) cat <<'EOF'
What to do (the "radui-go widgets" window opens in right-to-left mode, which is a mirror image of the normal layout):
1. Look at the row of tabs under the toolbar. Look at the first rows of buttons in the Controls tab.
2. Click the tab "Controls". Press the Left arrow key once, then once more. Press the Right arrow key once.
3. Click the tab "Lists". Look at the three lists: a long list of "Row 1, Row 2, ...", a small tree (src, docs, go.mod) and a short list of five tasks. Move the mouse wheel over the long list once so its thin scroll bar shows.
4. Click the tab "Controls". Right-click on empty page space near the left edge of the window (for example beside the "Buttons" heading, at the far left).
5. Press Escape to close any menu that opened.
6. Click File (the menu bar is inside the window, under the title bar). Look where its list hangs. Click Recent in that list and look where the next list opens. Press Escape twice.
7. Click View in the menu bar under the window's title bar, then click "Right to left" (it has a tick mark). Look at the window. Click View, then "Right to left" again.
You should see:
- Step 1: the tab order runs from the right: Controls is the right-most tab, then Text, Lists, Data, Markdown, Code, More, and Theme at the far left. In the Controls tab the first button row starts at the right (Normal is right-most), and the headings are at the right. The toolbar starts at the right too (new-file icon at the right end, gear at the left end).
- Step 2: after the first Left arrow the Text tab is selected, after the second the Lists tab, then Right goes back to Text: the arrows move the selection the way the tabs look on screen.
- Step 3: the long list is the right-most of the three, the tasks list the left-most; the scroll bar sits on the left edge of the long list.
- Step 4: a small box with one entry, "Context menu item", opens next to the mouse and is completely visible inside the screen.
- Step 6: File is the right-most menu title; its list hangs from the right end of the File title (lined up with the window's right edge), and the Recent list opens to the left of the File list.
- Step 7: the first click turns the window into the normal left-to-right layout (Controls is the left-most tab, the status bar at the bottom says "Left to right"); the second click mirrors it again (status bar: "Right to left: rows, forms, tabs, menus and scroll bars are mirrored").
It's a FAIL if:
- the tabs, button rows, headings or toolbar read left to right instead of from the right;
- Left or Right selects the tab on the opposite side from the arrow you pressed;
- the box in step 4 is cut off by the screen edge or does not open;
- the View > Right to left tick does not switch the layout.
EOF
    ;;
    MG2) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
1. Click the tab "More". At the top are two things side by side: a month calendar and a colour picker.
2. Calendar: look at the row of day names (Sun Mon Tue ...) above the dates and at the two small arrows beside the month name. Click the arrow at the right end of that row once.
3. Colour picker: under its big coloured square are a round colour dot and two thin bars (the upper one is a rainbow, the lower one is a chequered fade). Click the far right end of the rainbow bar. Then hold the Shift key and press the Left arrow key 6 times.
4. Click the tab "Controls". Find the heading "Values": below it is a slider with a round knob and a number at its other end (it starts at 40). Click the knob once (the number may change by 1 or 2), note the number, then press the Left arrow key once.
5. Find the toolbar under the window's top: hover the mouse over the two curved-arrow icons (the tooltip says Undo, then Redo) and look at which way each arrow head points.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Cmd-A to select its text, type: -5 and look at the box, then press Return and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. The arrow at the right end points right and goes to the previous month (the month name changes to the earlier month); the left one points left and goes to the next month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot dark red. Six Shift+Left presses turn the dot from dark red to dark yellow (olive) and move the bar's knob to the left.
- Step 4: the knob is closer to the right end than the left end (40 of 100 counted from the right), the blue fill runs from the right edge to the knob; pressing Left raises the number by 1 and moves the knob a little to the left.
- Step 5: the Undo arrow head points to the right and the Redo arrow head to the left, the opposite of the normal left-to-right layout.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Return the box changes to 1, because 1 is the lowest allowed number.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the knob or the numbers move the wrong way (Left lowers the number or moves the knob right);
- the red end of the rainbow is not at the right end;
- the Copies box shows 5- or does not go back to 1 after Return, or shows 34 12 in step 7.
EOF
    ;;
    FG2) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
1. Click the tab "More". At the top are two things side by side: a month calendar and a colour picker.
2. Calendar: look at the row of day names (Sun Mon Tue ...) above the dates and at the two small arrows beside the month name. Click the arrow at the right end of that row once.
3. Colour picker: under its big coloured square are a round colour dot and two thin bars (the upper one is a rainbow, the lower one is a chequered fade). Click the far right end of the rainbow bar. Then hold the Shift key and press the Left arrow key 6 times.
4. Click the tab "Controls". Find the heading "Values": below it is a slider with a round knob and a number at its other end (it starts at 40). Click the knob once (the number may change by 1 or 2), note the number, then press the Left arrow key once.
5. Find the toolbar under the window's top: hover the mouse over the two curved-arrow icons (the tooltip says Undo, then Redo) and look at which way each arrow head points.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Ctrl-A to select its text, type: -5 and look at the box, then press Return and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. The arrow at the right end points right and goes to the previous month (the month name changes to the earlier month); the left one points left and goes to the next month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot dark red. Six Shift+Left presses turn the dot from dark red to dark yellow (olive) and move the bar's knob to the left.
- Step 4: the knob is closer to the right end than the left end (40 of 100 counted from the right), the blue fill runs from the right edge to the knob; pressing Left raises the number by 1 and moves the knob a little to the left.
- Step 5: the Undo arrow head points to the right and the Redo arrow head to the left, the opposite of the normal left-to-right layout.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Return the box changes to 1, because 1 is the lowest allowed number.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the knob or the numbers move the wrong way (Left lowers the number or moves the knob right);
- the red end of the rainbow is not at the right end;
- the Copies box shows 5- or does not go back to 1 after Return, or shows 34 12 in step 7.
EOF
    ;;
    MG3) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Cmd-A to select everything, then press Cmd-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the bottom-right corner of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every line sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
- A word moves to the next line only when it would not fit: the empty space left at the end of a line is always smaller than the first word of the next line.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- a short word jumps to the next line although there was clearly enough empty space for it;
- the text looks garbled or words overlap each other.
EOF
    ;;
    FG3) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Ctrl-A to select everything, then press Ctrl-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the right edge of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every line sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
- A word moves to the next line only when it would not fit: the empty space left at the end of a line is always smaller than the first word of the next line.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- a short word jumps to the next line although there was clearly enough empty space for it;
- the text looks garbled or words overlap each other.
EOF
    ;;
    MG4) cat <<'EOF'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Code". You see a code editor with line numbers and a short Go program. Above it: two ticked boxes (Indent with tabs, Line numbers), a button "Load 20,000 lines" and, at the right, a label "Ln 1, Col 1".
2. Click at the end of line 7 (the line "for i, n := range names {"). Press Return. Look at the label above the editor.
3. On that new empty line type: if x {}  then press the Left arrow once (the cursor is between the braces) and press Return.
4. Drag the mouse over the three lines you made in step 3 (lines 8, 9 and 10) to select them. Press the Tab key. Then press Shift-Tab.
5. Press Cmd-Z several times, then Cmd-Shift-Z several times.
6. Click View in the top bar of the screen, then "Dark mode". Look at the editor. Click View > Dark mode again.
7. Click the button "Load 20,000 lines". Look at the status bar at the bottom of the window. Then press Cmd-Down. Wait 2 seconds.
8. Press Cmd-Up. Click at the end of the first line and type about 100 letters (hold a key down) so that a thin horizontal scroll bar appears at the bottom of the editor. Then scroll the editor up and down, and diagonally (two fingers on the trackpad, or hold Shift and use the mouse wheel).
9. Click View in the top bar of the screen, then "Right to left" to switch to the mirrored layout and repeat the scrolling of step 8. Click View > Right to left again to switch back.
10. In the editor hold Shift and press the Right arrow a few times, then press the Left and Down arrow keys. Look at the label above the editor.
11. Long line: this script has copied a 2 MB single line to the clipboard (x=1; repeated 500000 times). Click in the editor, press Cmd-A, then Cmd-V.
    Then type some letters, press Backspace, Home, End and the arrow keys at the start, middle and end of the line, and scroll sideways with the horizontal scroll bar.
You should see:
- Step 2: the new line is indented two steps, exactly under the "f" of fmt in the line below, and the label says Ln 8, Col 9.
- Step 3: three lines: "if x {", an indented empty line with the cursor, and "}" under the "if". (The editor never adds a closing brace by itself; it only moves a brace that is already there.)
- Step 4: all three lines move one step right with Tab and back with Shift-Tab.
- Step 5: the changes you made are taken back one by one, and then brought back one by one.
- Step 6: the editor turns dark with light text and coloured words; back to light on the second click.
- Step 7: the status bar says "Loaded a 20,000-line file"; the view jumps to the end at once; the label reads Ln 20001, Col 1; the colours are on the lines at once or within a couple of seconds.
- Steps 8 and 9: no thin odd line, flicker or stray pixels in a strip just above the horizontal scroll bar while scrolling, in both layouts.
- Step 10: the label shows how many characters are selected, and the cursor keeps moving as pressed.
- Step 11: each key press shows its result instantly (no pause you can notice); the text stays what you typed.
It's a FAIL if:
- indentation is wrong in step 2 or 3, or Tab or Shift-Tab does not move all three lines;
- a thin stripe or flicker is above the horizontal scroll bar;
- jumping to the end in step 7 freezes the window for more than a second;
- typing in step 11 lags or the text goes wrong.
EOF
    ;;
    FG4) cat <<'EOF'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Code". You see a code editor with line numbers and a short Go program. Above it: two ticked boxes (Indent with tabs, Line numbers), a button "Load 20,000 lines" and, at the right, a label "Ln 1, Col 1".
2. Click at the end of line 7 (the line "for i, n := range names {"). Press Return. Look at the label above the editor.
3. On that new empty line type: if x {}  then press the Left arrow once (the cursor is between the braces) and press Return.
4. Drag the mouse over the three lines you made in step 3 (lines 8, 9 and 10) to select them. Press the Tab key. Then press Shift-Tab.
5. Press Ctrl-Z several times, then Ctrl-Shift-Z several times.
6. Click View in the menu bar under the window's title bar, then "Dark mode". Look at the editor. Click View > Dark mode again.
7. Click the button "Load 20,000 lines". Look at the status bar at the bottom of the window. Then press Ctrl-End. Wait 2 seconds.
8. Press Ctrl-Home. Click at the end of the first line and type about 100 letters (hold a key down) so that a thin horizontal scroll bar appears at the bottom of the editor. Then scroll the editor up and down, and diagonally (two fingers on the trackpad, or hold Shift and use the mouse wheel).
9. Click View in the menu bar under the window's title bar, then "Right to left" to switch to the mirrored layout and repeat the scrolling of step 8. Click View > Right to left again to switch back.
10. In the editor hold Shift and press the Right arrow a few times, then press the Left and Down arrow keys. Look at the label above the editor.
11. Long line: this script has copied a 2 MB single line to the clipboard (x=1; repeated 500000 times). Click in the editor, press Ctrl-A, then Ctrl-V.
    Then type some letters, press Backspace, Home, End and the arrow keys at the start, middle and end of the line, and scroll sideways with the horizontal scroll bar.
You should see:
- Step 2: the new line is indented two steps, exactly under the "f" of fmt in the line below, and the label says Ln 8, Col 9.
- Step 3: three lines: "if x {", an indented empty line with the cursor, and "}" under the "if". (The editor never adds a closing brace by itself; it only moves a brace that is already there.)
- Step 4: all three lines move one step right with Tab and back with Shift-Tab.
- Step 5: the changes you made are taken back one by one, and then brought back one by one.
- Step 6: the editor turns dark with light text and coloured words; back to light on the second click.
- Step 7: the status bar says "Loaded a 20,000-line file"; the view jumps to the end at once; the label reads Ln 20001, Col 1; the colours are on the lines at once or within a couple of seconds.
- Steps 8 and 9: no thin odd line, flicker or stray pixels in a strip just above the horizontal scroll bar while scrolling, in both layouts.
- Step 10: the label shows how many characters are selected, and the cursor keeps moving as pressed.
- Step 11: each key press shows its result instantly (no pause you can notice); the text stays what you typed.
It's a FAIL if:
- indentation is wrong in step 2 or 3, or Tab or Shift-Tab does not move all three lines;
- a thin stripe or flicker is above the horizontal scroll bar;
- jumping to the end in step 7 freezes the window for more than a second;
- typing in step 11 lags or the text goes wrong.
EOF
    ;;
    MG5) cat <<'EOF'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Markdown". The left box is the text you edit, the right side shows the result.
2. Click in the left box, press Cmd-Down to go to its end, press Return twice and type: Text with a note[^1].
3. Press Return twice and type: [^1]: First note.
4. Look at the right side: find the 1 after the word "note" and the end of the right side. Move the mouse over the 1.
5. Look in the first paragraph on the right for two small squares, a red one and a blue one, after the words "inline pictures".
6. Click the tab "Text". At the bottom find the paragraph that begins "Rich text mixes bold". Find the green square after the words "and pictures". Slowly drag the bottom-right corner of the window to make the window narrower and wider.
You should see:
- Step 4: the 1 is small and raised above the line; the mouse pointer turns into a pointing hand over it; at the end of the right side there is a numbered note: 1 and First note.
- Step 5: both squares sit inside the line of text like letters, not on their own line.
- Step 6: the green square sits inside the paragraph like a letter and moves with the words when the lines wrap; it is never cut off.
It's a FAIL if:
- the 1 is full size or not raised, or the pointer does not change, or there is no note at the end;
- a square sits on its own line, or is cut off, or covers text.
EOF
    ;;
    FG5) cat <<'EOF'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Markdown". The left box is the text you edit, the right side shows the result.
2. Click in the left box, press Ctrl-End to go to its end, press Return twice and type: Text with a note[^1].
3. Press Return twice and type: [^1]: First note.
4. Look at the right side: find the 1 after the word "note" and the end of the right side. Move the mouse over the 1.
5. Look in the first paragraph on the right for two small squares, a red one and a blue one, after the words "inline pictures".
6. Click the tab "Text". At the bottom find the paragraph that begins "Rich text mixes bold". Find the green square after the words "and pictures". Slowly drag the right edge of the window to make the window narrower and wider.
You should see:
- Step 4: the 1 is small and raised above the line; the mouse pointer turns into a pointing hand over it; at the end of the right side there is a numbered note: 1 and First note.
- Step 5: both squares sit inside the line of text like letters, not on their own line.
- Step 6: the green square sits inside the paragraph like a letter and moves with the words when the lines wrap; it is never cut off.
It's a FAIL if:
- the 1 is full size or not raised, or the pointer does not change, or there is no note at the end;
- a square sits on its own line, or is cut off, or covers text.
EOF
    ;;
  esac
}

# launch KEY: starts the example in the background in $UI, output to a log. Sets APP_PID/APP_KEY/APP_LOG.
launch() {
  local key="$1" envs="" dir args
  APP_LOG="$LOGDIR/app-$key.log"
  case "$key" in
    widgets)      args="./examples/widgets" ;;
    widgets_rtl)  args="./examples/widgets -dir rtl" ;;
    widgets_dbg)  args="./examples/widgets"; envs="RADUI_COCOA_DEBUG=1" ;;
    smoke)        args="./examples/desktop-smoke" ;;
    notes)        args="./apps/notes -dir $BASE/notes" ;;
  esac
  echo "Starting: ${envs:+$envs }go run $args   (first build can take a while; the window appears when ready)"
  # shellcheck disable=SC2086
  ( cd "$UI" && exec env $envs go run $args ) </dev/null >"$APP_LOG" 2>&1 &
  APP_PID=$!
  APP_KEY="$key"
  sleep 4
  if ! kill -0 "$APP_PID" 2>/dev/null; then
    echo "WARNING: the app exited right away. Log tail:"; tail -n 15 "$APP_LOG"
    APP_PID=""
  fi
}

ensure_app() { # key
  if [ "$APP_KEY" != "$1" ] || [ -z "$APP_PID" ]; then stop_app; launch "$1"; fi
}

ask_result() { # sets ANS_RES ANS_NOTE
  local a
  while :; do
    printf 'Result [p]ass / [f]ail / [s]kip: '
    read -r a </dev/tty
    case "$a" in
      p|P|pass|PASS|Pass) ANS_RES=PASS; break ;;
      f|F|fail|FAIL|Fail) ANS_RES=FAIL; break ;;
      s|S|skip|SKIP|Skip) ANS_RES=SKIP; break ;;
    esac
  done
  printf 'Notes (optional): '
  read -r ANS_NOTE </dev/tty
  if [ "$ANS_RES" = FAIL ] && [ -z "$ANS_NOTE" ]; then
    printf 'Please say what you saw against what was expected: '
    read -r ANS_NOTE </dev/tty
  fi
}

pause() { printf '%s' "$1"; read -r _x </dev/tty; }

# m7_password_check: #81. The Cocoa password test types one letter into a password
# field with RADUI_COCOA_DEBUG=1; the debug line must hide it. Sets M7_AUTO_RES/M7_AUTO_NOTE.
M7_AUTO_RES=PASS; M7_AUTO_NOTE=""
m7_password_check() {
  local line
  CUR_LOG="$LOGDIR/M7-auto.log"
  : > "$CUR_LOG"
  echo "Running the password check (a small window may flash; do not click anything) ..."
  runlog "$UI" env RADUI_E2E=1 RADUI_COCOA_DEBUG=1 go test -count=1 -v -run TestCocoaPasswordE2E ./window
  line=$(grep 'radui ime' "$STEP_OUT" | grep 'chars hidden in password field>' | head -n 1)
  if grep -q 'window did not become key' "$STEP_OUT"; then
    M7_AUTO_RES=FAIL; M7_AUTO_NOTE="password check skipped: its window did not come to the front (keep Terminal free and rerun M7)"
  elif [ "$LAST_RC" -ne 0 ]; then
    M7_AUTO_RES=FAIL; M7_AUTO_NOTE="password check: go test exit $LAST_RC"
  elif [ -n "$line" ]; then
    M7_AUTO_RES=PASS; M7_AUTO_NOTE="password check: PASS, log line has <1 chars hidden in password field>"
  else
    M7_AUTO_RES=FAIL; M7_AUTO_NOTE="password check: NO 'chars hidden in password field' line"
  fi
  echo "($M7_AUTO_NOTE)"
}

manual_item() { # id
  local id="$1" title key ntext n ph ph8
  title=$(manual_title "$id")
  case "$id" in
    M2|M4|M5|M6) key=widgets ;;
    M3) key=smoke ;;
    M7) key=widgets_dbg ;;
    M8) key=notes ;;
    ?G1|?G2|?G3) key=widgets_rtl ;;
    ?G4|?G5) key=widgets ;;
  esac
  echo
  echo "[$id] $title   (MANUAL)"
  echo "----------------------------------------------------------------------"
  manual_instr "$id" | show_instr
  echo "----------------------------------------------------------------------"
  if [ "$id" = "${P}G3" ]; then
    # eight copies of the test line (Arabic, Hebrew and Latin with hyphens), long enough to wrap
    ph='مرحبا-AV- שלום ,שלום שלום'
    ph8="$ph $ph $ph $ph $ph $ph $ph $ph"
    if [ "$OSNAME" = mac ] && command -v pbcopy >/dev/null 2>&1; then
      printf '%s' "$ph8" | pbcopy && echo "(test line copied to the clipboard)"
    elif command -v wl-copy >/dev/null 2>&1; then
      printf '%s' "$ph8" | wl-copy && echo "(test line copied to the clipboard)"
    else
      echo "(no pbcopy/wl-copy; copy this line yourself:)"; echo "$ph8"
    fi
  fi
  if [ "$id" = "${P}G4" ]; then
    if [ "$OSNAME" = mac ] && command -v pbcopy >/dev/null 2>&1; then
      awk 'BEGIN{for(i=0;i<500000;i++)printf "x=1;"}' | pbcopy && echo "(2 MB line copied to the clipboard)"
    elif command -v wl-copy >/dev/null 2>&1; then
      awk 'BEGIN{for(i=0;i<500000;i++)printf "x=1;"}' | wl-copy && echo "(2 MB line copied to the clipboard)"
    else
      echo "(no pbcopy/wl-copy: install wl-clipboard, then run: python3 -c \"print('x=1;'*500000, end='')\" | wl-copy)"
    fi
  fi
  if [ "$id" = M7 ]; then m7_password_check; fi
  ensure_app "$key"
  ask_result
  case "$id" in
    M4|M8)
      stop_app
      echo
      echo "----------------------------------------------------------------------"
      manual_instr "${id}B" | show_instr
      echo "----------------------------------------------------------------------"
      if [ "$id" = M4 ]; then
        pause "Press Return here, then click Finder as described above: "
        n=10
        while [ "$n" -gt 0 ]; do printf 'widgets starts in %s seconds ... click Finder now\r' "$n"; sleep 1; n=$((n-1)); done
        echo
      else
        pause "Press Return to start Notes again: "
      fi
      launch "$key"
      echo "Answer for part 2 (a fail here makes the whole item fail):"
      local r1="$ANS_RES" n1="$ANS_NOTE"
      ask_result
      if [ "$r1" = FAIL ] || [ "$ANS_RES" = FAIL ]; then ANS_RES=FAIL
      elif [ "$r1" = SKIP ] && [ "$ANS_RES" = SKIP ]; then ANS_RES=SKIP; else ANS_RES=PASS; fi
      ANS_NOTE="part1: $n1; part2: $ANS_NOTE"
      ;;
  esac
  if [ "$id" = M7 ]; then
    stop_app
    ntext=$(grep -c 'radui ime: dropped' "$APP_LOG" 2>/dev/null)
    ANS_NOTE="$ANS_NOTE [auto: $M7_AUTO_NOTE; ${ntext:-0} 'dropped' log line(s)]"
    if [ "${ntext:-0}" -gt 0 ]; then
      ANS_NOTE="$ANS_NOTE [dropped lines: $(grep 'radui ime: dropped' "$APP_LOG" | head -n 10 | tr '\n' '|')]"
    fi
    # The automatic check's output goes into the same log the report uses.
    { echo "--- password check (TestCocoaPasswordE2E):"; cat "$LOGDIR/M7-auto.log"; } >> "$APP_LOG" 2>/dev/null
    # A failed automatic check fails the item, even if the manual part was passed or skipped.
    [ "$M7_AUTO_RES" = FAIL ] && ANS_RES=FAIL
  fi
  record "$id" "$title" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

run_manual() {
  local id any=0
  for id in $MANUAL_IDS; do selected "$id" && any=1; done
  [ "$any" = 0 ] && return
  echo; echo "######## MANUAL ITEMS ########"
  echo "A window opens for each item. Follow the instructions, then answer here."
  printf 'Display scale of this machine (e.g. 100%%, 200%%; optional): '
  read -r DISPLAY_SCALE </dev/tty
  for id in $MANUAL_IDS; do
    selected "$id" && manual_item "$id"
  done
  stop_app
}

# ---------- report ----------
machine_info() {
  if [ "$OSNAME" = mac ]; then
    sw_vers 2>/dev/null | sed 's/^/  /'
  else
    [ -r /etc/os-release ] && grep -E '^(PRETTY_NAME|VERSION_ID)=' /etc/os-release | sed 's/^/  /'
    echo "  kernel: $(uname -sr)"
    echo "  XDG_SESSION_TYPE: ${XDG_SESSION_TYPE:-unset}"
  fi
  echo "  arch: $(uname -m)"
  [ -n "$DISPLAY_SCALE" ] && echo "  display scale: $DISPLAY_SCALE"
}

write_report() {
  local MODE_LABEL=full
  [ "$AUTO_ONLY" = 1 ] && MODE_LABEL=auto-only
  [ "$MANUAL_ONLY" = 1 ] && MODE_LABEL=manual-only
  local i n="${#R_ID[@]}" note log res
  mkdir -p "$BASE"
  {
    echo "# v1.2.0 smoke test report ($OSNAME)"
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
    echo "| ID | Title | Result | Notes | Log file |"
    echo "|---|---|---|---|---|"
    i=0
    while [ "$i" -lt "$n" ]; do
      note=$(printf '%s' "${R_NOTE[$i]}" | tr '\n|' ' /')
      log="${R_LOG[$i]}"
      echo "| ${R_ID[$i]} | ${R_TITLE[$i]} | ${R_RES[$i]} | $note | ${log#"$BASE"/} |"
      i=$((i+1))
    done
    echo
    echo "Automatic items: ${AUTO_IDS}. Manual (prompted): ${MANUAL_IDS}."
    [ "$AUTO_ONLY" = 1 ] && echo "Manual items were NOT run (--auto-only)."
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

if [ "$MANUAL_ONLY" = 0 ]; then run_auto; fi
if [ "$AUTO_ONLY" = 0 ]; then run_manual; fi
if [ "$AUTO_ONLY" = 1 ]; then
  for id in $MANUAL_IDS; do
    selected "$id" && record "$id" "$(manual_title "$id")" "NOT RUN" "manual item, --auto-only" "" manual
  done
fi
write_report

echo
echo "=================================================="
npass=0; nfail=0
i=0; while [ "$i" -lt "${#R_RES[@]}" ]; do
  case "${R_RES[$i]}" in PASS) npass=$((npass+1)) ;; FAIL) nfail=$((nfail+1)) ;; esac; i=$((i+1)); done
echo "Done: $npass pass, $nfail fail, $(( ${#R_RES[@]} - npass - nfail )) other."
echo "Report: $REPORT"
echo "Please send this file back."
