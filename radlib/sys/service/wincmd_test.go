package service

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWinCommandLine(t *testing.T) {
	got := winCommandLine([]string{`C:\Program Files\App\app.exe`, "run", "", "a b", `a"b`, `c:\dir\`, `c:\my dir\`})
	want := `"C:\Program Files\App\app.exe" run "" "a b" a\"b c:\dir\ "c:\my dir\\"`
	if got != want {
		t.Errorf("winCommandLine =\n%s\nwant\n%s", got, want)
	}
	// The program is quoted even without a space.
	if got := winCommandLine([]string{`C:\x.exe`}); got != `"C:\x.exe"` {
		t.Errorf("winCommandLine = %s", got)
	}
}

func TestEncodeMultiSZ(t *testing.T) {
	got := encodeMultiSZ([]string{"A=1", "B=é"})
	want := append(append(utf16.Encode([]rune("A=1")), 0), append(utf16.Encode([]rune("B=é")), 0, 0)...)
	if len(got) != len(want) {
		t.Fatalf("encodeMultiSZ = %v", got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("encodeMultiSZ = %v, want %v", got, want)
		}
	}
	if got := encodeMultiSZ(nil); len(got) != 1 || got[0] != 0 {
		t.Errorf("encodeMultiSZ(nil) = %v", got)
	}
}

func TestWinEnv(t *testing.T) {
	c := Config{Env: []string{"A=1"}, WorkingDir: `C:\data`}
	if got := strings.Join(winEnv(&c), ";"); got != `A=1;`+winWorkDirEnv+`=C:\data` {
		t.Errorf("winEnv = %s", got)
	}
}

func TestWinPathUnder(t *testing.T) {
	roots := []string{`C:\Program Files`, `C:\Program Files (x86)\`}
	for p, want := range map[string]bool{
		`C:\Program Files\App\app.exe`:         true,
		`c:\program files\app\app.exe`:         true,
		`C:\Program Files (x86)\App\app.exe`:   true,
		`C:\Program Files`:                     false,
		`C:\Program Files\`:                    false,
		`C:\Program FilesX\app.exe`:            false,
		`C:\Program Files\..\Users\u\app.exe`:  false,
		`C:\Program Files\.\app.exe`:           false,
		`C:\Program Files\App\\app.exe`:        false,
		`C:\Program Files\App.\app.exe`:        false,
		`C:\Program Files\App \app.exe`:        false,
		`C:\Program Files\app.exe:stream`:      false,
		`C:\PROGRA~1\App\app.exe`:              false,
		`C:/Program Files/App/app.exe`:         false,
		`\\?\C:\Program Files\App\app.exe`:     false,
		`\\server\share\Program Files\app.exe`: false,
		`D:\Program Files\App\app.exe`:         false,
		`C:\Users\u\app.exe`:                   false,
	} {
		if got := winPathUnder(p, roots); got != want {
			t.Errorf("winPathUnder(%s) = %v, want %v", p, got, want)
		}
	}
	if winPathUnder(`C:\Program Files\a.exe`, nil) {
		t.Error("no roots accepted a path")
	}
}
