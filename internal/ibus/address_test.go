package ibus

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"
)

func fakeEnv(vars map[string]string, files map[string]string) env {
	return env{
		getenv: func(k string) string { return vars[k] },
		readFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, fs.ErrNotExist
		},
		exists: func(p string) bool { _, ok := files[p]; return ok },
	}
}

// native turns an expected path into the form filepath.Join gives, so the
// tests also pass where the separator is not "/" (ibus itself is used on
// Linux and the BSDs only).
func native(p string) string { return filepath.FromSlash(p) }

func TestAddressFile(t *testing.T) {
	id := map[string]string{"/etc/machine-id": "abc123\n"}
	both := map[string]string{"/var/lib/dbus/machine-id": "first\n", "/etc/machine-id": "second\n"}
	for _, tc := range []struct {
		name  string
		vars  map[string]string
		files map[string]string
		want  string
	}{
		{"file env wins", map[string]string{"IBUS_ADDRESS_FILE": "/x/y", "HOME": "/h", "DISPLAY": ":0"}, id, "/x/y"},
		{"display", map[string]string{"HOME": "/h", "DISPLAY": ":0"}, id, native("/h/.config/ibus/bus/abc123-unix-0")},
		{"screen cut off", map[string]string{"HOME": "/h", "DISPLAY": ":1.0"}, id, native("/h/.config/ibus/bus/abc123-unix-1")},
		{"host", map[string]string{"HOME": "/h", "DISPLAY": "box:2.1"}, id, native("/h/.config/ibus/bus/abc123-box-2")},
		{"no colon", map[string]string{"HOME": "/h", "DISPLAY": "box"}, id, native("/h/.config/ibus/bus/abc123-box-0")},
		{"no display", map[string]string{"HOME": "/h"}, id, native("/h/.config/ibus/bus/abc123-unix-0")},
		{"wayland wins", map[string]string{"HOME": "/h", "DISPLAY": ":0", "WAYLAND_DISPLAY": "wayland-0"}, id, native("/h/.config/ibus/bus/abc123-unix-wayland-0")},
		{"xdg config", map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": "/c", "DISPLAY": ":0"}, id, native("/c/ibus/bus/abc123-unix-0")},
		{"dbus machine id first", map[string]string{"HOME": "/h", "DISPLAY": ":0"}, both, native("/h/.config/ibus/bus/first-unix-0")},
		{"no machine id", map[string]string{"HOME": "/h", "DISPLAY": ":0"}, nil, native("/h/.config/ibus/bus/machine-id-unix-0")},
		{"no home", map[string]string{"DISPLAY": ":0"}, id, ""},
		{"socket path display", map[string]string{"HOME": "/h", "DISPLAY": "/tmp/x/sock"}, id, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := addressFile(fakeEnv(tc.vars, tc.files)); got != tc.want {
				t.Errorf("addressFile = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseAddressFile(t *testing.T) {
	const f = "# This file is created by ibus-daemon, please do not modify it.\n" +
		"# This file allows processes on the machine to find the\n" +
		"# ibus session bus with the below address.\n" +
		"# If the IBUS_ADDRESS environment variable is set, it will\n" +
		"# be used rather than this file.\n" +
		"IBUS_ADDRESS=unix:path=/home/j/.cache/ibus/dbus-AbCd,guid=0123456789abcdef\n" +
		"IBUS_DAEMON_PID=1234\n"
	if got, want := parseAddressFile([]byte(f)), "unix:path=/home/j/.cache/ibus/dbus-AbCd,guid=0123456789abcdef"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, bad := range []string{"", "# IBUS_ADDRESS=x\n", "IBUS_DAEMON_PID=1\n", "IBUS_ADDRESS=" + string(make([]byte, maxEnvAddress+1))} {
		if got := parseAddressFile([]byte(bad)); got != "" {
			t.Errorf("parseAddressFile(%.40q) = %q, want empty", bad, got)
		}
	}
}

func TestTargets(t *testing.T) {
	id := "/etc/machine-id"
	file := native("/h/.config/ibus/bus/m-unix-0")
	portal := Target{Portal: true, From: "portal"}
	for _, tc := range []struct {
		name  string
		vars  map[string]string
		files map[string]string
		want  []Target
	}{
		{"env", map[string]string{"IBUS_ADDRESS": "unix:path=/a", "HOME": "/h", "DISPLAY": ":0"},
			map[string]string{id: "m", file: "IBUS_ADDRESS=unix:path=/b\n"},
			[]Target{{Addr: "unix:path=/a", From: "IBUS_ADDRESS"}, portal}},
		{"file", map[string]string{"HOME": "/h", "DISPLAY": ":0"},
			map[string]string{id: "m", file: "IBUS_ADDRESS=unix:path=/b\n"},
			[]Target{{Addr: "unix:path=/b", From: file}, portal}},
		{"none", map[string]string{"HOME": "/h", "DISPLAY": ":0"}, map[string]string{id: "m"}, []Target{portal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := targets(fakeEnv(tc.vars, tc.files)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("targets = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCharsToBytes(t *testing.T) {
	for _, tc := range []struct {
		s    string
		n    uint32
		want int
	}{
		{"", 0, 0}, {"", 3, 0}, {"abc", 2, 2}, {"かな", 1, 3}, {"かな", 2, 6}, {"かな", 9, 6}, {"a😀b", 2, 5},
	} {
		if got := charsToBytes(tc.s, tc.n); got != tc.want {
			t.Errorf("charsToBytes(%q, %d) = %d, want %d", tc.s, tc.n, got, tc.want)
		}
	}
}

func TestDecodeText(t *testing.T) {
	attrs := []any{"IBusAttrList", map[string]any{}, []any{}}
	for _, tc := range []struct {
		v    any
		want string
		ok   bool
	}{
		{[]any{"IBusText", map[string]any{}, "日本", attrs}, "日本", true},
		{[]any{"IBusText", map[string]any{}, ""}, "", true},
		{[]any{"IBusAttrList", map[string]any{}, "x", attrs}, "", false},
		{[]any{"IBusText", map[string]any{}, uint32(1), attrs}, "", false},
		{[]any{"IBusText"}, "", false},
		{"IBusText", "", false},
		{[]any{"IBusText", map[string]any{}, "\xff", attrs}, "", false},
		{[]any{"IBusText", map[string]any{}, string(make([]byte, MaxText+1)), attrs}, "", false},
	} {
		got, ok := decodeText(tc.v)
		if got != tc.want || ok != tc.ok {
			t.Errorf("decodeText(%.60v) = %q, %v; want %q, %v", tc.v, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/org/freedesktop/IBus/InputContext_12": true, "/": true, "": false, "x": false,
		"/a/": false, "/a//b": false, "/a'b": false, "/a b": false,
	} {
		if got := validPath(p); got != want {
			t.Errorf("validPath(%q) = %v", p, got)
		}
	}
}
