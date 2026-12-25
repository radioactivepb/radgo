package msix

import "testing"

func TestInPackageCache(t *testing.T) {
	for path, want := range map[string]bool{
		`\\?\C:\Users\u\AppData\Local\Packages\App_abc123\LocalCache\Local\x.tmp`: true,
		`C:\Users\u\appdata\local\packages\App_abc123\localcache\Roaming\a\b`:     true,
		`\\?\C:\Users\u\AppData\Local\x.tmp`:                                      false,
		`C:\Users\u\AppData\Local\Packages\App_abc123\LocalState\x.tmp`:           false,
		`C:\Users\u\AppData\Local\Packages\LocalCache`:                            false,
		`C:\Users\u\AppData\Local\Packages\App_abc123\AC\Temp\x.tmp`:              false,
		`D:\work\packages\localcache.tmp`:                                         false,
	} {
		if got := inPackageCache(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestValidFamily(t *testing.T) {
	for family, want := range map[string]bool{
		"Microsoft.WindowsTerminal_8wekyb3d8bbwe": true,
		"Claude_pzs8sxrjxfjjc":                    true,
		"a-b.c_0":                                 true,
		"":                                        false,
		"NoPublisher":                             false,
		"_abc":                                    false,
		"a_":                                      false,
		"a_b_c":                                   false,
		`..\x_abc`:                                false,
		"../x_abc":                                false,
		".._abc":                                  false,
		"a b_abc":                                 false,
		"a_abc\x00":                               false,
	} {
		if got := validFamily(family); got != want {
			t.Errorf("%q: %v", family, got)
		}
	}
}
