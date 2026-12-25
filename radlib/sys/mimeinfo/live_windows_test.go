//go:build windows

package mimeinfo

// The live test on Windows: the registry's file type keys read through
// PowerShell (.NET), against TypeOfFile and Comment. The shell's own
// System.ContentType and System.ItemTypeText are logged beside them.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// livePowerShell runs script and returns its standard output, which it
// writes as UTF-8.
func livePowerShell(script string, env ...string) ([]byte, error) {
	script = "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue';\n" +
		"try{[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false}catch{};\n" + script
	var b []byte
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		err = errors.Join(err, errors.New(string(ee.Stderr)))
	}
	return bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff")), err
}

const liveRegistry = `$cr = [Microsoft.Win32.Registry]::ClassesRoot
function val($key, $name) {
  $k = $cr.OpenSubKey($key)
  if ($k -eq $null) { return '' }
  $v = [string]$k.GetValue($name)
  $k.Close()
  return $v
}
$shell = New-Object -ComObject Shell.Application
$rows = @()
foreach ($p in $env:RADLIB_LIVE_FILES.Split('|')) {
  $x = [System.IO.Path]::GetExtension($p)
  $r = @{Path = $p; ContentType = (val $x 'Content Type'); Perceived = (val $x 'PerceivedType'); Ext = ''; Prog = ''; Name = ''; ShellType = ''; ShellName = ''}
  $m = $r.ContentType.Split(';')[0].Trim()
  if ($m -ne '') { $r.Ext = val ('MIME\Database\Content Type\' + $m) 'Extension' }
  if ($r.Ext -ne '') { $r.Prog = val $r.Ext '' }
  if ($r.Prog -ne '') { $r.Name = val $r.Prog '' }
  try {
    $item = $shell.NameSpace([System.IO.Path]::GetDirectoryName($p)).ParseName([System.IO.Path]::GetFileName($p))
    $r.ShellType = [string]$item.ExtendedProperty('System.ContentType')
    $r.ShellName = [string]$item.ExtendedProperty('System.ItemTypeText')
  } catch {}
  $rows += New-Object psobject -Property $r
}
ConvertTo-Json -Compress -InputObject @($rows)`

func TestLiveMimeinfoWindows(t *testing.T) {
	liveEnabled(t)
	files := liveWrite(t)
	var paths []string
	for _, ext := range liveExtensions {
		paths = append(paths, files[ext])
	}
	out, err := livePowerShell(liveRegistry, "RADLIB_LIVE_FILES="+strings.Join(paths, "|"))
	if err != nil {
		t.Skipf("PowerShell: %v", err)
	}
	var rows []struct {
		Path, ContentType, Perceived, Ext, Prog, Name, ShellType, ShellName string
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		t.Skipf("PowerShell's answer: %v: %s", err, out)
	}
	if len(rows) != len(paths) {
		t.Fatalf("%d rows for %d files", len(rows), len(paths))
	}
	compared, named := 0, 0
	for _, r := range rows {
		ext := strings.TrimPrefix(filepath.Ext(r.Path), ".")
		got, err := TypeOfFile(files[ext])
		if err != nil {
			t.Error(err)
			continue
		}
		comment := Comment(got, "")
		t.Logf(".%-10s package %q (%q); registry %q perceived %q; MIME database %q -> %q %q; shell %q %q",
			ext, got, comment, r.ContentType, r.Perceived, r.Ext, r.Prog, r.Name, r.ShellType, r.ShellName)
		m, _, _ := strings.Cut(r.ContentType, ";")
		m = strings.TrimSpace(m)
		if _, _, err := mime.ParseMediaType(m); m == "" || err != nil || !strings.Contains(m, "/") {
			if got == "" {
				t.Errorf(".%s: empty type", ext)
			}
			continue
		}
		compared++
		if got != m {
			t.Errorf(".%s: package says %q, the registry %q", ext, got, m)
			continue
		}
		if r.Ext == "" {
			continue // no MIME database entry: nothing to compare the text with
		}
		want := r.Name
		if strings.HasPrefix(want, "@") || strings.ContainsAny(r.Prog, `\/`) {
			want = ""
		}
		named++
		if comment != want {
			t.Errorf(".%s: Comment(%q) = %q, the registry says %q", ext, got, comment, want)
		}
	}
	t.Logf("compared %d types and %d descriptions with the registry", compared, named)
	if compared == 0 {
		t.Error("nothing to compare: the registry gave no content types")
	}
	liveContentCheck(t, func(string) string { return "" })
}
