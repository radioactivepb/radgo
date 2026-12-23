//go:build windows

package win32

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSHGetKnownFolderPath(t *testing.T) {
	for _, id := range []*GUID{&FOLDERID_UserProgramFiles, &FOLDERID_Programs, &FOLDERID_Desktop, &FOLDERID_LocalAppData} {
		p, err := SHGetKnownFolderPath(id, KF_FLAG_DONT_VERIFY)
		if err != nil || !filepath.IsAbs(p) {
			t.Errorf("SHGetKnownFolderPath(%v) = %q, %v", *id, p, err)
		}
	}
	if _, err := SHGetKnownFolderPath(&GUID{Data1: 1}, 0); err == nil {
		t.Error("an unknown folder ID gave no error")
	}
}

func TestRegSetDWORD(t *testing.T) {
	key := fmt.Sprintf(`Software\radlib-test-win32-dword-%d`, os.Getpid())
	t.Cleanup(func() { RegDeleteTree(HKEY_CURRENT_USER, key) })
	if err := RegSetDWORD(HKEY_CURRENT_USER, key, "N", 0xdeadbeef); err != nil {
		t.Fatal(err)
	}
	if v, err := RegDWORD(HKEY_CURRENT_USER, key, "N"); err != nil || v != 0xdeadbeef {
		t.Errorf("RegDWORD = %#x, %v", v, err)
	}
	if err := RegSetDWORD(HKEY_CURRENT_USER, key+`\sub`, "N", 1); err != nil {
		t.Fatal(err)
	}
	if err := RegDeleteKey(HKEY_CURRENT_USER, key); err == nil {
		t.Error("RegDeleteKey deleted a key with a subkey")
	}
	if err := RegDeleteKey(HKEY_CURRENT_USER, key+`\sub`); err != nil {
		t.Error(err)
	}
	if err := RegDeleteKey(HKEY_CURRENT_USER, key); err != nil {
		t.Error(err)
	}
}

func TestRegDeleteKeyNoLink(t *testing.T) {
	key := fmt.Sprintf(`Software\radlib-test-win32-nolink-%d`, os.Getpid())
	t.Cleanup(func() { RegDeleteTree(HKEY_CURRENT_USER, key) })
	if err := RegSetString(HKEY_CURRENT_USER, key, "A", "a"); err != nil {
		t.Fatal(err)
	}
	RegSetDWORD(HKEY_CURRENT_USER, key, "B", 1)
	RegSetString(HKEY_CURRENT_USER, key, "Other", "x")
	if err := RegDeleteKeyNoLink(HKEY_CURRENT_USER, key, []string{"A", "B", "Missing"}); err != nil {
		t.Fatal(err)
	}
	if v, err := RegString(HKEY_CURRENT_USER, key, "Other"); err != nil || v != "x" {
		t.Errorf("another value or the key went: %q, %v", v, err)
	}
	if _, err := RegString(HKEY_CURRENT_USER, key, "A"); err == nil {
		t.Error("value A left")
	}
	if err := RegDeleteKeyNoLink(HKEY_CURRENT_USER, key, []string{"Other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := RegString(HKEY_CURRENT_USER, key, "Other"); err == nil {
		t.Error("key left")
	}
}
