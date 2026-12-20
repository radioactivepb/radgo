package keyring

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

// TestCredentialWLayout pins CREDENTIALW's size and offsets on 32- and
// 64-bit targets (GOARCH=386 go test checks the 32-bit column).
func TestCredentialWLayout(t *testing.T) {
	var c credentialW
	type off struct {
		name     string
		got      uintptr
		w32, w64 uintptr
	}
	for _, o := range []off{
		{"size", unsafe.Sizeof(c), 52, 80},
		{"TargetName", unsafe.Offsetof(c.TargetName), 8, 8},
		{"Comment", unsafe.Offsetof(c.Comment), 12, 16},
		{"LastWritten", unsafe.Offsetof(c.LastWritten), 16, 24},
		{"CredentialBlobSize", unsafe.Offsetof(c.CredentialBlobSize), 24, 32},
		{"CredentialBlob", unsafe.Offsetof(c.CredentialBlob), 28, 40},
		{"Persist", unsafe.Offsetof(c.Persist), 32, 48},
		{"Attributes", unsafe.Offsetof(c.Attributes), 40, 56},
		{"TargetAlias", unsafe.Offsetof(c.TargetAlias), 44, 64},
		{"UserName", unsafe.Offsetof(c.UserName), 48, 72},
	} {
		want := o.w64
		if unsafe.Sizeof(uintptr(0)) == 4 {
			want = o.w32
		}
		if o.got != want {
			t.Errorf("CREDENTIALW %s = %d, want %d", o.name, o.got, want)
		}
	}
}

func TestCredTarget(t *testing.T) {
	for _, tc := range []struct {
		service, user string
	}{
		{"myapp", "ada"},
		{"myapp", ""},
		{"", "ada"},
		{"a:b", "c"},
		{"svc", "us:er"},
		{"日本", "ユーザー"},
	} {
		target := credTarget(tc.service, tc.user)
		svc, ok := splitTarget(target, tc.user)
		if !ok || svc != tc.service {
			t.Errorf("splitTarget(%q, %q) = %q, %v; want %q", target, tc.user, svc, ok, tc.service)
		}
	}
	if got := credTarget("myapp", "ada"); got != "myapp:ada" {
		t.Errorf("credTarget = %q, want go-keyring's %q", got, "myapp:ada")
	}
	if _, ok := splitTarget("WindowsLive:target=virtualapp/didlogical", "02abc"); ok {
		t.Error("a credential in another layout was taken for ours")
	}
	if svc, ok := splitTarget("MyApp:Ada", "ada"); !ok || svc != "MyApp" {
		t.Errorf("splitTarget with a user name in another case = %q, %v", svc, ok)
	}
	if _, ok := splitTarget("myapp", "myapp"); ok {
		t.Error("target equal to the user name split")
	}
}

func TestEnumFilter(t *testing.T) {
	for _, tc := range []struct {
		service string
		has     bool
		want    string
	}{
		{"myapp", true, "myapp:*"},
		{"", true, ":*"},
		{"", false, ""},
		{"x", false, ""},
		{"a*b", true, ""},
	} {
		if got := enumFilter(tc.service, tc.has); got != tc.want {
			t.Errorf("enumFilter(%q, %v) = %q, want %q", tc.service, tc.has, got, tc.want)
		}
	}
}

func TestMatchCred(t *testing.T) {
	for _, tc := range []struct {
		target, user, service, account string
		hasService, hasAccount         bool
		want                           string
		ok                             bool
	}{
		{"myapp:ada", "ada", "myapp", "", true, false, "myapp", true},
		{"myapp:ada", "ada", "myapp", "ada", true, true, "myapp", true},
		{"myapp:ada", "ada", "", "ada", false, true, "myapp", true},
		{"myapp:ada", "ada", "", "", false, false, "myapp", true},
		{"myapp:ada", "ada", "other", "", true, false, "", false},
		{"myapp:ada", "ada", "", "bob", false, true, "", false},
		// The filter "myapp:*" also returns service "myapp:x".
		{"myapp:x:ada", "ada", "myapp", "", true, false, "", false},
		{"myapp:x:ada", "ada", "myapp:x", "", true, false, "myapp:x", true},
		// Case does not matter, as in the Credential Manager.
		{"MyApp:Ada", "Ada", "myapp", "ada", true, true, "MyApp", true},
		{"MyApp:Ada", "ada", "myapp", "ada", true, true, "MyApp", true},
		// Not our layout.
		{"myapp", "ada", "myapp", "", true, false, "", false},
	} {
		got, ok := matchCred(tc.target, tc.user, tc.service, tc.account, tc.hasService, tc.hasAccount)
		if got != tc.want || ok != tc.ok {
			t.Errorf("matchCred(%q, %q, %q, %q, %v, %v) = %q, %v; want %q, %v", tc.target, tc.user,
				tc.service, tc.account, tc.hasService, tc.hasAccount, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCutUTF16(t *testing.T) {
	long := strings.Repeat("a", 300)
	if got := cutUTF16(long, maxCredComment); len(got) != 255 {
		t.Errorf("cut ASCII to %d bytes, want 255", len(got))
	}
	// 254 ASCII units then a surrogate pair: the pair does not fit and is
	// dropped whole.
	s := strings.Repeat("a", 254) + "😀" + "b"
	got := cutUTF16(s, 255)
	if got != strings.Repeat("a", 254) {
		t.Errorf("split a surrogate pair: %q", got[250:])
	}
	if n := len(utf16.Encode([]rune(cutUTF16(strings.Repeat("😀", 200), 255)))); n != 254 {
		t.Errorf("cut pairs to %d units, want 254", n)
	}
	if got := cutUTF16("short", 255); got != "short" {
		t.Errorf("short string changed: %q", got)
	}
	if got := cutUTF16("\xff\xfe", 1); got != "\xff" {
		t.Errorf("invalid UTF-8 cut to %q", got)
	}
}

func TestFiletime(t *testing.T) {
	if !filetime(0, 0).IsZero() {
		t.Error("zero FILETIME is not the zero time")
	}
	// 2026-12-20 00:00:00 UTC.
	want := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	ticks := uint64(want.Unix()+11644473600) * 10000000
	if got := filetime(uint32(ticks), uint32(ticks>>32)); !got.Equal(want) {
		t.Errorf("filetime = %v, want %v", got, want)
	}
}
