//go:build windows

package recent

// The live test of Add on Windows: the shortcut SHAddToRecentDocs puts in
// the user's Recent folder, and what the shell reads in it (through
// PowerShell), for a file in a uniquely named folder. The test removes
// its shortcuts, its Jump List entry and its folders again. It never
// deletes a Jump List file: those are shared with the shell. Windows may
// keep the test files' names in its RecentDocs registry history. A full
// list drops its oldest entries, so the test adds nothing unless the
// lists have room. Run it with RADLIB_RECENT_LIVE=1.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// livePowerShell runs script in the user's own environment and returns
// its standard output, which it writes as UTF-8.
func livePowerShell(script string, env ...string) ([]byte, error) {
	script = "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue';\n" +
		"try{[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false}catch{};\n" + script
	var b []byte
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(slices.Clone(liveEnv), env...)
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		err = errors.Join(err, errors.New(string(ee.Stderr)))
	}
	return bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff")), err
}

// liveRestoreEnv gives this process the user's folders again: TestMain
// hides them, and shell32 reads them from the environment.
func liveRestoreEnv(t *testing.T) {
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_DATA_HOME"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
		for _, kv := range liveEnv {
			if name, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, k) {
				os.Setenv(k, v)
			}
		}
	}
}

// liveForget takes path out of this program's Jump List
// (IApplicationDestinations::RemoveDestination).
func liveForget(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED); err == nil {
		defer win32.CoUninitialize()
	}
	clsid := wincom.MustGUID("{86c14003-4d6b-4ef3-a7b4-0506663b2e68}") // CLSID_ApplicationDestinations
	iid := wincom.MustGUID("{12337d35-94c6-48a0-bce7-6a9c69d4d600}")   // IID_IApplicationDestinations
	iidItem := wincom.MustGUID("{43826d1e-e718-42ee-bc55-a1e261c37bfe}")
	dest, err := wincom.CoCreateInstanceInproc(&clsid, &iid)
	if err != nil {
		return err
	}
	defer wincom.Release(dest)
	parse := win32.NewDLL("shell32.dll").Proc("SHCreateItemFromParsingName")
	if err := parse.Find(); err != nil {
		return err
	}
	p := win32.UTF16Ptr(path)
	var item uintptr
	r, _, _ := parse.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidItem)), uintptr(unsafe.Pointer(&item)))
	if hr := win32.HRESULT(int32(uint32(r))); hr.Failed() {
		return hr
	}
	defer wincom.Release(item)
	if hr := wincom.Call(dest, 4, item); hr.Failed() { // RemoveDestination
		return hr
	}
	return nil
}

// liveJumpLists returns the Jump List files under recentDir.
func liveJumpLists(recentDir string) map[string]bool {
	out := map[string]bool{}
	for _, sub := range []string{"AutomaticDestinations", "CustomDestinations"} {
		ents, err := os.ReadDir(filepath.Join(recentDir, sub))
		if err != nil {
			continue
		}
		for _, e := range ents {
			out[filepath.Join(recentDir, sub, e.Name())] = true
		}
	}
	return out
}

// liveShortcuts returns the shortcuts in recentDir whose name holds token.
func liveShortcuts(recentDir, token string) []string {
	ents, _ := os.ReadDir(recentDir)
	var out []string
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		if strings.Contains(n, token) && strings.HasSuffix(n, ".lnk") {
			out = append(out, filepath.Join(recentDir, e.Name()))
		}
	}
	return out
}

func TestLiveRecentWindows(t *testing.T) {
	if os.Getenv("RADLIB_RECENT_LIVE") != "1" {
		t.Skip("set RADLIB_RECENT_LIVE=1 to add to the real recent-files list")
	}
	liveRestoreEnv(t)
	const explorer = `Software\Microsoft\Windows\CurrentVersion\Explorer`
	const policies = `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, explorer+`\Advanced`, "Start_TrackDocs"); err == nil && v == 0 {
		t.Skip("showing recently opened items is turned off in Settings")
	}
	for _, root := range []win32.HKEY{win32.HKEY_CURRENT_USER, win32.HKEY_LOCAL_MACHINE} {
		if v, err := win32.RegDWORD(root, policies, "NoRecentDocsHistory"); err == nil && v != 0 {
			t.Skip("a policy turns the recent documents list off")
		}
	}
	out, err := livePowerShell(`[Environment]::GetFolderPath('Recent')`)
	if err != nil {
		t.Skipf("PowerShell: %v", err)
	}
	recentDir := string(out)
	if _, err := os.Stat(recentDir); err != nil {
		t.Skipf("Recent folder %q: %v", recentDir, err)
	}

	// The limits are those of Windows' defaults (about 150 in all, 20 of
	// one extension, 30 folders), with room to spare.
	const count = `$r = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\RecentDocs'
function n($p) {
  if (-not (Test-Path -LiteralPath $p)) { return 0 }
  $v = (Get-ItemProperty -LiteralPath $p).MRUListEx
  if ($null -eq $v) { return 0 }
  return [int]($v.Length / 4) - 1
}
$l = @(Get-ChildItem -LiteralPath $env:RADLIB_LIVE_DIR -Filter *.lnk -Force).Count
ConvertTo-Json -Compress -InputObject @((n $r), (n "$r\.txt"), (n "$r\Folder"), $l)`
	out, err = livePowerShell(count, "RADLIB_LIVE_DIR="+recentDir)
	var held []int
	if err == nil {
		err = json.Unmarshal(out, &held)
	}
	if err != nil || len(held) != 4 {
		t.Skipf("counting the recent entries: %v: %s", err, out)
	}
	t.Logf("recent entries: %d in all, %d .txt, %d folders, %d shortcuts", held[0], held[1], held[2], held[3])
	for i, most := range []int{130, 15, 25, 130} {
		if held[i] > most {
			t.Skip("a recent list is nearly full: adding would drop the user's oldest entries")
		}
	}

	var rnd [6]byte
	rand.Read(rnd[:])
	token := "radlib-recent-live-" + hex.EncodeToString(rnd[:])
	// Windows may leave files under %TEMP% out, so the file that must
	// appear is in a folder of its own in the profile; the one in %TEMP%
	// is only logged.
	mk := func(parent, ext string) string {
		dir, err := os.MkdirTemp(parent, token+"-dir-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		f := filepath.Join(dir, token+ext+".txt")
		if err := os.WriteFile(f, []byte("radlib live test\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	kept := mk(os.Getenv("USERPROFILE"), "-profile")
	temp := mk("", "-temp")

	before := liveJumpLists(recentDir)
	// Holds reports whether the Jump List file at path names the token.
	holds := func(path string) bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		var want []byte
		for _, u := range utf16.Encode([]rune(token)) {
			want = binary.LittleEndian.AppendUint16(want, u)
		}
		return bytes.Contains(data, want)
	}
	// Registered after the folders, so it runs while the files exist.
	t.Cleanup(func() {
		for _, f := range []string{kept, temp} {
			if err := liveForget(f); err != nil {
				t.Logf("removing the Jump List entry: %v", err)
			}
		}
		// The shell may still be writing: remove until nothing is left
		// for a few seconds.
		for quiet, end := 0, time.Now().Add(30*time.Second); quiet < 3 && time.Now().Before(end); time.Sleep(time.Second) {
			quiet++
			for _, l := range liveShortcuts(recentDir, token) {
				quiet = 0
				if err := os.Remove(l); err != nil {
					t.Errorf("remove: %v", err)
				}
			}
		}
		for path := range liveJumpLists(recentDir) {
			if !holds(path) {
				continue
			}
			// The file may be the shell's own, with the user's pinned
			// folders in it, so it is only reported.
			t.Logf("Jump List file %s (there before: %v) still names a test file", filepath.Base(path), before[path])
		}
	})

	for _, f := range []string{kept, temp} {
		if err := Add(context.Background(), f, nil); err != nil {
			t.Fatal(err)
		}
	}

	// The shell reads each shortcut; its target is what Explorer shows.
	const read = `$shell = New-Object -ComObject Shell.Application
$dir = $shell.NameSpace($env:RADLIB_LIVE_DIR)
$rows = @()
foreach ($n in $env:RADLIB_LIVE_NAMES.Split('|')) {
  $path = ''
  try { $path = [string]$dir.ParseName($n).GetLink.Path } catch {}
  if ($path -eq '') {
    try { $path = [string](New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path $env:RADLIB_LIVE_DIR $n)).TargetPath } catch {}
  }
  $rows += New-Object psobject -Property @{Name = $n; Target = $path}
}
ConvertTo-Json -Compress -InputObject @($rows)`
	same := func(a, b string) bool {
		x, err1 := os.Stat(a)
		y, err2 := os.Stat(b)
		return err1 == nil && err2 == nil && os.SameFile(x, y)
	}
	var sawKept, sawTemp bool
	seen := map[string]bool{}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		var names []string
		for _, l := range liveShortcuts(recentDir, token) {
			if !seen[l] {
				names = append(names, filepath.Base(l))
			}
		}
		if len(names) > 0 {
			time.Sleep(500 * time.Millisecond) // let the shell finish writing
			out, err := livePowerShell(read, "RADLIB_LIVE_DIR="+recentDir, "RADLIB_LIVE_NAMES="+strings.Join(names, "|"))
			var rows []struct{ Name, Target string }
			if err == nil {
				err = json.Unmarshal(out, &rows)
			}
			if err != nil {
				t.Skipf("reading the shortcuts: %v: %s", err, out)
			}
			for _, r := range rows {
				t.Logf("Recent\\%s points to %s", r.Name, r.Target)
				if r.Target == "" {
					continue // read again
				}
				seen[filepath.Join(recentDir, r.Name)] = true
				sawKept = sawKept || same(r.Target, kept)
				sawTemp = sawTemp || same(r.Target, temp)
			}
		}
		// Give the file in %TEMP% a moment more once the other is there.
		if sawKept && !sawTemp && end.Sub(time.Now()) > 3*time.Second {
			end = time.Now().Add(3 * time.Second)
		}
		if sawKept && sawTemp || time.Now().After(end) {
			break
		}
	}
	if !sawKept {
		t.Errorf("no shortcut in the Recent folder points to %s", filepath.Base(kept))
	}
	t.Logf("a file under %%TEMP%% appears in Recent: %v", sawTemp)
	for path := range liveJumpLists(recentDir) {
		if holds(path) {
			t.Logf("Jump List file %s (new: %v) names a test file", filepath.Base(path), !before[path])
		}
	}
}
