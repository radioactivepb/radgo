#!/bin/bash
# run-smoke.sh - v1.3.0 smoke tests as a factory acceptance test (macOS and Fedora KDE Plasma Wayland).
# Source of truth: v1.3.0-smoke-tests.md (the instructions below are the same text).
#
# Usage:  bash run-smoke.sh [--auto-only | --manual-only] [--only M3,M9] [--help]
#   --auto-only   run only the automatic items (no questions; you can walk away)
#   --manual-only run only the items that need your eyes or hands
#   --only IDS    comma list of item IDs (M1..M15, MG2, MG3 | F1..F18, FG1..FG5)
#
# Dev options (testing the script itself; Josh does not need these):
#   RADTEST_SRC=<dir>          clone from <dir>/<repo> instead of https://git.radon.win/radon/<repo>.git
#   RADTEST_DIR=<dir>          work dir instead of ~/radtest-1.3.0
#   RADTEST_GOTOOLCHAIN=<tc>   instead of go1.26.12
#
# Bash 3.2 compatible (macOS default /bin/bash): no associative arrays, no ${v,,}, no mapfile.

# The commits under test. Change them here only.
RADLIB_COMMIT=99260141  # TODO-REPIN: re-pin after the remaining fixes merge
RADUI_COMMIT=812973c  # TODO-REPIN: re-pin after the remaining fixes merge

BASE="${RADTEST_DIR:-$HOME/radtest-1.3.0}"
LOGDIR="$BASE/logs"
BIN="$BASE/bin"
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
    -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
    *) echo "Unknown option: $1 (try --help)"; exit 2 ;;
  esac
  shift
done

if [ "$AUTO_ONLY" = 1 ] && [ "$MANUAL_ONLY" = 1 ]; then
  echo "--auto-only and --manual-only cannot be used together."; exit 2
fi

# ---------- colours ----------
# Only the instructions for you are cyan (bold bright cyan); PASS is green and FAIL red.
C_INSTR=""; C_PASS=""; C_FAIL=""; C_OFF=""
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_INSTR=$'\033[1;96m'; C_PASS=$'\033[32m'; C_FAIL=$'\033[31m'; C_OFF=$'\033[0m'
fi
# show_instr: reads instruction text on stdin, wraps it and prints it in the instruction colour.
show_instr() {
  fold -s -w 100 | while IFS= read -r _l; do printf '%s%s%s\n' "$C_INSTR" "$_l" "$C_OFF"; done
}
say() { printf '%s\n' "$*" | show_instr; }

# ---------- OS detection ----------
case "$(uname -s)" in
  Darwin) OSNAME=mac; P=M ;;
  Linux)  OSNAME=fedora; P=F ;;
  *) echo "Unsupported OS $(uname -s). Use run-smoke.ps1 on Windows."; exit 2 ;;
esac
if [ "$OSNAME" = fedora ]; then
  if [ -r /etc/os-release ]; then
    id_like=$(grep -E '^ID=' /etc/os-release | head -1 | cut -d= -f2 | tr -d '"')
    [ "$id_like" = fedora ] || echo "Note: this is '$id_like', not Fedora; running the Fedora list anyway."
  fi
  if [ "${XDG_SESSION_TYPE:-}" = x11 ]; then
    echo "This list is for the Plasma Wayland session, and this is an X11 session."
    echo "Log out, pick 'Plasma (Wayland)' on the login screen, log in and run this script again."
    exit 2
  fi
  # Never fall back to X11 (XWayland) by accident.
  [ -n "${WAYLAND_DISPLAY:-}" ] && export RADUI_BACKEND=wayland
fi

if [ "$AUTO_ONLY" = 0 ] && ! ( : </dev/tty ) 2>/dev/null; then
  if [ "$MANUAL_ONLY" = 1 ]; then echo "--manual-only needs a terminal to ask you questions, and none is available."; exit 2; fi
  echo "No terminal available for questions; switching to --auto-only."
  AUTO_ONLY=1
fi

# AUTO_IDS run by themselves. MANUAL_IDS need your eyes (EYES) or your hands (HANDS).
if [ "$OSNAME" = mac ]; then
  AUTO_IDS="M1 M2 M3 M4 M5 M6 M7 M8"
  MANUAL_IDS="M9 M10 M11 M12 M13 M14 M15 MG2 MG3"
else
  AUTO_IDS="F1 F2 F3 F4 F5 F6 F7 F8 F9 F10 F11"
  MANUAL_IDS="F12 F13 F14 F15 F16 F17 F18 FG1 FG2 FG3 FG4 FG5"
fi

item_title() {
  case "$1" in
    M1|F1) echo "Short tests, both repos" ;;
    M2) echo "File operations on the Mac disk (was M9, failed Dec 14)" ;;
    M3) echo "#94 #61 #81 #165 #164 Mac window tests (menus, password box, input method, clipboard)" ;;
    M4) echo "#158 #164 drawing after close and resize; clipboard text with NUL" ;;
    M5) echo "#166 Notes rename that changes only upper/lower case (tests)" ;;
    M6|F11) echo "#115 code editor speed: 10 MB file and 5 MB line" ;;
    M7) echo "#241 start at login (launchd)" ;;
    M8) echo "#20 desktop-smoke automatic checks at this display scale" ;;
    M9) echo "#61 password box and input source (was M5, failed Dec 14)" ;;
    M10) echo "#61 Cmd-W in the password box (was M6)" ;;
    M11) echo "#81 emoji picker and the password box (was M7)" ;;
    M12) echo "#166 Notes rename Shopping in the app" ;;
    M13|F18) echo "#115 typing in a 10 MB file and a 5 MB line" ;;
    M14) echo "#94 menus in the top bar (quick look)" ;;
    M15) echo "#109 Notes icon in the top bar" ;;
    F2) echo "#50 #185 tests leave the desktop alone (notify, tray, portal)" ;;
    F3) echo "#199 PeerUID as normal user" ;;
    F4) echo "#161 32-bit foreign-function calls" ;;
    F5) echo "#237 passwords in the real KDE Wallet (Secret Service)" ;;
    F6) echo "#153 PollTimeout(0) on Wayland and idle CPU" ;;
    F7) echo "#154 #155 #156 the compositor's keyboard map" ;;
    F8) echo "#158 drawing after close and resize on Wayland" ;;
    F9) echo "#163 clipboard over 64 MB on Wayland" ;;
    F10) echo "#157 #20 desktop-smoke automatic checks (Wayland)" ;;
    F12) echo "#20 display scale 125% and 150%" ;;
    F13) echo "#50 notifications: odd icon path, tiny timeout, server restart" ;;
    F14) echo "#241 start at login (KDE Autostart)" ;;
    F15) echo "#50 tray icon and its menu" ;;
    F16) echo "#162 drag a file after a window closed" ;;
    F17) echo "#115 Orca reads a long line" ;;
    ?G1) echo "G1 right to left" ;;
    ?G2) echo "G2 right-to-left controls (#228 wording)" ;;
    ?G3) echo "G3 wrapping next to Arabic and Hebrew (#228 wording)" ;;
    ?G4) echo "G4 code editor" ;;
    ?G5) echo "G5 superscript notes and pictures in text" ;;
  esac
}
item_kind() { # AUTO, EYES or HANDS
  case "$1" in
    F12|F13|F14) echo EYES ;;
    M9|M10|M11|M12|M13|M14|M15|MG?|F15|F16|F17|F18|FG?) echo HANDS ;;
    *) echo AUTO ;;
  esac
}

selected() { # ID -> 0 if selected by --only (or no --only)
  [ -z "$ONLY" ] && return 0
  case ",$ONLY," in *",$1,"*) return 0 ;; esac
  return 1
}

# ---------- state ----------
R_ID=(); R_TITLE=(); R_RES=(); R_NOTE=(); R_LOG=(); R_KIND=()
CUR_LOG=""; STEP_OUT=""; LAST_RC=0
CF_DIR=""; APP_PID=""; APP_KEY=""; APP_LOG=""; BG_PIDS=""
SCALE_OUTPUT=""; SCALE_ORIG=""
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
cleanup() {
  stop_app
  stop_bg
  restore_scale
  [ -n "$CF_DIR" ] && rm -rf "$CF_DIR"
  [ -n "$STEP_OUT" ] && rm -f "$STEP_OUT"
  rm -rf "$UI/zz_radtest121" "$LIB/zz_radtest121"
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
# result_line: the "RESULT ..." line of the last helper run, without "RESULT ".
result_line() { grep '^RESULT ' "$STEP_OUT" | tail -n 1 | sed 's/^RESULT //'; }

begin_item() { # id
  echo
  echo "[$1] $(item_title "$1")   ($(item_kind "$1"))"
  echo "----------------------------------------------------------------------"
  CUR_LOG="$LOGDIR/$1.log"
  : > "$CUR_LOG"
}

# ---------- setup ----------
export GOPRIVATE=git.radon.win
export GOTOOLCHAIN="${RADTEST_GOTOOLCHAIN:-go1.26.12}"
export CGO_ENABLED=0

if ! command -v go >/dev/null 2>&1; then
  echo "ERROR: 'go' is not installed (or not on PATH)."
  if [ "$OSNAME" = mac ]; then echo "Install it with:  brew install go   then open a new Terminal and re-run."
  else echo "Install it with:  sudo dnf install -y golang git gcc wl-clipboard orca python3-pyatspi libsecret glibc-devel.i686"; fi
  exit 1
fi
if ! command -v git >/dev/null 2>&1; then echo "ERROR: 'git' is not installed."; exit 1; fi

mkdir -p "$LOGDIR" "$BIN" || { echo "Cannot create $LOGDIR"; exit 1; }
STEP_OUT=$(mktemp "${TMPDIR:-/tmp}/radsmoke-step.XXXXXX")

echo "== v1.3.0 smoke test ($OSNAME) =="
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
  rm -rf "$dir/zz_radtest121"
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

# ---------- test programs ----------
# The demo apps and two small throwaway helpers (uicheck in radui-go, syscheck
# in radlib-go) are built once into $BIN. The helpers' source is written into
# the checkout, built, and deleted again at once, so the checkouts stay clean.
write_uicheck() {
  mkdir -p "$UI/zz_radtest121/uicheck"
  cat > "$UI/zz_radtest121/uicheck/main.go" <<'GOEOF'
// Command uicheck is a throwaway v1.3.0 smoke-test helper written by
// run-smoke.sh into the radui-go checkout and deleted after use. It uses
// only radui's public API and prints one "RESULT PASS|FAIL|NOTRUN ..." line.
package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/platform/wayland/xkb"
	"git.radon.win/radon/radui-go/window"
)

func result(v, format string, args ...any) {
	fmt.Printf("RESULT %s %s\n", v, fmt.Sprintf(format, args...))
	if v == "PASS" {
		os.Exit(0)
	}
	os.Exit(1)
}

func paint(w *window.Window, c gfx.Color) {
	if w.Closed() {
		return
	}
	w.Framebuffer().Clear(c)
	w.Present()
}

// pump polls for d, calling f for each event; f returns true to stop early.
func pump(a *window.App, d time.Duration, f func(window.Event) bool) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		for ev := range a.PollTimeout(50 * time.Millisecond) {
			if f != nil && f(ev) {
				return true
			}
		}
	}
	return false
}

func newApp(title string) (*window.App, *window.Window) {
	a := window.NewApp()
	if err := a.Err(); err != nil {
		result("FAIL", "no window system: %v", err)
	}
	w, err := a.NewWindow(window.Options{Title: title, Width: 420, Height: 260})
	if err != nil {
		result("FAIL", "NewWindow: %v", err)
	}
	paint(w, gfx.RGB(255, 255, 255))
	pump(a, 700*time.Millisecond, func(ev window.Event) bool {
		if _, ok := ev.(window.ResizeEvent); ok {
			paint(w, gfx.RGB(255, 255, 255))
		}
		return false
	})
	return a, w
}

// fb: a Framebuffer held across a resize and across Close draws nothing
// instead of crashing the process (radui-go #158).
func fbCheck() {
	a, w := newApp("radtest: framebuffer check (closes by itself)")
	defer a.Close()
	old := w.Framebuffer()
	ow, oh := old.W, old.H
	w.SetMaximized(true)
	resized := pump(a, 3*time.Second, func(ev window.Event) bool {
		_, ok := ev.(window.ResizeEvent)
		return ok
	})
	old.Clear(gfx.RGB(255, 0, 0)) // the buffer from before the resize
	paint(w, gfx.RGB(0, 160, 0))
	pump(a, 300*time.Millisecond, nil)
	held := w.Framebuffer()
	hw := held.W
	w.Close()
	pump(a, 200*time.Millisecond, nil)
	held.Clear(gfx.RGB(255, 0, 0)) // after Close: must not touch freed memory
	if held.W != 0 || held.H != 0 || held.Pix != nil {
		result("FAIL", "held framebuffer still %dx%d after Close", held.W, held.H)
	}
	result("PASS", "drew into a held framebuffer after a resize (resized=%v, %dx%d before) and after Close (%d wide before Close, emptied after)", resized, ow, oh, hw)
}

// poll0: PollTimeout(0) must read what the window system sent (radui-go
// #153): ask for maximize, then only poll with timeout 0.
func poll0Check() {
	a, w := newApp("radtest: poll check (closes by itself)")
	defer a.Close()
	for range a.PollTimeout(0) {
	}
	w.SetMaximized(true)
	n := 0
	got := false
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) && !got {
		for ev := range a.PollTimeout(0) {
			n++
			switch ev.(type) {
			case window.ResizeEvent, window.StateEvent:
				got = true
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.Close()
	if !got {
		result("FAIL", "PollTimeout(0) returned %d events in 4 s and never the resize/state change after SetMaximized", n)
	}
	result("PASS", "PollTimeout(0) delivered the maximize change (%d events)", n)
}

// waitFocus waits until the window has the keyboard (Wayland only sends
// the clipboard to a focused window), asking the person to click it.
func waitFocus(a *window.App, w *window.Window) bool {
	start := time.Now()
	asked := false
	for time.Since(start) < 30*time.Second {
		if w.Focused() {
			return true
		}
		if !asked && time.Since(start) > 2*time.Second {
			asked = true
			fmt.Println("ACTION: click once inside the white window titled \"radtest clipboard\"")
		}
		for ev := range a.PollTimeout(50 * time.Millisecond) {
			switch e := ev.(type) {
			case window.FocusEvent:
				if e.Focused {
					return true
				}
			case window.ResizeEvent:
				paint(w, gfx.RGB(255, 255, 255))
			}
		}
	}
	return w.Focused()
}

// clip-read WANT: WANT is a byte count, or "fail" when reading must
// report failure (more than 64 MiB on Wayland, radui-go #163).
func clipRead(want string) {
	a, w := newApp("radtest clipboard")
	defer a.Close()
	if runtime.GOOS == "linux" && !waitFocus(a, w) {
		result("NOTRUN", "the window never got the keyboard focus")
	}
	t0 := time.Now()
	s, ok := a.Clipboard()
	took := time.Since(t0)
	head := s
	if len(head) > 16 {
		head = head[:16]
	}
	w.Close()
	info := fmt.Sprintf("ok=%v, %d bytes in %v, starts %q", ok, len(s), took.Round(time.Millisecond), head)
	if want == "fail" {
		if ok {
			result("FAIL", "reading an oversized clipboard reported success: %s", info)
		}
		result("PASS", "oversized clipboard refused: %s", info)
	}
	n, _ := strconv.Atoi(want)
	if !ok || len(s) != n {
		result("FAIL", "want %d bytes: %s", n, info)
	}
	result("PASS", "%s", info)
}

// clip-nul: text with NUL characters goes through the clipboard whole
// (radui-go #164).
func clipNul() {
	a, w := newApp("radtest clipboard")
	defer a.Close()
	if runtime.GOOS == "linux" && !waitFocus(a, w) {
		result("NOTRUN", "the window never got the keyboard focus")
	}
	want := "a\x00b ✓ \x00end"
	a.SetClipboard(want)
	pump(a, 300*time.Millisecond, nil)
	got, ok := a.Clipboard()
	w.Close()
	if !ok || got != want {
		result("FAIL", "set %q, read back %q (ok=%v)", want, got, ok)
	}
	result("PASS", "set and read back %q (%d bytes)", got, len(got))
}

// keymap FILE: the compositor's keymap parses, and lookups with a huge
// group do not panic (radui-go #155, #156).
func keymapCheck(file string) {
	b, err := os.ReadFile(file)
	if err != nil {
		result("FAIL", "%v", err)
	}
	t0 := time.Now()
	k, err := xkb.Parse(string(b))
	if err != nil {
		result("FAIL", "Parse: %v", err)
	}
	took := time.Since(t0)
	const keyA, keyQ, key1 = 30, 16, 2
	var got []rune
	for _, code := range []uint32{keyA, keyQ, key1} {
		s, _ := k.Lookup(code, 0, 0)
		got = append(got, xkb.Rune(s))
	}
	for _, g := range []uint32{1, 3, 7, 0x7fffffff, 0x80000000, 0xffffffff} {
		k.Lookup(keyA, g, 0) // must not panic, also on 32-bit
	}
	if got[0] == 0 || got[1] == 0 {
		result("FAIL", "keys A/Q map to nothing: %q", got)
	}
	result("PASS", "%d-byte keymap parsed in %v; keys A, Q, 1 give %q; huge group numbers did not panic", len(b), took.Round(time.Millisecond), string(got))
}

// dnd2: two windows; the first closes while a drag may be over it; a drop
// on the second must arrive, and nothing more for the closed one
// (radui-go #162). RED closes itself 3 s after a drag first enters it.
func dnd2() {
	a := window.NewApp()
	if err := a.Err(); err != nil {
		result("FAIL", "no window system: %v", err)
	}
	defer a.Close()
	red, err := a.NewWindow(window.Options{Title: "RED: hold the file over me", Width: 360, Height: 300})
	if err != nil {
		result("FAIL", "NewWindow: %v", err)
	}
	green, err := a.NewWindow(window.Options{Title: "GREEN: drop the file here", Width: 360, Height: 300})
	if err != nil {
		result("FAIL", "NewWindow: %v", err)
	}
	colour := func(w *window.Window) gfx.Color {
		if w == red {
			return gfx.RGB(220, 40, 40)
		}
		return gfx.RGB(40, 170, 60)
	}
	paint(red, colour(red))
	paint(green, colour(green))
	var closeAt time.Time // 3 s after a drag first enters RED
	end := time.Now().Add(120 * time.Second)
	redEvents, redAfter := 0, 0
	for time.Now().Before(end) {
		if !red.Closed() && !closeAt.IsZero() && time.Now().After(closeAt) {
			fmt.Println("RED window closed now")
			red.Close()
		}
		for ev := range a.PollTimeout(50 * time.Millisecond) {
			switch e := ev.(type) {
			case window.ResizeEvent:
				paint(e.Window, colour(e.Window))
			case window.CloseEvent:
				if e.Window == green {
					result("NOTRUN", "the GREEN window was closed before a drop")
				}
			case window.DropEvent:
				if e.Window == red {
					redEvents++
					if red.Closed() {
						redAfter++
					}
				}
				switch e.Kind {
				case window.DropEnter, window.DropMove:
					m := ""
					for _, x := range e.Mimes {
						if x == "text/uri-list" {
							m = x
						}
					}
					if m == "" && len(e.Mimes) > 0 {
						m = e.Mimes[0]
					}
					if e.Kind == window.DropEnter && e.Window == red && closeAt.IsZero() {
						closeAt = time.Now().Add(3 * time.Second)
					}
					if e.Kind == window.DropEnter {
						fmt.Printf("drag entered the %s window\n", map[bool]string{true: "RED", false: "GREEN"}[e.Window == red])
					}
					if m != "" {
						e.Window.AcceptDrop(m)
					} else {
						e.Window.AcceptDrop("text/uri-list")
					}
				case window.DropDrop:
					if e.Window == green {
						green.Close()
						if !red.Closed() {
							result("NOTRUN", "the file was dropped on GREEN before RED closed (hold it over RED until RED closes, then drop on GREEN)")
						}
						if redAfter > 0 {
							result("FAIL", "the GREEN drop arrived (%d bytes), but %d drop event(s) came for the RED window after it closed", len(e.Data), redAfter)
						}
						result("PASS", "dropped on GREEN: %s, %d bytes %q; drag events over RED before it closed: %d", e.Mime, len(e.Data), bytes.TrimSpace(e.Data[:min(len(e.Data), 80)]), redEvents)
					}
					if red.Closed() {
						result("FAIL", "a drop was reported for the RED window after it closed")
					}
				}
			}
		}
	}
	result("NOTRUN", "no drop on the GREEN window within 2 minutes")
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: uicheck fb | poll0 | clip-read N|fail | clip-nul | keymap FILE | dnd2")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "fb":
		fbCheck()
	case "poll0":
		poll0Check()
	case "clip-read":
		clipRead(os.Args[2])
	case "clip-nul":
		clipNul()
	case "keymap":
		keymapCheck(os.Args[2])
	case "dnd2":
		dnd2()
	}
	fmt.Println("unknown command")
	os.Exit(2)
}
GOEOF
}
write_syscheck() {
  mkdir -p "$LIB/zz_radtest121/syscheck"
  cat > "$LIB/zz_radtest121/syscheck/main.go" <<'GOEOF'
// Command syscheck is a throwaway v1.3.0 smoke-test helper written by
// run-smoke.sh into the radlib-go checkout and deleted after use. It uses
// only radlib's public API and prints one "RESULT PASS|FAIL ..." line.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"git.radon.win/radon/radlib-go/sys/autostart"
	"git.radon.win/radon/radlib-go/sys/keyring"
	"git.radon.win/radon/radlib-go/sys/notify"
	"git.radon.win/radon/radlib-go/sys/tray"
)

func result(v, format string, args ...any) {
	fmt.Printf("RESULT %s %s\n", v, fmt.Sprintf(format, args...))
	if v == "PASS" {
		os.Exit(0)
	}
	os.Exit(1)
}

const autoID = "win.radon.radtest-smoke"

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: syscheck notify [ICON [TIMEOUT]] | notify-loop N | tray | keyring | autostart-on MARKER | autostart-off | autostart-bad")
		os.Exit(2)
	}
	ctx := context.Background()
	switch os.Args[1] {
	case "notify":
		icon, timeout := "", 20*time.Second
		if len(os.Args) > 2 {
			icon = os.Args[2]
		}
		if len(os.Args) > 3 {
			d, err := time.ParseDuration(os.Args[3])
			if err != nil {
				result("FAIL", "%v", err)
			}
			timeout = d
		}
		n, err := notify.New(notify.Options{AppName: "radtest", CallTimeout: notify.RecommendedCallTimeout})
		if err != nil {
			result("FAIL", "notify.New: %v", err)
		}
		defer n.Close()
		id, err := n.Send(ctx, notify.Notification{
			Title: "radtest notification", Body: "This is the radlib smoke test. Icon: " + filepath.Base(icon),
			Icon: icon, Timeout: timeout,
		})
		if err != nil {
			result("FAIL", "Send (backend %s, icon %q, timeout %v): %v", n.Backend(), icon, timeout, err)
		}
		result("PASS", "sent id %s through %s (icon %q, timeout %v)", id, n.Backend(), icon, timeout)
	case "notify-loop":
		// One notification every 2 s; the script restarts the notification
		// server meanwhile. The last sends must work again.
		count := 15
		n, err := notify.New(notify.Options{AppName: "radtest", CallTimeout: 10 * time.Second})
		if err != nil {
			result("FAIL", "notify.New: %v", err)
		}
		defer n.Close()
		var last error
		fails := 0
		for i := 1; i <= count; i++ {
			sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, err := n.Send(sctx, notify.Notification{Title: fmt.Sprint("radtest ", i, " of ", count), Body: "notification server restart test", Timeout: 1500 * time.Millisecond, Transient: true})
			cancel()
			fmt.Println(time.Now().Format("15:04:05"), "send", i, "err", err)
			if err != nil {
				fails++
			}
			last = err
			time.Sleep(2 * time.Second)
		}
		if last != nil {
			result("FAIL", "the last send still failed after the server came back: %v (%d of %d failed)", last, fails, count)
		}
		result("PASS", "no hang; %d of %d sends failed during the restart and the last ones worked", fails, count)
	case "tray":
		quit := make(chan string, 1)
		t, err := tray.New(tray.Options{
			ID: "win.radon.radtest", Title: "radtest", Icon: "face-smile", Tooltip: "radtest tray icon",
			OnActivate: func() { fmt.Println("tray: left click") },
			Menu: []*tray.MenuItem{
				{Label: "Hello", OnClick: func() { fmt.Println("tray: Hello clicked") }},
				{Separator: true},
				{Label: "Quit radtest", OnClick: func() { quit <- "Quit clicked" }},
			},
		})
		if errors.Is(err, tray.ErrUnavailable) {
			result("FAIL", "no system tray available: %v", err)
		}
		if err != nil {
			result("FAIL", "tray.New: %v", err)
		}
		defer t.Close()
		fmt.Println("tray icon is up")
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		limit := time.After(3 * time.Minute)
		for {
			select {
			case why := <-quit:
				result("PASS", "%s", why)
			case <-sig:
				result("NOTRUN", "stopped with Ctrl-C")
			case <-limit:
				result("NOTRUN", "Quit radtest was not clicked within 3 minutes")
			case <-tick.C:
				t.Poll() // needed on macOS, nothing elsewhere
			}
		}
	case "keyring":
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		kr, err := keyring.Open(ctx, nil)
		if err != nil {
			result("FAIL", "keyring.Open: %v (unavailable: %v)", err, errors.Is(err, keyring.ErrUnavailable))
		}
		defer kr.Close()
		const svc, user, pw = "radtest-smoke", "josh", "pa55 wörd ✓"
		if err := kr.SetPassword(ctx, svc, user, pw); err != nil {
			result("FAIL", "SetPassword: %v", err)
		}
		got, err := kr.GetPassword(ctx, svc, user)
		if err != nil || got != pw {
			result("FAIL", "GetPassword = %q, %v", got, err)
		}
		if os.Getenv("SYSCHECK_KEEP") == "" {
			if err := kr.DeletePassword(ctx, svc, user); err != nil {
				result("FAIL", "DeletePassword: %v", err)
			}
			if _, err := kr.GetPassword(ctx, svc, user); err == nil {
				result("FAIL", "the password is still there after DeletePassword")
			}
		}
		result("PASS", "set, read back and deleted a password (encrypted session: %v)", kr.Encrypted())
	case "autostart-on":
		// Exec writes MARKER, so the script can see that the entry runs.
		marker := os.Args[2]
		exec := []string{"/usr/bin/touch", marker}
		if err := autostart.Enable(ctx, autostart.App{ID: autoID, Name: "radtest smoke", Exec: exec}); err != nil {
			result("FAIL", "Enable: %v", err)
		}
		on, err := autostart.Enabled(autoID)
		if err != nil || !on {
			result("FAIL", "Enabled after Enable = %v, %v", on, err)
		}
		result("PASS", "enabled %s", autoID)
	case "autostart-off":
		if err := autostart.Disable(ctx, autoID); err != nil {
			result("FAIL", "Disable: %v", err)
		}
		on, err := autostart.Enabled(autoID)
		if err != nil || on {
			result("FAIL", "Enabled after Disable = %v, %v", on, err)
		}
		result("PASS", "disabled %s", autoID)
	case "autostart-bad":
		// An ID that would leave the autostart folder is refused (#241).
		for _, id := range []string{"../radtest-escaped", "a/b", "..", ""} {
			if err := autostart.Enable(ctx, autostart.App{ID: id, Exec: []string{"/usr/bin/true"}}); err == nil {
				result("FAIL", "Enable(%q) was accepted", id)
			}
			if err := autostart.Disable(ctx, id); err == nil {
				result("FAIL", "Disable(%q) was accepted", id)
			}
		}
		result("PASS", "IDs with .. or / were refused (%s)", runtime.GOOS)
	default:
		fmt.Println("unknown command")
		os.Exit(2)
	}
}
GOEOF
}
BUILT=""
need_bin() { # name -> 0 when $BIN/name is built (once per run)
  local name="$1" rc
  case " $BUILT " in *" $name "*) return 0 ;; esac
  CUR_LOG="${CUR_LOG:-$LOGDIR/build.log}"
  echo "Building $name ..."
  case "$name" in
    widgets) ( cd "$UI" && go build -o "$BIN/widgets" ./examples/widgets ) ;;
    desktop-smoke) ( cd "$UI" && go build -o "$BIN/desktop-smoke" ./examples/desktop-smoke ) ;;
    notes) ( cd "$UI" && go build -o "$BIN/notes" ./apps/notes ) ;;
    wlinfo) ( cd "$UI" && go build -o "$BIN/wlinfo" ./examples/wlinfo ) ;;
    uicheck) write_uicheck; ( cd "$UI" && go build -o "$BIN/uicheck" ./zz_radtest121/uicheck ); rc=$?
             [ "$rc" = 0 ] && [ "$OSNAME" = fedora ] && ( cd "$UI" && GOARCH=386 go build -o "$BIN/uicheck386" ./zz_radtest121/uicheck )
             rm -rf "$UI/zz_radtest121"; (exit $rc) ;;
    syscheck) write_syscheck; ( cd "$LIB" && go build -o "$BIN/syscheck" ./zz_radtest121/syscheck ); rc=$?
              rm -rf "$LIB/zz_radtest121"; (exit $rc) ;;
  esac >>"$CUR_LOG" 2>&1
  rc=$?
  if [ "$rc" != 0 ]; then echo "ERROR: building $name failed (see $CUR_LOG)"; tail -n 20 "$CUR_LOG"; return 1; fi
  BUILT="$BUILT $name"
}

# launch KEY [env...]: starts a demo app in the background. Sets APP_PID/APP_KEY/APP_LOG.
launch() {
  local key="$1" bin args=""; shift
  case "$key" in
    widgets)     bin=widgets ;;
    widgets_rtl) bin=widgets; args="-dir rtl" ;;
    widgets_dbg) bin=widgets ;;
    notes)       bin=notes; args="-dir $BASE/notes" ;;
    notes_rename) bin=notes; args="-dir $BASE/notes-rename" ;;
  esac
  need_bin "$bin" || return 1
  APP_LOG="$LOGDIR/app-$key.log"
  echo "Starting: $* $bin $args   (the window appears in a few seconds)"
  # shellcheck disable=SC2086
  ( exec env "$@" "$BIN/$bin" $args ) </dev/null >"$APP_LOG" 2>&1 &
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

to_clipboard() { # file: puts its contents on the clipboard
  if [ "$OSNAME" = mac ]; then pbcopy < "$1"
  elif command -v wl-copy >/dev/null 2>&1; then wl-copy < "$1"
  else echo "(wl-copy is missing: install it with  sudo dnf install -y wl-clipboard  and run this item again)"; return 1; fi
}
# Test data for #115: a 10 MB file of code, a 5 MB single line, and (for Orca) a short line then the long line.
make_big_files() {
  [ -s "$BASE/big-10MB.txt" ] || awk 'BEGIN{for(i=0;i<140000;i++)printf "func f%d(x int) int { return x * %d } // line %d of the big file\n",i,i%1000,i+1}' > "$BASE/big-10MB.txt"
  [ -s "$BASE/long-5MB.txt" ] || awk 'BEGIN{n=0;for(i=0;n<5242880;i++){s=sprintf("var a%d=function(b){return b+%d};",i,(i*7)%1000);printf "%s",s;n+=length(s)}}' > "$BASE/long-5MB.txt"
  [ -s "$BASE/orca-lines.txt" ] || { printf 'short first line\n'; cat "$BASE/long-5MB.txt"; } > "$BASE/orca-lines.txt"
}

ask_result() { # sets ANS_RES ANS_NOTE
  local a
  while :; do
    printf 'Did everything match "You should see"? [y]es / [n]o / [s]kip: '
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
ask_yesno() { # question -> 0 for yes
  local a
  while :; do
    printf '%s [y/n]: ' "$1"
    read -r a </dev/tty
    case "$a" in y|Y|yes|YES|Yes) return 0 ;; n|N|no|NO|No) return 1 ;; esac
  done
}
pause() { printf '%s' "$1"; read -r _x </dev/tty; }
show_item_text() { # id
  item_text "$1" | show_instr
  echo "----------------------------------------------------------------------"
}

# item_text ID: the instructions for an item (same text as v1.3.0-smoke-tests.md).
item_text() {
  case "$1" in
    F12) cat <<'EOF'
What to do: only look. This script now sets your screen scale to 125% (with a KDE command), opens the test window "radui desktop smoke" for about 25 seconds, then does the same at 150%, and at the end puts your scale back to what it was. The screen may flicker each time. If your screen has no 125% or 150% step and the script says so, press s (skip) and write that in the notes.
While each test window is open, look at the text in it.
You should see:
- Both times: the text and lines in the test window are sharp, not blurry or doubled.
- The script checks by itself that the window reports scale 1.25 and then 1.5, and that your scale is back to what it was at the end.
It's a FAIL if:
- the text is blurry or doubled at 125% or 150%;
- the window is cut off at its right or bottom edge.
EOF
    ;;
    F13) cat <<'EOF'
What to do: only look. This script sends one notification titled "radtest notification" now. Its icon is a picture file in a folder whose name has a space, and the file name has % and # in it (a b/100%#.png).
1. Look at the bottom right of the screen for the notification (it stays about 20 seconds). If you miss it, it is in the notification history: click the bell or the clock at the right end of the bottom panel..
You should see: a notification with the title "radtest notification", the text "This is the radlib smoke test. Icon: 100%#.png", and a small picture at its left (the script copied it from an app icon on your system, so it may show any app's icon).
It's a FAIL if: no notification appears, or it shows no picture, or a blank or broken-picture square instead.
Last part. The script then asks "OK to restart the panel now?". Answer y. The bar at the bottom of the screen (the panel) disappears and comes back within a few seconds, and small test notifications pop up meanwhile; ignore them.
You should see: the panel comes back by itself within 30 seconds, and this terminal prints a line starting with "RESULT PASS".
It's a FAIL if: the panel does not come back within 30 seconds, or the terminal prints "RESULT FAIL" or "panic".
EOF
    ;;
    F14) cat <<'EOF'
What to do: only look. This script adds a start-at-login entry named "radtest smoke" (when it runs, it only creates a small file), checks it by itself, and opens System Settings on the Autostart page.
1. If System Settings did not open by itself, open it from the application menu (the KDE start button at the bottom left), click "Startup and Shutdown" in the list on the left, then click "Autostart". (If the window already shows a list headed "Autostart", you are there.)
2. Look at the list of programs or scripts on that page.
3. Close System Settings.
You should see: an entry named "radtest smoke" in the list. (The script also checks by itself that the file ~/.config/autostart/win.radon.radtest-smoke.desktop exists.)
It's a FAIL if: there is no "radtest smoke" entry.
After you answer, the script removes the entry again and checks that it is gone.
EOF
    ;;
    F15) cat <<'EOF'
What to do (this script has put a test icon, a smiley face, in the system tray: the row of small icons at the right end of the panel, next to the clock):
1. Find the smiley face. If you do not see it, click the small upward arrow (^) in that row to show the hidden icons.
2. Hold the mouse still over the smiley for 2 seconds.
3. Right-click the smiley. A small menu opens.
4. Click "Hello" in that menu.
5. Right-click the smiley again and click "Quit radtest".
You should see:
- Step 2: a tooltip that says "radtest tray icon".
- Step 3: a menu with the entries "Hello" and "Quit radtest", with a line between them.
- Step 5: the smiley disappears from the tray within about 2 seconds.
It's a FAIL if:
- no smiley appears in the tray (also not under the ^ arrow);
- the menu is missing, or has other entries;
- the smiley stays after you click Quit radtest.
The script also checks by itself that the test program saw your clicks on Hello and Quit radtest.
EOF
    ;;
    F16) cat <<'EOF'
What to do. This script opens a Dolphin window (the KDE folder viewer) showing a folder with one file, drag-me.txt, and then two small test windows: a RED one titled "RED: hold the file over me" and a GREEN one titled "GREEN: drop the file here".
1. When Dolphin has opened, click this terminal window and press Return. The RED and GREEN windows open.
2. If windows cover each other, move them (drag their title bars) so that you can see Dolphin, the RED window and the GREEN window.
3. In Dolphin, press and hold the left mouse button on drag-me.txt.
4. Keep holding the button and move the mouse onto the RED window. Keep it there. About 3 seconds later the RED window closes by itself.
5. Keep holding the button, move the mouse onto the GREEN window, and let go of the button there.
6. Close Dolphin.
The question at the end is only: did the RED window close by itself while you held the file over it? Answer y if it did, n if it did not. The script reads the GREEN result by itself.
You should see:
- Step 4: the RED window closes while you are still holding the file over it.
- Step 5: the GREEN window closes by itself right after you let go, and this terminal prints a line starting with "RESULT PASS dropped on GREEN".
It's a FAIL if:
- the RED window does not close by itself in step 4;
- the test program crashes (this terminal shows "panic", "fatal error" or "RESULT FAIL");
- nothing happens when you let go over GREEN. (After 2 minutes without a drop the script gives up and writes NOT RUN; then say what happened.)
EOF
    ;;
    F17) cat <<'EOF'
Needs your hands and ears (turn the sound up). This script has started the Orca screen reader, and copied two lines of text to the clipboard: a short first line, "short first line", and a 5 MB second line (var a0=function(b){return b+0}; and so on, with no line break).
What to do (the "widgets" window is open):
1. Click the tab "Code". Click inside the code editor (the white area with line numbers).
2. Press Ctrl-A, then Ctrl-V. Wait until the text appears (a few seconds at most). If Orca starts reading a long text aloud, press the Ctrl key once to stop it.
3. Press Ctrl-Home: the cursor goes to the start of "short first line".
4. Press the Down arrow once. Listen. Press the Ctrl key to stop the reading after a few words.
5. Press the Right arrow key three times, slowly. Listen after each press.
6. Press End. Then press the Left arrow key once. Listen.
7. Press the Up arrow once. Listen.
You should see (hear):
- Step 4: Orca starts reading the long line from its beginning ("var a zero equals function b ...").
- Step 5: each press makes Orca say one short sound or one letter or word. The exact spoken word does not matter; it is a PASS as long as Orca speaks something short after each press and does not start reading the whole line.
- Step 6: Orca says something short again (not the whole line).
- Step 7: Orca says "short first line" (or something very close to it).
- The window keeps responding the whole time: the cursor moves as you press keys.
It's a FAIL if:
- Orca says nothing at all after a key press, or says "blank" in step 4 or 7;
- the window or Orca stops responding for more than about 5 seconds.
After you answer, the script turns Orca off again. If Orca is still talking after the script has finished, press Super+Alt+S (Meta+Alt+S) to stop it, or run: orca --quit
EOF
    ;;
    F18) cat <<'EOF'
Part 1, a big file. This script has copied a 10 MB test file (140,000 lines of code) to the clipboard.
What to do (the "widgets" window is open):
1. Click the tab "Code".
2. Click anywhere inside the code editor (the white area with line numbers). Press Ctrl-A, then Ctrl-V. Wait until the new code appears (a few seconds at most).
3. Press Ctrl-End to jump to the last line. Type: hello   then press Backspace five times.
4. Press Ctrl-Home to jump to the first line. Type: hello   then press Backspace five times.
5. Scroll down and up quickly for about 5 seconds (mouse wheel, or two fingers on the touchpad).
You should see:
- Step 2: the code appears within about 5 seconds; the window does not freeze for longer.
- Steps 3 and 4: each letter shows up as soon as you press the key, and each Backspace removes one at once, with no wait of more than about half a second.
- Step 5: the text follows the scrolling smoothly.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or letters appear in bursts, at the end or the start of the file;
- the window freezes for more than about 5 seconds, or the text gets garbled.
EOF
    ;;
    F18B) cat <<'EOF'
Part 2, one very long line. This script has now copied a single 5 MB line (the text var a0=function(b){return b+0}; and so on, all on one line) to the clipboard.
What to do (same window, still on the tab "Code"):
1. Click inside the code editor. Press Ctrl-A, then Ctrl-V. Wait until the line appears (a few seconds at most).
2. Press End to jump to the end of the line. Type: hello   then press Backspace five times.
3. Press Home to jump to the start of the line. Type: hello   then press Backspace five times.
4. Hold the Right arrow key down for about 3 seconds, then let go.
You should see:
- Step 1: the line appears within about 5 seconds.
- Steps 2 and 3: each letter and each Backspace shows at once, with no wait of more than about half a second.
- Step 4: the cursor moves smoothly along the line and stops as soon as you let go.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or the cursor keeps moving for more than 1 second after you let go of the Right arrow key;
- the window freezes for more than about 5 seconds, or the text gets garbled.
EOF
    ;;
    FG1) cat <<'EOF'
What to do (the "widgets" window opens in right-to-left mode, which is a mirror image of the normal layout):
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
    FG2) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
1. Click the tab "More". At the top are two things side by side: a month calendar and a colour picker.
2. Calendar: look at the row of day names (Sun Mon Tue ...) above the dates and at the two small arrows beside the month name. Click the arrow at the right end of that row once.
3. Colour picker: under its big coloured square are a round colour dot and two thin bars (the upper one is a rainbow, the lower one is a chequered fade). Click the far right end of the rainbow bar. Then hold the Shift key and press the Left arrow key 6 times.
4. Click the tab "Controls". Find the heading "Values": below it is a slider with a round knob and a number at its other end (it starts at 40). Click the knob once (the number may change by 1 or 2), note the number, then press the Left arrow key once.
5. Find the toolbar: the row of small picture buttons just under the title bar of the "widgets" window (it also holds the Search box, the trash can and the gear). In it, hover the mouse over each of the two curved-arrow icons for 1 second until a tooltip says Undo, then Redo. Look at which way each arrow head points: [l]eft or [r]ight.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Ctrl-A to select its text, type: -5 and look at the box, then press Return and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. Clicking the arrow at the right end makes the month name change to the EARLIER month (for example December becomes November). The left arrow goes to the LATER month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot red. Six Shift+Left presses turn the dot from red to yellow or orange and move the bar's knob to the left.
- Step 4: the blue fill runs from the right edge of the slider to the knob. After you press Left once, the number is one higher than before and the knob moved a little to the left.
- Step 5: in the row of small icons under the window's title bar, the Undo arrow head points [r]ight and the Redo arrow head points [l]eft (the opposite of a normal window, where Undo points left). The whole window is flipped on purpose in this check; that is not a bug.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Return the box changes to 1. That is correct, PASS: 1 is the lowest number the box accepts.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the Undo arrow head points left (same as a normal window);
- the slider knob moves the wrong way (after Left the number is lower or the knob moves right);
- the red end of the rainbow is not at the right end, or the dot is not red after you click it;
- the Copies box shows 5- or does not go back to 1 after Return, or shows 34 12 in step 7.
EOF
    ;;
    FG3) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
You do not need to read Arabic or Hebrew: look only at whether any letter is cut off, not at what the words say.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Ctrl-A to select everything, then press Ctrl-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the right edge of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every row of text (one row is one line of text as you see it on screen; the paste makes about 3 to 6 rows) sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- the text looks garbled or words overlap each other.
EOF
    ;;
    FG4) cat <<'EOF'
What to do (the "widgets" window opens in normal left-to-right mode). There are four parts. For each part check "You should see" before you go on. Answer y at the end only if all four parts matched.
Part A, typing and indenting.
1. Click the tab "Code". You see a code editor (white area with line numbers) with a short Go program. Above it: two ticked boxes (Indent with tabs, Line numbers), a button "Load 20,000 lines" and, at the right, a label "Ln 1, Col 1".
2. Click at the end of line 7 (the line "for i, n := range names {"). Press Return. Look at the label above the editor.
3. On that new empty line type: if x {}  then press the Left arrow key once (the cursor is between the braces) and press Return.
4. Drag the mouse over the three lines you made in step 3 (lines 8, 9 and 10) to select them. Press the Tab key once. Then press Shift-Tab once.
5. Press Ctrl-Z 5 times. Then press Ctrl-Shift-Z 5 times.
You should see:
- Step 2: the new line is indented under the "f" of fmt in the line below, and the label says Ln 8, Col 9.
- Step 3: three lines: "if x {", an indented empty line with the cursor, and "}" under the "if". (The editor never adds a closing brace by itself; it only moves a brace that is already there.)
- Step 4: all three lines move one step right with Tab, and back with Shift-Tab.
- Step 5: the text after the 5 presses of Ctrl-Shift-Z looks the same as it did before you pressed Ctrl-Z.
It's a FAIL if:
- the indentation in step 2 or 3 is different from the above;
- Tab or Shift-Tab does not move all three lines;
- the text in step 5 is different from before (lines missing, doubled or in a different place).
Part B, dark mode.
6. Click View in the menu bar under the window's title bar, then "Dark mode". Look at the editor. Click View, then "Dark mode" again.
You should see: the editor turns dark with light text and coloured words; it is light again after the second click.
It's a FAIL if: the editor stays light, or the text becomes unreadable (dark on dark).
Part C, 20,000 lines, scrolling.
7. Click the button "Load 20,000 lines". Look at the status bar at the bottom of the window. Then press Ctrl-End. Wait 2 seconds.
8. Press Ctrl-Home. Click at the end of the first line and hold down a letter key until about 100 letters are typed, so that a thin horizontal scroll bar appears at the bottom edge of the editor. Then scroll the editor up and down, and diagonally for about 10 seconds (two fingers on the trackpad, or hold Shift and use the mouse wheel). While you scroll, look at the strip of about 1 centimetre just above that horizontal scroll bar.
9. Click View in the menu bar, then "Right to left" (the window mirrors). Repeat the scrolling of step 8. Click View, then "Right to left" again to switch back.
You should see:
- Step 7: the status bar says "Loaded a 20,000-line file"; the view jumps to the end within 1 second; the label reads Ln 20001, Col 1; colours are on the lines at once or within a couple of seconds.
- Steps 8 and 9: the strip above the horizontal scroll bar stays plain: no thin odd line, no flicker, no stray dots, in both layouts.
It's a FAIL if:
- jumping to the end in step 7 freezes the window for more than 1 second;
- a thin line, flicker or stray dots show in the strip above the horizontal scroll bar.
Part D, selecting and one very long line.
10. Click in the editor. Hold Shift and press the Right arrow key 5 times. Look at the label above the editor. Then (still holding Shift) press the Left arrow key once and look at the label again.
11. This script has copied a 2 MB single line to the clipboard (x=1; repeated 500000 times, all on one line). Click in the editor, press Ctrl-A, then Ctrl-V. Then type a few letters, press the Backspace key, Home, End and the arrow keys at the start, the middle and the end of the line, and drag the horizontal scroll bar sideways.
You should see:
- Step 10: the label ends with (5 selected), and after the Left arrow with (4 selected).
- Step 11: each key press shows its result without a wait of more than about half a second; the text stays what you typed.
It's a FAIL if:
- the label does not say 5 selected and then 4 selected;
- in step 11 a key press takes more than about half a second to show, or the text goes wrong.
EOF
    ;;
    FG5) cat <<'EOF'
What to do (the "widgets" window opens in normal left-to-right mode):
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
    M9) cat <<'EOF'
What to do (the "widgets" window is open):
1. Look at the top right of the screen for the small input-source icon (it shows A or ABC, or a flag; it is in the menu bar at the very top of the screen, near the clock). Click it and choose Japanese (Romaji / Hiragana). The icon should now show a Japanese character. (If Japanese is not in the list: System Settings > Keyboard > Input Sources > Edit... > + > Japanese.)
2. In the "widgets" window click the tab "Text" (second tab). Click the box that says "Your name". Type: nihon
3. Press Return to accept the Japanese letters, then press Cmd-A and the delete key to empty the box.
4. Click the box that says "Password" (right of "Your name"). Look at the input icon at the top right of the screen, then type: nihon
5. Click the "Your name" box again. Look at the icon, then type: nihon
You should see:
- Step 2: the box shows Japanese letters (like にほん), and the icon is Japanese.
- Step 4: the icon changes to A or ABC when the Password box gets the cursor, and typing nihon gives five plain dots, with no Japanese letters and no floating list of word choices.
- Step 5: the icon goes back to Japanese, and typing nihon gives Japanese letters again.
It's a FAIL if:
- the icon stays on A/ABC after you click back in the "Your name" box;
- Japanese letters or a floating list of word choices show up in the Password box;
- the Password box shows anything other than dots.
EOF
    ;;
    M10) cat <<'EOF'
What to do (the "widgets" window is open; this is the same demo as the last check):
1. Look at the input-source icon at the top right of the screen and remember what it shows now.
2. In the "widgets" window click the tab "Text". Click the box "Your name". Press the Tab key once: the blue outline moves to the Password box. Type: abc (three dots appear).
3. With the cursor still in the Password box press Cmd-W.
4. Look at the screen: the window, and the input icon at the top right.
You should see:
- The "widgets" window closes right away; no spinning wheel, no error box.
- The input icon at the top right shows what it showed in step 1 (it is not blank and not stuck on something different). Clicking into any other app and typing gives normal letters.
It's a FAIL if:
- the window does not close, or the window freezes;
- the input icon is blank or different from step 1, or typing in another app is wrong.
EOF
    ;;
    M11) cat <<'EOF'
What to do (the "widgets" window is open; this script saves what the demo prints to a file, you do not need to look at it):
1. Click the tab "Text". Click the box labelled "Password" (right of "Your name").
2. Press Control-Cmd-Space (hold Control and Cmd, tap Space). If nothing opens, use the menu bar: Edit > Emoji & Symbols. If the emoji picker opens, double-click any yellow face. If the picker is still open, press Escape.
3. Look at the Password box.
4. Click the box "Your name". Press Cmd-A, then the Delete key. The box is now empty (no letters in it).
5. Press Control-Cmd-Space (or Edit > Emoji & Symbols). The emoji picker opens. Double-click any yellow face (a smiley). If the picker is still open, press Escape. Look at the "Your name" box: one more face is in it.
6. Do step 5 four more times (5 tries in all). Count the faces in the "Your name" box.
7. Close the "widgets" window (click the red dot at its top left), then answer below.
You should see:
- Step 3: the Password box looks the same as before step 2: no new dot and no emoji. (macOS does not let the emoji picker type into password boxes. The picker may not open at all in the Password box: that is correct, PASS.)
- Step 6: exactly 5 faces in the "Your name" box, one for each try.
It's a FAIL if:
- a dot or an emoji appears in the Password box in step 3;
- the "Your name" box holds any number of faces other than 5 at the end. Write how many there were in the notes. The script adds the matching log lines to the report by itself.
EOF
    ;;
    M12) cat <<'EOF'
What to do (the "Notes" window is open. This script made a new notes folder for this check, ~/radtest-1.3.0/notes-rename, with one note in it called "shopping" whose text is: milk and eggs):
1. In the list on the left side of the Notes window, click "shopping" once.
2. Click File in the top bar of the screen, then click Rename... (Rename followed by three dots).
3. A small box titled "Rename" opens, with the word shopping already selected in it. Type: Shopping   (with a capital S), then click the "Rename" button in that box.
4. Look at the list on the left and at the note's text.
5. Close the Notes window: click the red dot at its top left.
You should see:
- Step 3: the box closes, and no box titled "Cannot rename" appears.
- Step 4: the list shows "Shopping" with a capital S, once (not twice), and the note still says: milk and eggs
- After you answer, the script checks the notes folder by itself: it must hold exactly one note file, named Shopping.md, still holding "milk and eggs".
It's a FAIL if:
- a box titled "Cannot rename" appears;
- the list still shows "shopping" with a small s, shows the note twice, or the note is gone or empty.
EOF
    ;;
    M13) cat <<'EOF'
Part 1, a big file. This script has copied a 10 MB test file (140,000 lines of code) to the clipboard.
What to do (the "widgets" window is open):
1. Click the tab "Code".
2. Click anywhere inside the code editor (the white area with line numbers). Press Cmd-A, then Cmd-V. Wait until the new code appears (a few seconds at most).
3. Hold Cmd and press the Down arrow to jump to the last line. Type: hello   then press the delete key five times (the key above Return).
4. Hold Cmd and press the Up arrow to jump to the first line. Type: hello   then press the delete key five times (the key above Return).
5. Scroll down and up quickly for about 5 seconds (two fingers on the trackpad).
You should see:
- Step 2: the code appears within about 5 seconds; the window does not freeze for longer.
- Steps 3 and 4: each letter shows up as soon as you press the key, and each press of the delete key removes one at once, with no wait of more than about half a second.
- Step 5: the text follows the scrolling smoothly.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or letters appear in bursts, at the end or the start of the file;
- the window freezes for more than about 5 seconds, or the text gets garbled.
EOF
    ;;
    M13B) cat <<'EOF'
Part 2, one very long line. This script has now copied a single 5 MB line (the text var a0=function(b){return b+0}; and so on, all on one line) to the clipboard.
What to do (same window, still on the tab "Code"):
1. Click inside the code editor. Press Cmd-A, then Cmd-V. Wait until the line appears (a few seconds at most).
2. Hold Cmd and press the Right arrow to jump to the end of the line. Type: hello   then press the delete key five times (the key above Return).
3. Hold Cmd and press the Left arrow to jump to the start of the line. Type: hello   then press the delete key five times (the key above Return).
4. Hold the Right arrow key down for about 3 seconds, then let go.
You should see:
- Step 1: the line appears within about 5 seconds.
- Steps 2 and 3: each letter and each press of the delete key shows at once, with no wait of more than about half a second.
- Step 4: the cursor moves smoothly along the line and stops as soon as you let go.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or the cursor keeps moving for more than 1 second after you let go of the Right arrow key;
- the window freezes for more than about 5 seconds, or the text gets garbled.
EOF
    ;;
    M14) cat <<'EOF'
What to do (the "widgets" window is open):
1. Look at the top bar of the screen (the Mac menu bar, the one with the Apple logo at its left end).
2. Click File in that top bar. Look at the list, then press Escape.
3. Click Help in that top bar, then click About. A small box titled About opens over the window. Click OK in it.
4. Look at the "widgets" window just under its title bar.
You should see:
- Step 1: after the Apple logo come the bold name "widgets", then File, Edit, View, Window and Help.
- Step 2: the list shows New, Open..., Save As... and Recent (Open and Save As end with three dots).
- Step 3: the About box opens, and closes when you click OK.
- Step 4: no row of menu names (File, Edit, View) in the window. The row of small picture buttons, the Search box, the trash can and the gear there is the demo's toolbar; it is meant to be there.
It's a FAIL if:
- File, Edit, View, Window or Help is missing from the top bar;
- the window has its own row of File / Edit / View menu names;
- About does nothing, or OK does not close the box.
EOF
    ;;
    M15) cat <<'EOF'
What to do (the "Notes" window is open; its notes are stored in ~/radtest-1.3.0/notes):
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
    MG2) cat <<'EOF'
What to do (the "widgets" window opens in right-to-left mode, a mirror image of the normal layout):
1. Click the tab "More". At the top are two things side by side: a month calendar and a colour picker.
2. Calendar: look at the row of day names (Sun Mon Tue ...) above the dates and at the two small arrows beside the month name. Click the arrow at the right end of that row once.
3. Colour picker: under its big coloured square are a round colour dot and two thin bars (the upper one is a rainbow, the lower one is a chequered fade). Click the far right end of the rainbow bar. Then hold the Shift key and press the Left arrow key 6 times.
4. Click the tab "Controls". Find the heading "Values": below it is a slider with a round knob and a number at its other end (it starts at 40). Click the knob once (the number may change by 1 or 2), note the number, then press the Left arrow key once.
5. Find the toolbar: the row of small picture buttons just under the title bar of the "widgets" window (it also holds the Search box, the trash can and the gear). In it, hover the mouse over each of the two curved-arrow icons for 1 second until a tooltip says Undo, then Redo. Look at which way each arrow head points: [l]eft or [r]ight.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Cmd-A to select its text, type: -5 and look at the box, then press Return and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. Clicking the arrow at the right end makes the month name change to the EARLIER month (for example December becomes November). The left arrow goes to the LATER month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot red. Six Shift+Left presses turn the dot from red to yellow or orange and move the bar's knob to the left.
- Step 4: the blue fill runs from the right edge of the slider to the knob. After you press Left once, the number is one higher than before and the knob moved a little to the left.
- Step 5: in the row of small icons under the window's title bar, the Undo arrow head points [r]ight and the Redo arrow head points [l]eft (the opposite of a normal window, where Undo points left). The whole window is flipped on purpose in this check; that is not a bug.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Return the box changes to 1. That is correct, PASS: 1 is the lowest number the box accepts.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the Undo arrow head points left (same as a normal window);
- the slider knob moves the wrong way (after Left the number is lower or the knob moves right);
- the red end of the rainbow is not at the right end, or the dot is not red after you click it;
- the Copies box shows 5- or does not go back to 1 after Return, or shows 34 12 in step 7.
EOF
    ;;
    MG3) cat <<'EOF'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
You do not need to read Arabic or Hebrew: look only at whether any letter is cut off, not at what the words say.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Cmd-A to select everything, then press Cmd-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the bottom-right corner of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every row of text (one row is one line of text as you see it on screen; the paste makes about 3 to 6 rows) sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- the text looks garbled or words overlap each other.
EOF
    ;;
  esac
}

# ======================================================================
# Automatic items
# ======================================================================

short_tests() { # id
  local id="$1" bad notes="" res=PASS repo
  begin_item "$id"
  for repo in radlib-go radui-go; do
    runlog "$BASE/$repo" go test -short -count=1 ./...
    bad=$(grep -E 'FAIL|panic' "$STEP_OUT" | wc -l | tr -d ' ')
    if [ "$LAST_RC" -ne 0 ] || [ "$bad" -ne 0 ]; then
      res=FAIL; notes="$notes $repo: exit $LAST_RC, $bad FAIL/panic line(s)."
    fi
  done
  [ "$res" = PASS ] && notes="no FAIL/panic lines in either repo"
  [ "$OSNAME" = mac ] && [ "$res" = FAIL ] && notes="$notes (If macOS asked for access, say so.)"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_M2() {
  local id=M2 res=PASS notes="" n t
  begin_item "$id"
  CF_DIR=$(mktemp -d "$BASE/casefold.XXXXXX")
  runlog "$LIB" env RADLIB_FILEOP_CASEFOLD_DIR="$CF_DIR" go test -count=1 -v -run CaseInsensitive ./sys/fileop
  n=$(grep -c '^--- PASS' "$STEP_OUT")
  if [ "$LAST_RC" -ne 0 ]; then res=FAIL; notes="go test exit $LAST_RC."; fi
  for t in TestCaseInsensitiveDestination TestCaseInsensitiveMerge TestCaseInsensitiveExistingFolderIsAsked; do
    grep -q "^--- PASS: $t " "$STEP_OUT" || { res=FAIL; notes="$notes $t did not PASS."; }
  done
  if grep -q 'SKIP' "$STEP_OUT"; then res=FAIL; notes="$notes SKIP seen (the disk may be case-sensitive; say so)."; fi
  [ "$res" = PASS ] && notes="$n PASS lines, no SKIP"
  rm -rf "$CF_DIR"; CF_DIR=""
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_M3() {
  local id=M3 res=PASS notes="" t
  begin_item "$id"
  echo "Small windows open and close by themselves for about a minute. Please do not click or type until this item prints PASS or FAIL."
  runlog "$UI" env RADUI_E2E=1 RADUI_COCOA_DEBUG=1 go test -count=1 -v -run 'TestCocoa(Window|Clipboard|Menu|Password|IME|CloseComposing)E2E' ./window
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="window tests: exit $LAST_RC."; }
  for t in TestCocoaWindowE2E TestCocoaClipboardE2E TestCocoaMenuE2E TestCocoaPasswordE2E TestCocoaIMEE2E TestCocoaCloseComposingE2E; do
    grep -q "^--- PASS: $t " "$STEP_OUT" || { res=FAIL; notes="$notes $t did not PASS."; }
  done
  if ! grep 'radui ime' "$STEP_OUT" | grep -q 'chars hidden in password field>'; then
    res=FAIL; notes="$notes #81: no 'chars hidden in password field' line."
  fi
  if grep -q 'did not become key' "$STEP_OUT"; then
    res=FAIL; notes="$notes A test window did not come to the front, so its keyboard part was skipped: run again with --only M3 and leave the Mac alone while it runs."
  fi
  grep -q 'source restore not checked' "$STEP_OUT" && notes="$notes (No Japanese input source installed, so the test could not check #61's input-source return; M9 checks it by hand.)"
  runlog "$UI" go test -count=1 -v -run 'TestLive' ./platform/darwin
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="$notes platform/darwin: exit $LAST_RC."; }
  grep -q '^--- PASS: TestLiveGoStringKeepsNUL ' "$STEP_OUT" || { res=FAIL; notes="$notes #164: TestLiveGoStringKeepsNUL did not PASS."; }
  [ "$res" = PASS ] && notes="all 6 window tests and the NUL test PASS; password text hidden in the debug log${notes:+;$notes}"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

# uicheck_run CMD...: runs the helper; sets HRES (PASS/FAIL/NOTRUN) and HNOTE.
uicheck_run() {
  runlog "$BASE" "$BIN/uicheck" "$@"
  local r; r=$(result_line)
  HRES=${r%% *}; HNOTE="$1: ${r#* }"
  [ -z "$r" ] && { HRES=FAIL; HNOTE="$1: no RESULT line (exit $LAST_RC; crashed?)"; }
  grep -qE 'panic|fatal error|SIGSEGV|SIGBUS' "$STEP_OUT" && { HRES=FAIL; HNOTE="$HNOTE; crash text in the output"; }
}
syscheck_run() {
  runlog "$BASE" "$BIN/syscheck" "$@"
  local r; r=$(result_line)
  HRES=${r%% *}; HNOTE="$1: ${r#* }"
  [ -z "$r" ] && { HRES=FAIL; HNOTE="$1: no RESULT line (exit $LAST_RC)"; }
}
# combine RES NOTES: folds HRES/HNOTE into the item's result.
fold_res() {
  case "$HRES" in
    PASS) ;;
    NOTRUN) [ "$res" = PASS ] && res=SKIP ;;
    *) res=FAIL ;;
  esac
  notes="${notes:+$notes; }$HNOTE"
}

item_M4() {
  local id=M4 res=PASS notes="" n
  begin_item "$id"
  need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" auto; return; }
  echo "A small window opens, grows to full size and closes by itself (twice)."
  uicheck_run fb; fold_res
  uicheck_run clip-nul; fold_res
  # Text with a NUL copied by another app (pbcopy) must arrive whole too.
  printf 'x\000y' | pbcopy
  n=$(pbpaste | wc -c | tr -d ' ')
  if [ "$n" = 3 ]; then
    uicheck_run clip-read 3; fold_res
  else
    notes="$notes; pbcopy itself kept $n of 3 bytes, so the copy-from-another-app part was not checked"
  fi
  printf '' | pbcopy
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

notes_case_tests() { # id
  local id="$1" res=PASS notes=""
  begin_item "$id"
  runlog "$UI" go test -count=1 -v -run 'TestRenameCaseOnly' ./apps/notes
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="exit $LAST_RC."; }
  grep -q '^--- PASS: TestRenameCaseOnlyOfOwnFile ' "$STEP_OUT" || { res=FAIL; notes="$notes TestRenameCaseOnlyOfOwnFile did not PASS."; }
  if grep -q '^--- SKIP: TestRenameCaseOnlyDoesNotOverwrite ' "$STEP_OUT"; then
    notes="${notes}renaming a note to a case-only variant works; the overwrite test skipped as expected (this disk ignores case)"
  elif grep -q '^--- PASS: TestRenameCaseOnlyDoesNotOverwrite ' "$STEP_OUT"; then
    notes="${notes}both tests PASS (this disk is case-sensitive)"
  else
    res=FAIL; notes="$notes TestRenameCaseOnlyDoesNotOverwrite failed."
  fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

# bench_115 id: CodeEditor speed on this machine. Fails when one key press,
# delete or scroll step takes over 50 ms, or opening takes over 5 s.
bench_115() {
  local id="$1" res=PASS notes="" bad
  begin_item "$id"
  echo "This takes 1 to 3 minutes."
  runlog "$UI" go test -run '^$' -bench 'BenchmarkCodeEditorBig/(file10MB|line5MB)/' -benchtime 5x ./widget
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="exit $LAST_RC."; }
  bad=$(awk '$1 ~ /^BenchmarkCodeEditorBig\// {
      n=$1; sub(/-[0-9]+$/, "", n); sub(/^BenchmarkCodeEditorBig\//, "", n); ms=$3/1e6
      lim = (n ~ /\/open$/) ? 5000 : 50
      if (ms > lim) printf "%s %.0f ms (limit %d); ", n, ms, lim
    }' "$STEP_OUT")
  summary=$(awk '$1 ~ /^BenchmarkCodeEditorBig\// {
      n=$1; sub(/-[0-9]+$/, "", n); sub(/^BenchmarkCodeEditorBig\//, "", n); ms=$3/1e6
      if (n ~ /\/open$/) o = o sprintf("%s %.0f ms, ", n, ms); else if (ms > m) { m = ms; w = n }
      c++ }
      END { printf "%d steps; %sslowest edit/scroll step %s %.1f ms", c, o, w, m }' "$STEP_OUT")
  grep -q '^BenchmarkCodeEditorBig/' "$STEP_OUT" || { res=FAIL; notes="$notes no benchmark lines."; }
  [ -n "$bad" ] && { res=FAIL; notes="$notes too slow: $bad"; }
  notes="${notes:+$notes }$summary"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_M7() {
  local id=M7 res=PASS notes="" plist marker uid i
  begin_item "$id"
  echo "macOS may show a notification 'Background Items Added' during this item; that is expected."
  need_bin syscheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" auto; return; }
  plist="$HOME/Library/LaunchAgents/win.radon.radtest-smoke.plist"
  marker="$BASE/autostart-ran"; rm -f "$marker"; uid=$(id -u)
  syscheck_run autostart-bad; fold_res
  syscheck_run autostart-on "$marker"; fold_res
  if [ -f "$plist" ]; then
    runlog "$BASE" plutil -lint "$plist"
    [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="$notes; plutil says the plist is broken"; }
    # Load it the way login would; RunAtLoad runs /usr/bin/touch MARKER at once.
    launchctl bootout "gui/$uid/win.radon.radtest-smoke" >/dev/null 2>&1   # left over from an earlier run
    runlog "$BASE" launchctl bootstrap "gui/$uid" "$plist"
    i=0; while [ ! -f "$marker" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
    if [ -f "$marker" ]; then notes="$notes; launchd loaded the entry and ran it"
    else res=FAIL; notes="$notes; launchd did not run the entry within 10 s (bootstrap exit $LAST_RC)"; fi
    runlog "$BASE" launchctl bootout "gui/$uid/win.radon.radtest-smoke"
  else
    res=FAIL; notes="$notes; no plist at $plist after Enable"
  fi
  syscheck_run autostart-off; fold_res
  [ -f "$plist" ] && { res=FAIL; notes="$notes; plist still there after Disable"; }
  rm -f "$marker"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

# ds_auto: desktop-smoke's own automatic checks (-auto), then it closes itself.
# Sets DS_RES, DS_NOTE and DS_SCALE.
ds_auto() { # optional $1: how long the window stays open (default 10s)
  need_bin desktop-smoke || { DS_RES=FAIL; DS_NOTE="could not build desktop-smoke"; return; }
  runlog "$BASE" "$BIN/desktop-smoke" -auto -quit-after "${1:-10s}"
  DS_RES=PASS; DS_NOTE=""
  DS_SCALE=$(grep -o 'scale: [0-9.]*' "$STEP_OUT" | tail -n 1 | sed 's/scale: //')
  local np nf
  np=$(grep -c 'auto PASS:' "$STEP_OUT"); nf=$(grep -c 'auto FAIL:' "$STEP_OUT")
  [ "$LAST_RC" -ne 0 ] && { DS_RES=FAIL; DS_NOTE="exit $LAST_RC."; }
  [ "$nf" -ne 0 ] && { DS_RES=FAIL; DS_NOTE="$DS_NOTE $(grep 'auto FAIL:' "$STEP_OUT" | sed 's/.*auto FAIL: //' | tr '\n' ';')"; }
  [ "$np" -lt 3 ] && { DS_RES=FAIL; DS_NOTE="$DS_NOTE only $np automatic checks passed (want 3 or 4)."; }
  grep -q 'desktop-smoke: closed cleanly' "$STEP_OUT" || { DS_RES=FAIL; DS_NOTE="$DS_NOTE did not close cleanly."; }
  [ "$DS_RES" = PASS ] && DS_NOTE="$np automatic checks PASS at scale $DS_SCALE"
}
item_ds() { # id
  local id="$1"
  begin_item "$id"
  echo "A window titled \"radui desktop smoke\" opens and closes by itself after 10 seconds."
  ds_auto
  record "$id" "$(item_title "$id")" "$DS_RES" "$DS_NOTE" "$CUR_LOG" auto
}

fuse_mounts() { mount | grep -i fuse | sort; }

item_F2() {
  local id=F2 res=PASS notes="" before after n a
  begin_item "$id"
  if ! command -v gcc >/dev/null 2>&1; then
    echo "gcc missing: -race needs cgo. Install with: sudo dnf install -y gcc" | tee -a "$CUR_LOG"
    record "$id" "$(item_title "$id")" SKIP "gcc not installed (sudo dnf install -y gcc)" "$CUR_LOG" auto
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
  if [ "$AUTO_ONLY" = 0 ] && [ -z "$UNATTENDED" ]; then
    printf 'While that test ran, did a window asking about KDE shortcuts, a pop-up notification, or a new icon in the system tray (bottom right of the screen) appear? [y/N]: '
    read -r a </dev/tty
    case "$a" in y|Y|yes|YES) res=FAIL; notes="$notes a window, notification or tray icon appeared." ;; esac
    [ "$res" = PASS ] && notes="3 ok, no leftover fuse mounts, nothing appeared on screen"
  else
    [ "$res" = PASS ] && notes="3 ok, no leftover fuse mounts"
    [ "$AUTO_ONLY" = 1 ] && notes="$notes; whether anything appeared on screen was NOT checked (--auto-only)"
    # In a full run the question comes at the start of part 2 (ask_f2_later).
    F2_IDX=${#R_ID[@]}
  fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F3() {
  local id=F3 res=PASS notes=""
  begin_item "$id"
  runlog "$LIB" go test -count=1 -v -run PeerUID ./sys/dbus
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="exit $LAST_RC."; }
  if [ "$(id -u)" -eq 0 ]; then notes="$notes running as root, TestPeerUIDForeign check not meaningful."
  elif ! grep -q '^--- SKIP: TestPeerUIDForeign' "$STEP_OUT"; then res=FAIL; notes="$notes TestPeerUIDForeign was not SKIP."; fi
  [ "$res" = PASS ] && [ "$(id -u)" -ne 0 ] && notes="passes; TestPeerUIDForeign SKIP"
  notes="${notes# }"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F4() {
  local id=F4 res=PASS notes=""
  begin_item "$id"
  runlog "$LIB" env GOARCH=386 go test -short -count=1 ./sys/ffi/...
  if [ "$LAST_RC" -ne 0 ] || ! grep -q '^ok' "$STEP_OUT"; then
    res=FAIL; notes="exit $LAST_RC."
    grep -qi 'loader' "$STEP_OUT" && notes="$notes Needs the 32-bit loader: sudo dnf install glibc.i686 and repeat."
  else notes="$(grep -c '^ok' "$STEP_OUT") ok line(s)"; fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F5() {
  local id=F5 res=PASS notes=""
  begin_item "$id"
  say "If a window titled \"KDE Wallet Service\" asks for your wallet password while this runs, type it and click Open (KDE may ask once; that is normal)."
  if [ -z "${DBUS_SESSION_BUS_ADDRESS:-}" ]; then
    record "$id" "$(item_title "$id")" FAIL "DBUS_SESSION_BUS_ADDRESS is not set; run the script from a terminal inside the Plasma session" "$CUR_LOG" auto; return
  fi
  command -v secret-tool >/dev/null 2>&1 || notes="secret-tool missing, so the cross-check with libsecret was skipped (sudo dnf install -y libsecret);"
  runlog "$LIB" env KEYRING_TEST_BUS="$DBUS_SESSION_BUS_ADDRESS" go test -count=1 -v -run 'TestLive$' ./sys/keyring
  [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="$notes TestLive exit $LAST_RC."; }
  grep -q '^--- PASS: TestLive ' "$STEP_OUT" || { res=FAIL; notes="$notes TestLive did not PASS."; }
  if grep -qi 'ServiceUnknown\|no Secret Service\|not provided by any' "$STEP_OUT"; then
    notes="$notes No Secret Service on the session bus: in System Settings > KDE Wallet, tick the option to use KWallet for the Secret Service interface, then run --only F5 again."
  fi
  need_bin syscheck && { syscheck_run keyring; fold_res; }
  [ "$res" = PASS ] && notes="TestLive (encrypted and plain sessions) PASS against the real service; $notes"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

proc_ticks() { awk '{print $14+$15}' "/proc/$1/stat" 2>/dev/null; }

item_F6() {
  local id=F6 res=PASS notes="" t1 t2 hz pct
  begin_item "$id"
  need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" auto; return; }
  echo "A small window opens, grows to full size and closes by itself."
  uicheck_run poll0; fold_res
  # Idle CPU: the widgets demo, left alone for 10 s, should use almost none.
  echo "Next the widgets demo opens for about 20 seconds to measure its idle CPU use. Please do not move the mouse over it."
  launch widgets
  if [ -n "$APP_PID" ]; then
    sleep 8; t1=$(proc_ticks "$APP_PID"); sleep 10; t2=$(proc_ticks "$APP_PID")
    hz=$(getconf CLK_TCK 2>/dev/null || echo 100)
    pct=$(awk -v a="$t1" -v b="$t2" -v hz="$hz" 'BEGIN{printf "%.1f", (b-a)/hz/10*100}')
    echo "idle CPU: $pct% of one core over 10 s" | tee -a "$CUR_LOG"
    if awk -v p="$pct" 'BEGIN{exit !(p > 3)}'; then res=FAIL; notes="$notes; idle widgets demo used $pct% CPU (limit 3%)"
    else notes="$notes; idle widgets demo used $pct% CPU"; fi
    stop_app
  else
    res=FAIL; notes="$notes; the widgets demo did not start"
  fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F7() {
  local id=F7 res=PASS notes="" km="$BASE/keymap.xkb"
  begin_item "$id"
  need_bin wlinfo && need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helpers" "$CUR_LOG" auto; return; }
  rm -f "$km"
  runlog "$BASE" "$BIN/wlinfo" -keymap "$km"
  if [ "$LAST_RC" -ne 0 ] || [ ! -s "$km" ]; then
    res=FAIL; notes="wlinfo did not save the keymap (exit $LAST_RC)"
  else
    notes="compositor keymap read: $(wc -c < "$km" | tr -d ' ') bytes"
    uicheck_run keymap "$km"; fold_res
    if [ -x "$BIN/uicheck386" ]; then
      runlog "$BASE" "$BIN/uicheck386" keymap "$km"
      if grep -q '^RESULT PASS' "$STEP_OUT"; then notes="$notes; 32-bit build: PASS"
      elif grep -qi 'exec format\|cannot execute' "$STEP_OUT"; then notes="$notes; 32-bit build could not run on this kernel (not a fail)"
      else res=FAIL; notes="$notes; 32-bit build: $(result_line)"; fi
    fi
  fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F8() {
  local id=F8 res=PASS notes=""
  begin_item "$id"
  need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" auto; return; }
  echo "A small window opens, grows to full size and closes by itself."
  uicheck_run fb; fold_res
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F9() {
  local id=F9 res=PASS notes=""
  begin_item "$id"
  if ! command -v wl-copy >/dev/null 2>&1; then
    record "$id" "$(item_title "$id")" SKIP "wl-copy is missing: sudo dnf install -y wl-clipboard, then run --only F9" "$CUR_LOG" auto; return
  fi
  need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" auto; return; }
  echo "A small white window opens twice and closes by itself. If this terminal says ACTION, click once inside that white window."
  # 64 MiB + 1 byte must be refused, not cut short and reported as fine.
  head -c 67108865 /dev/zero | tr '\0' 'x' | wl-copy
  uicheck_run clip-read fail; fold_res
  head -c 10485760 /dev/zero | tr '\0' 'y' | wl-copy
  uicheck_run clip-read 10485760; fold_res
  wl-copy --clear 2>/dev/null
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F10() {
  local id=F10 res=PASS notes=""
  begin_item "$id"
  echo "A window titled \"radui desktop smoke\" opens and closes by itself after 10 seconds."
  ds_auto
  res=$DS_RES; notes=$DS_NOTE
  grep -qi 'wayland:.*\(id\|object\)' "$STEP_OUT" && { res=FAIL; notes="$notes; Wayland object-id error (see #157)"; }
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" auto
}

item_F11() {
  bench_115 F11
  # The screen-reader side of #115 through the real AT-SPI registry (as Orca uses it).
  local i=$((${#R_RES[@]}-1)) extra=""
  CUR_LOG="$LOGDIR/F11.log"
  runlog "$UI" go test -count=1 -v -run 'TestPyatspi|TestClippedLongLine|TestRangeExtentsBigText' ./a11y
  if [ "$LAST_RC" -ne 0 ] || grep -q '^--- FAIL' "$STEP_OUT"; then R_RES[$i]=FAIL; extra="; a11y tests FAIL"
  elif grep -q '^--- SKIP: TestPyatspi' "$STEP_OUT"; then extra="; AT-SPI check skipped: sudo dnf install -y python3-pyatspi at-spi2-core, then --only F11"
  else extra="; AT-SPI tests PASS"; fi
  R_NOTE[$i]="${R_NOTE[$i]}$extra"
  echo "  -> F11 now: ${R_RES[$i]}$extra"
}

run_auto() {
  local id
  echo; echo "######## PART 1: AUTOMATIC ITEMS (you can walk away; about 15 to 30 minutes) ########"
  for id in $AUTO_IDS; do
    selected "$id" || continue
    case "$id" in
      M1|F1) short_tests "$id" ;;
      M5) notes_case_tests M5 ;;
      M6) bench_115 M6 ;;
      M8) item_ds M8 ;;
      *) "item_$id" ;;
    esac
  done
}

# ======================================================================
# Items that need your eyes or hands
# ======================================================================

manual_head() { # id
  begin_item "$1"
  show_item_text "$1"
}

# simple_manual ID KEY [env...]: start the app, show the text, ask.
simple_manual() {
  local id="$1"; shift
  manual_head "$id"
  ensure_app "$@"
  ask_result
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

rtl_line() {
  local ph='مرحبا-AV- שלום ,שלום שלום'
  printf '%s %s %s %s %s %s %s %s' "$ph" "$ph" "$ph" "$ph" "$ph" "$ph" "$ph" "$ph" > "$BASE/rtl-line.txt"
}

item_gallery() { # MG2 MG3 FG1..FG5
  local id="$1" key=widgets
  case "$id" in ?G1|?G2|?G3) key=widgets_rtl ;; esac
  manual_head "$id"
  case "$id" in
    ?G3) rtl_line; to_clipboard "$BASE/rtl-line.txt" && echo "(test line copied to the clipboard)" ;;
    ?G4) awk 'BEGIN{for(i=0;i<500000;i++)printf "x=1;"}' > "$BASE/x-2MB.txt"; to_clipboard "$BASE/x-2MB.txt" && echo "(2 MB line copied to the clipboard)" ;;
  esac
  ensure_app $key
  ask_result
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

item_M11() {
  local id=M11 ntext
  manual_head "$id"
  stop_app; launch widgets_dbg RADUI_COCOA_DEBUG=1
  ask_result
  stop_app
  ntext=$(grep -c 'radui ime: dropped' "$APP_LOG" 2>/dev/null)
  ANS_NOTE="$ANS_NOTE [${ntext:-0} 'dropped' log line(s)]"
  if [ "${ntext:-0}" -gt 0 ]; then
    ANS_NOTE="$ANS_NOTE [dropped lines: $(grep 'radui ime: dropped' "$APP_LOG" | head -n 10 | tr '\n' '|')]"
  fi
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

# notes_rename ID: #166 in the app, then the script checks the folder itself.
notes_rename() {
  local id="$1" d="$BASE/notes-rename" files
  rm -rf "$d"; mkdir -p "$d"
  printf 'milk and eggs\n' > "$d/shopping.md"
  manual_head "$id"
  stop_app; launch notes_rename
  ask_result
  stop_app
  files=$(cd "$d" && ls -1 | grep '\.md$' | tr '\n' ' ')
  echo "notes folder now holds: $files" | tee -a "$APP_LOG"
  if [ "$files" != "Shopping.md " ]; then
    ANS_RES=FAIL; ANS_NOTE="$ANS_NOTE [auto: the folder holds '$files', want exactly 'Shopping.md']"
  elif ! grep -q 'milk and eggs' "$d/Shopping.md"; then
    ANS_RES=FAIL; ANS_NOTE="$ANS_NOTE [auto: Shopping.md lost its text]"
  else
    ANS_NOTE="$ANS_NOTE [auto: folder holds only Shopping.md with its text]"
  fi
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

# big_typing ID: #115 typing by hand, part 1 (10 MB file) and part 2 (5 MB line).
big_typing() {
  local id="$1" r1 n1
  make_big_files
  manual_head "$id"
  to_clipboard "$BASE/big-10MB.txt" && echo "(10 MB file copied to the clipboard)"
  stop_app; launch widgets
  echo "Answer for part 1:"
  ask_result; r1=$ANS_RES; n1=$ANS_NOTE
  echo; item_text "${id}B" | show_instr; echo "----------------------------------------------------------------------"
  to_clipboard "$BASE/long-5MB.txt" && echo "(5 MB line copied to the clipboard)"
  ensure_app widgets
  echo "Answer for part 2:"
  ask_result
  if [ "$r1" = FAIL ] || [ "$ANS_RES" = FAIL ]; then ANS_RES=FAIL
  elif [ "$r1" = SKIP ] && [ "$ANS_RES" = SKIP ]; then ANS_RES=SKIP; else ANS_RES=PASS; fi
  ANS_NOTE="part1: $n1; part2: $ANS_NOTE"
  stop_app
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

# kscreen_scale: prints "NAME SCALE" of the first enabled output.
kscreen_scale() {
  kscreen-doctor -j 2>/dev/null | python3 -c 'import json,sys
d=json.load(sys.stdin)
for o in d.get("outputs",[]):
    if o.get("enabled"):
        print(o["name"], o.get("scale",1)); break' 2>/dev/null
}

item_F12() {
  local id=F12 res=PASS notes="" cur s want a
  manual_head "$id"
  if ! command -v kscreen-doctor >/dev/null 2>&1 || ! command -v python3 >/dev/null 2>&1; then
    record "$id" "$(item_title "$id")" SKIP "kscreen-doctor or python3 missing (sudo dnf install -y kscreen python3)" "$CUR_LOG" manual; return
  fi
  cur=$(kscreen_scale)
  if [ -z "$cur" ]; then record "$id" "$(item_title "$id")" SKIP "kscreen-doctor listed no enabled screen" "$CUR_LOG" manual; return; fi
  SCALE_OUTPUT=${cur%% *}; SCALE_ORIG=${cur#* }
  echo "Screen $SCALE_OUTPUT is at scale $SCALE_ORIG now." | tee -a "$CUR_LOG"
  pause "Press Return to start (the screen will flicker): "
  for s in 1.25 1.5; do
    runlog "$BASE" kscreen-doctor "output.$SCALE_OUTPUT.scale.$s"
    sleep 3
    ds_auto 25s
    want=$(awk -v s="$s" 'BEGIN{printf "%g", s}')
    if [ "$DS_SCALE" != "$want" ]; then res=FAIL; notes="$notes at $s the window reported scale ${DS_SCALE:-none};"
    elif [ "$DS_RES" != PASS ]; then res=FAIL; notes="$notes at $s: $DS_NOTE;"
    else notes="$notes $s: $DS_NOTE;"; fi
  done
  restore_scale
  sleep 2
  a=$(kscreen_scale)
  [ "${a#* }" != "$SCALE_ORIG" ] && notes="$notes scale is now ${a#* }, it was $SCALE_ORIG before: please put it back in System Settings > Display & Monitor;"
  ask_result
  [ "$ANS_RES" = FAIL ] && res=FAIL
  [ "$ANS_RES" = SKIP ] && [ "$res" = PASS ] && res=SKIP
  record "$id" "$(item_title "$id")" "$res" "$ANS_NOTE [auto:$notes]" "$CUR_LOG" manual
}

item_F13() {
  local id=F13 res=PASS notes="" png lp
  manual_head "$id"
  need_bin syscheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" manual; return; }
  png=$(ls /usr/share/icons/hicolor/48x48/apps/*.png /usr/share/icons/hicolor/64x64/apps/*.png /usr/share/pixmaps/*.png 2>/dev/null | head -n 1)
  if [ -z "$png" ]; then record "$id" "$(item_title "$id")" SKIP "no PNG app icon found to copy" "$CUR_LOG" manual; return; fi
  mkdir -p "$BASE/a b"; cp "$png" "$BASE/a b/100%#.png"
  echo "(icon copied from $png)" | tee -a "$CUR_LOG"
  syscheck_run notify "$BASE/a b/100%#.png" 20s; fold_res
  ask_result
  [ "$ANS_RES" = FAIL ] && res=FAIL
  notes="$notes; you: $ANS_RES $ANS_NOTE"
  # A 0.5 ms timeout is sent without an error (rounded up to 1 ms).
  syscheck_run notify "" 500us; fold_res
  echo
  say "Last part: the script restarts the desktop panel (plasmashell, which shows the notifications) while a test program sends a notification every 2 seconds. The panel at the bottom of the screen disappears and comes back within a few seconds. Small test notifications pop up meanwhile; ignore them."
  if ask_yesno "OK to restart the panel now?"; then
    lp="$LOGDIR/F13-loop.log"
    "$BIN/syscheck" notify-loop > "$lp" 2>&1 &
    BG_PIDS="$BG_PIDS $!"; local loop=$!
    sleep 5
    echo "Restarting plasmashell ..." | tee -a "$CUR_LOG"
    if ! systemctl --user restart plasma-plasmashell.service >>"$CUR_LOG" 2>&1; then
      { kquitapp6 plasmashell; sleep 2; kstart plasmashell; } >>"$CUR_LOG" 2>&1
    fi
    wait "$loop"
    BG_PIDS=""
    cat "$lp" >> "$CUR_LOG"; cat "$lp"
    cp "$lp" "$STEP_OUT"
    local r; r=$(result_line); HRES=${r%% *}; HNOTE="server restart: ${r#* }"
    [ -z "$r" ] && { HRES=FAIL; HNOTE="server restart: no RESULT line (hang?)"; }
    fold_res
    if ! pgrep -x plasmashell >/dev/null 2>&1; then
      echo "plasmashell is not running; starting it again." | tee -a "$CUR_LOG"
      ( kstart plasmashell >/dev/null 2>&1 & )
      notes="$notes; plasmashell did not come back by itself and was started again by the script"
    fi
  else
    notes="$notes; server restart not run (you said no)"
  fi
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" manual
}

item_F14() {
  local id=F14 res=PASS notes="" f marker="$BASE/autostart-ran" i ssp=""
  manual_head "$id"
  need_bin syscheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" manual; return; }
  f="${XDG_CONFIG_HOME:-$HOME/.config}/autostart/win.radon.radtest-smoke.desktop"
  rm -f "$marker"
  syscheck_run autostart-bad; fold_res
  syscheck_run autostart-on "$marker"; fold_res
  if [ -f "$f" ]; then
    cat "$f" >> "$CUR_LOG"
    if command -v desktop-file-validate >/dev/null 2>&1; then
      runlog "$BASE" desktop-file-validate "$f"
      [ "$LAST_RC" -ne 0 ] && { res=FAIL; notes="$notes; desktop-file-validate complains"; }
    fi
    if command -v gio >/dev/null 2>&1; then
      runlog "$BASE" gio launch "$f"
      i=0; while [ ! -f "$marker" ] && [ "$i" -lt 5 ]; do sleep 1; i=$((i+1)); done
      if [ -f "$marker" ]; then notes="$notes; the entry runs (gio launch)"; else res=FAIL; notes="$notes; gio launch did not run the entry"; fi
    fi
    systemsettings kcm_autostart >/dev/null 2>&1 &
    ssp=$!
    ask_result
    [ "$ANS_RES" = FAIL ] && res=FAIL
    notes="$notes; you: $ANS_RES $ANS_NOTE"
    kill "$ssp" 2>/dev/null
  else
    res=FAIL; notes="$notes; no file $f after Enable"
  fi
  syscheck_run autostart-off; fold_res
  [ -f "$f" ] && { res=FAIL; notes="$notes; the file is still there after Disable"; }
  rm -f "$marker"
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" manual
}

item_F15() {
  local id=F15 res=PASS notes="" tp
  manual_head "$id"
  need_bin syscheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" manual; return; }
  tp="$LOGDIR/F15-tray.log"
  "$BIN/syscheck" tray > "$tp" 2>&1 &
  local pid=$!; BG_PIDS="$BG_PIDS $pid"
  ask_result
  i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 5 ]; do sleep 1; i=$((i+1)); done
  kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; BG_PIDS=""
  cat "$tp" >> "$CUR_LOG"
  [ "$ANS_RES" = FAIL ] && res=FAIL
  [ "$ANS_RES" = SKIP ] && res=SKIP
  grep -q 'Hello clicked' "$tp" || { [ "$res" = PASS ] && res=FAIL; notes="$notes the program did not see the click on Hello;"; }
  grep -q 'RESULT PASS' "$tp" || { [ "$res" = PASS ] && res=FAIL; notes="$notes the program did not see Quit radtest ($(grep '^RESULT' "$tp"));"; }
  record "$id" "$(item_title "$id")" "$res" "$ANS_NOTE [auto: ${notes:-saw Hello and Quit}]" "$CUR_LOG" manual
}

item_F16() {
  local id=F16 res=PASS notes=""
  manual_head "$id"
  need_bin uicheck || { record "$id" "$(item_title "$id")" FAIL "could not build the helper" "$CUR_LOG" manual; return; }
  mkdir -p "$BASE/dnd"; printf 'radtest drag and drop\n' > "$BASE/dnd/drag-me.txt"
  if command -v dolphin >/dev/null 2>&1; then
    dolphin --new-window "$BASE/dnd" >/dev/null 2>&1 &
  else
    echo "Dolphin is missing: open your file manager in $BASE/dnd yourself."
  fi
  pause "Press Return here when Dolphin is open; the two test windows open then: "
  uicheck_run dnd2; fold_res
  record "$id" "$(item_title "$id")" "$res" "$notes" "$CUR_LOG" manual
}

item_F17() {
  local id=F17 opid
  make_big_files
  if ! command -v orca >/dev/null 2>&1; then
    begin_item "$id"
    record "$id" "$(item_title "$id")" SKIP "Orca is not installed: sudo dnf install -y orca, then run --only F17" "$CUR_LOG" manual; return
  fi
  manual_head "$id"
  to_clipboard "$BASE/orca-lines.txt" && echo "(text copied to the clipboard)"
  orca --replace >"$LOGDIR/F17-orca.log" 2>&1 &
  opid=$!; BG_PIDS="$BG_PIDS $opid"
  sleep 3
  stop_app; launch widgets RADUI_A11Y=1
  ask_result
  stop_app
  orca --quit >/dev/null 2>&1; sleep 1; kill "$opid" 2>/dev/null; BG_PIDS=""
  record "$id" "$(item_title "$id")" "$ANS_RES" "$ANS_NOTE" "$APP_LOG" manual
}

manual_item() { # id
  local id="$1"
  case "$id" in
    M9|M10|M14) simple_manual "$id" widgets ;;
    M15) simple_manual "$id" notes ;;
    M11|F12|F13|F14|F15|F16|F17) "item_$id" ;;
    M12) notes_rename M12 ;;
    M13|F18) big_typing "$id" ;;
    MG?|FG?) item_gallery "$id" ;;
  esac
}

# F2's on-screen part, asked at the start of part 2 when part 1 ran unattended.
F2_IDX=""
ask_f2_later() {
  local a
  [ -n "$F2_IDX" ] || return 0
  echo
  printf 'About F2 in part 1 (the notify/tray/portal tests): while part 1 ran, did a window asking about KDE shortcuts, a pop-up notification, or a new icon in the system tray appear? [y]es / [n]o / [s] I was not watching: '
  read -r a </dev/tty
  case "$a" in
    y|Y|yes|YES) R_RES[$F2_IDX]=FAIL; R_NOTE[$F2_IDX]="${R_NOTE[$F2_IDX]}; a window, notification or tray icon appeared" ;;
    n|N|no|NO) R_NOTE[$F2_IDX]="${R_NOTE[$F2_IDX]}; nothing appeared on screen" ;;
    *) R_NOTE[$F2_IDX]="${R_NOTE[$F2_IDX]}; the on-screen part was not watched" ;;
  esac
  F2_IDX=""
}

run_manual() {
  local id any=0 n=0
  for id in $MANUAL_IDS; do selected "$id" && { any=1; n=$((n+1)); }; done
  [ "$any" = 0 ] && return
  echo; echo "######## PART 2: $n ITEMS THAT NEED YOU ########"
  say "For each item: read the cyan text, do the numbered steps, then answer y (it matched), n (it did not) or s (skip). EYES items only need you to look. HANDS items need a few clicks or keys because the system does not let a script do them."
  printf 'Display scale of this machine (e.g. 100%%, 200%%; optional): '
  read -r DISPLAY_SCALE </dev/tty
  ask_f2_later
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
    echo "  XDG_SESSION_TYPE: ${XDG_SESSION_TYPE:-unset}  WAYLAND_DISPLAY: ${WAYLAND_DISPLAY:-unset}"
    command -v plasmashell >/dev/null 2>&1 && echo "  $(plasmashell --version 2>/dev/null)"
  fi
  echo "  arch: $(uname -m)"
  [ -n "$DISPLAY_SCALE" ] && echo "  display scale: $DISPLAY_SCALE"
}

write_report() {
  local MODE_LABEL=full
  [ "$AUTO_ONLY" = 1 ] && MODE_LABEL=auto-only
  [ "$MANUAL_ONLY" = 1 ] && MODE_LABEL=manual-only
  local i n="${#R_ID[@]}" note log
  mkdir -p "$BASE"
  {
    echo "# v1.3.0 smoke test report ($OSNAME)"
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
    echo "Automatic items: ${AUTO_IDS}. Eyes/hands items: ${MANUAL_IDS}."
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

UNATTENDED=""
[ "$AUTO_ONLY" = 0 ] && [ "$MANUAL_ONLY" = 0 ] && UNATTENDED=1   # part 1 asks nothing in a full run
if [ "$MANUAL_ONLY" = 0 ]; then run_auto; fi
UNATTENDED=""
if [ "$AUTO_ONLY" = 0 ]; then run_manual; fi
if [ "$AUTO_ONLY" = 1 ]; then
  for id in $MANUAL_IDS; do
    selected "$id" && record "$id" "$(item_title "$id")" "NOT RUN" "needs your eyes or hands; --auto-only" "" manual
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
