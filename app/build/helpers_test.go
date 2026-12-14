package build

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGoEnv(t *testing.T) {
	last := func(env []string, key string) string {
		v := ""
		for _, e := range env {
			if strings.HasPrefix(e, key+"=") {
				v = e[len(key)+1:]
			}
		}
		return v
	}
	tests := []struct {
		name   string
		target *Target
		extra  []string
		checks map[string]string
	}{
		{"nil target", nil, nil, map[string]string{"CGO_ENABLED": "0"}},
		{"target", &Target{OS: "windows", Arch: "arm64"}, nil,
			map[string]string{"CGO_ENABLED": "0", "GOOS": "windows", "GOARCH": "arm64"}},
		{"extra wins", &Target{OS: "linux", Arch: "386"}, []string{"GOARCH=amd64", "FOO=bar"},
			map[string]string{"GOOS": "linux", "GOARCH": "amd64", "FOO": "bar"}},
		{"extra overrides cgo", nil, []string{"CGO_ENABLED=1"}, map[string]string{"CGO_ENABLED": "1"}},
	}
	for _, tc := range tests {
		env := goEnv(tc.target, tc.extra)
		for k, want := range tc.checks {
			if got := last(env, k); got != want {
				t.Errorf("%s: %s = %q, want %q", tc.name, k, got, want)
			}
		}
	}
}

func TestForTargets(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		targets []Target
		failOn  map[string]bool
		wantErr []string
	}{
		{"none", nil, nil, nil},
		{"all ok", []Target{{"linux", "amd64"}, {"darwin", "arm64"}}, nil, nil},
		{"one fails", []Target{{"linux", "amd64"}, {"darwin", "arm64"}},
			map[string]bool{"darwin/arm64": true}, []string{"darwin/arm64: boom"}},
		{"all fail", []Target{{"linux", "amd64"}, {"windows", "386"}},
			map[string]bool{"linux/amd64": true, "windows/386": true},
			[]string{"linux/amd64: boom", "windows/386: boom"}},
	}
	for _, tc := range tests {
		var calls atomic.Int32
		err := forTargets(tc.targets, func(tg Target) error {
			calls.Add(1)
			if tc.failOn[tg.String()] {
				return boom
			}
			return nil
		})
		if int(calls.Load()) != len(tc.targets) {
			t.Errorf("%s: %d calls, want %d", tc.name, calls.Load(), len(tc.targets))
		}
		if len(tc.wantErr) == 0 {
			if err != nil {
				t.Errorf("%s: unexpected error %v", tc.name, err)
			}
			continue
		}
		if err == nil || !errors.Is(err, boom) {
			t.Fatalf("%s: err = %v, want wrapping boom", tc.name, err)
		}
		lines := strings.Split(err.Error(), "\n")
		slices.Sort(lines)
		if !slices.Equal(lines, tc.wantErr) {
			t.Errorf("%s: err lines = %q, want %q", tc.name, lines, tc.wantErr)
		}
	}
}

func TestSHA256Sum(t *testing.T) {
	tests := []struct{ name, in, hex string }{
		{"empty", "", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"abc", "abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	}
	for _, tc := range tests {
		got := sha256Sum([]byte(tc.in))
		if hex.EncodeToString(got) != tc.hex || len(got) != sha256.Size {
			t.Errorf("%s: sha256Sum = %x, want %s", tc.name, got, tc.hex)
		}
	}
}
