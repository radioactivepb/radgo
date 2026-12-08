package locale

import (
	"fmt"
	"testing"
)

func TestFromPOSIX(t *testing.T) {
	for in, want := range map[string]string{
		"de_DE.UTF-8":          "de-DE",
		"en_GB":                "en-GB",
		"sr_RS@latin":          "sr-Latn-RS",
		"ca_ES.UTF-8@valencia": "ca-ES-valencia",
		"de_DE@euro":           "de-DE",
		"uz_UZ@cyrillic":       "uz-Cyrl-UZ",
		"pt_BR.utf8":           "pt-BR",
		"C":                    "en-US-u-va-posix",
		"C.UTF-8":              "en-US-u-va-posix",
		"POSIX":                "en-US-u-va-posix",
		"zh_TW":                "zh-TW",
		"iw_IL":                "he-IL",
	} {
		got, err := FromPOSIX(in)
		if err != nil || got.String() != want {
			t.Errorf("FromPOSIX(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := FromPOSIX("x_?"); err == nil {
		t.Error("FromPOSIX accepted garbage")
	}
}

func TestFromEnv(t *testing.T) {
	set := func(kv ...string) {
		for _, k := range []string{"LC_ALL", "LC_TIME", "LC_MESSAGES", "LANG", "LANGUAGE"} {
			t.Setenv(k, "")
		}
		for i := 0; i < len(kv); i += 2 {
			t.Setenv(kv[i], kv[i+1])
		}
	}
	for _, c := range []struct {
		env       []string
		cat, want string
	}{
		{nil, "LC_TIME", "en-US"},
		{[]string{"LANG", "fr_FR.UTF-8"}, "LC_TIME", "fr-FR"},
		{[]string{"LANG", "fr_FR.UTF-8", "LC_TIME", "en_GB.UTF-8"}, "LC_TIME", "en-GB"},
		{[]string{"LANG", "fr_FR.UTF-8", "LC_TIME", "en_GB.UTF-8", "LC_ALL", "de_DE"}, "LC_TIME", "de-DE"},
		{[]string{"LANG", "fr_FR.UTF-8", "LANGUAGE", "nl:en"}, "LC_MESSAGES", "nl"},
		{[]string{"LANG", "fr_FR.UTF-8", "LANGUAGE", "nl:en"}, "LC_TIME", "fr-FR"},
		{[]string{"LANG", "C", "LANGUAGE", "nl:en"}, "LC_MESSAGES", "en-US-u-va-posix"},
		{[]string{"LANGUAGE", "nl"}, "LC_MESSAGES", "en-US"},
		{[]string{"LANG", "!!"}, "LC_TIME", "en-US"},
	} {
		set(c.env...)
		if got := FromEnv(c.cat).String(); got != c.want {
			t.Errorf("FromEnv(%s) with %v = %s, want %s", c.cat, c.env, got, c.want)
		}
	}
}

func ExampleFromPOSIX() {
	t, _ := FromPOSIX("sr_RS.UTF-8@latin")
	fmt.Println(t)
	// Output: sr-Latn-RS
}
