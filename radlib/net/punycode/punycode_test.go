package punycode

import "testing"

// RFC 3492 section 7.1 samples (lowercased).
var samples = []struct{ uni, puny string }{
	{"ليهمابتكلموشعربي؟", "egbpdaj6bu4bxfgehfvwxn"},
	{"他们为什么不说中文", "ihqwcrb4cv8a8dqg056pqjye"},
	{"Pročprostěnemluvíčesky", "Proprostnemluvesky-uyb24dma41a"},
	{"למההםפשוטלאמדבריםעברית", "4dbcagdahymbxekheh6e0a7fei0b"},
	{"3年B組金八先生", "3B-ww4c5e180e575a65lsy2b"},
	{"安室奈美恵-with-SUPER-MONKEYS", "-with-SUPER-MONKEYS-pc58ag80a8qai00g7n9n"},
	{"Hello-Another-Way-それぞれの場所", "Hello-Another-Way--fc4qua05auwb3674vfr0b"},
	{"ひとつ屋根の下2", "2-u9tlzr9756bt3uc0v"},
	{"MajiでKoiする5秒前", "MajiKoi5-783gue6qz075azm5e"},
	{"-> $1.00 <-", "-> $1.00 <--"},
	{"bücher", "bcher-kva"},
}

func TestSamples(t *testing.T) {
	for _, s := range samples {
		got, err := Encode(s.uni)
		if err != nil || got != s.puny {
			t.Errorf("Encode(%q) = %q, %v; want %q", s.uni, got, err, s.puny)
		}
		back, err := Decode(s.puny)
		if err != nil || back != s.uni {
			t.Errorf("Decode(%q) = %q, %v; want %q", s.puny, back, err, s.uni)
		}
	}
}

func TestInvalid(t *testing.T) {
	for _, s := range []string{"a-!", "99999999999", "ü-abc", "a-z9999999999999999"} {
		if _, err := Decode(s); err == nil {
			t.Errorf("Decode(%q) succeeded", s)
		}
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add("bücher")
	f.Fuzz(func(t *testing.T, s string) {
		enc, err := Encode(s)
		if err != nil {
			return
		}
		dec, err := Decode(enc)
		if err != nil {
			t.Fatalf("Decode(Encode(%q)=%q): %v", s, enc, err)
		}
		if dec != string([]rune(s)) {
			t.Fatalf("round trip %q -> %q -> %q", s, enc, dec)
		}
		Decode(s) // must not panic
	})
}
