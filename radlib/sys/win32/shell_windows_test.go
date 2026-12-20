//go:build windows

package win32

import (
	"errors"
	"testing"
)

func TestShellExecuteMissingFile(t *testing.T) {
	err := ShellExecute(0, "open", `C:\does\not\exist\radlib-test.txt`, "", "", SW_SHOWNORMAL)
	var se *ShellError
	if !errors.As(err, &se) || (se.Code != 2 && se.Code != 3) {
		t.Fatalf("err = %v", err)
	}
}

func TestShellExecuteRefusesNUL(t *testing.T) {
	if err := ShellExecute(0, "open", `C:\does\not\exist\radlib-test.txt`+"\x00.exe", "", "", SW_SHOWNORMAL); err != errNUL {
		t.Fatalf("err = %v", err)
	}
	if _, err := RegString(HKEY_CURRENT_USER, "Software\x00X", "v"); err != errNUL {
		t.Fatalf("RegString err = %v", err)
	}
}
