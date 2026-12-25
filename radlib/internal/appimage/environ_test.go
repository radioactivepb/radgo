package appimage

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
)

func TestClean(t *testing.T) {
	const img = "/home/u/Pad.AppImage"
	files := map[string]fs.FileMode{img: 0o755, "/tmp/appimage_extracted_0a": fs.ModeDir | 0o700}
	account := func() (string, error) { return "/home/u", nil }
	mounted := map[string]string{"APPIMAGE": img, "APPDIR": "/tmp/.mount_PadAbC", "ARGV0": "./Pad.AppImage", "OWD": "/home/u/docs"}
	unpacked := map[string]string{"APPIMAGE": img, "APPDIR": "/tmp/appimage_extracted_0a", "ARGV0": "./Pad.AppImage", "OWD": "/outer"}
	all := func(m map[string]string) []string {
		return []string{"PATH=/bin", "APPIMAGE=" + m["APPIMAGE"], "APPDIR=" + m["APPDIR"], "ARGV0=" + m["ARGV0"], "OWD=" + m["OWD"], "LANG=C"}
	}
	rest := []string{"PATH=/bin", "LANG=C"}
	tests := []struct {
		name  string
		own   map[string]string // this process's environment
		exe   string
		files map[string]fs.FileMode
		home  func() (string, error)
		env   []string
		want  []string
	}{
		{"mounted", mounted, "/tmp/.mount_PadAbC/usr/bin/pad", files, account, all(mounted), rest},
		// The runtime sets no OWD when it unpacks, so one there is another's.
		{"extract-and-run", unpacked, "/tmp/appimage_extracted_0a/pad", files, account, all(unpacked), []string{"PATH=/bin", "OWD=/outer", "LANG=C"}},
		{"image moved since", mounted, "/tmp/.mount_PadAbC/pad", nil, account, all(mounted), rest},
		{"inherited from a terminal AppImage", mounted, "/usr/bin/pad", files, account, all(mounted), all(mounted)},
		{"no AppImage", nil, "/usr/bin/pad", files, account, []string{"APPIMAGE=", "HOME=.home"}, []string{"APPIMAGE=", "HOME=.home"}},
		{"values the caller set", mounted, "/tmp/.mount_PadAbC/pad", files, account,
			[]string{"APPIMAGE=/other.AppImage", "APPDIR=/other", "ARGV0=other", "OWD=/srv", "OWD2=/home/u/docs", "ARGV0", ""},
			[]string{"APPIMAGE=/other.AppImage", "APPDIR=/other", "ARGV0=other", "OWD=/srv", "OWD2=/home/u/docs", "ARGV0", ""}},
		{"portable home and config", mounted, "/tmp/.mount_PadAbC/pad", files, account,
			[]string{"HOME=" + img + ".home", "XDG_CONFIG_HOME=" + img + ".config"},
			[]string{"HOME=/home/u"}},
		{"own home and config", mounted, "/tmp/.mount_PadAbC/pad", files, account,
			[]string{"HOME=/home/u", "XDG_CONFIG_HOME=/home/u/cfg"},
			[]string{"HOME=/home/u", "XDG_CONFIG_HOME=/home/u/cfg"}},
		{"account home not known", mounted, "/tmp/.mount_PadAbC/pad", files,
			func() (string, error) { return "", errors.New("no such user") },
			[]string{"HOME=" + img + ".home"}, []string{"HOME=" + img + ".home"}},
		{"portable folders of an inherited AppImage", mounted, "/usr/bin/pad", files, account,
			[]string{"HOME=" + img + ".home", "XDG_CONFIG_HOME=" + img + ".config"},
			[]string{"HOME=" + img + ".home", "XDG_CONFIG_HOME=" + img + ".config"}},
		{"nothing left", mounted, "/tmp/.mount_PadAbC/pad", files, account, []string{"APPDIR=/tmp/.mount_PadAbC"}, []string{}},
		{"empty", mounted, "/usr/bin/pad", files, account, []string{}, []string{}},
	}
	for _, tt := range tests {
		in := slices.Clone(tt.env)
		got := fake(tt.own, tt.exe, tt.files).clean(tt.env, tt.home)
		if !slices.Equal(got, tt.want) || got == nil {
			t.Errorf("%s: clean() = %#v, want %#v", tt.name, got, tt.want)
		}
		if !slices.Equal(tt.env, in) {
			t.Errorf("%s: clean() changed its argument", tt.name)
		}
	}
}

func TestUnpackedByName(t *testing.T) {
	for dir, want := range map[string]bool{
		"/tmp/.mount_PadAbC": false, "/tmp/.mount_PadAbC/usr": false,
		"/tmp/appimage_extracted_0a": true, "/tmp/appimage_extracted_0a/usr": true,
		"/tmp/appimage_extracted_0a/.mount_PadAbC": false, "/opt/pad": false, ".": false,
	} {
		if got := unpackedByName(dir); got != want {
			t.Errorf("unpackedByName(%q) = %v", dir, got)
		}
	}
}
