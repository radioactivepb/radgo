package wincom

import "testing"

func TestParseGUID(t *testing.T) {
	g, err := ParseGUID("{DCB00C01-570F-4A9B-8D69-199FDBA5723B}")
	want := GUID{Data1: 0xDCB00C01, Data2: 0x570F, Data3: 0x4A9B, Data4: [8]byte{0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}}
	if err != nil || g != want {
		t.Fatalf("ParseGUID = %+v, %v", g, err)
	}
	if g2, err := ParseGUID("dcb00c01-570f-4a9b-8d69-199fdba5723b"); err != nil || g2 != want {
		t.Errorf("without braces, lower case: %+v, %v", g2, err)
	}
	if s := FormatGUID(g); s != "{dcb00c01-570f-4a9b-8d69-199fdba5723b}" {
		t.Errorf("FormatGUID = %s", s)
	}
	for _, bad := range []string{"", "{}", "dcb00c01570f4a9b8d69199fdba5723b", "{dcb00c01-570f-4a9b-8d69-199fdba5723b",
		"zcb00c01-570f-4a9b-8d69-199fdba5723b", "dcb00c01-570f-4a9b-8d69_199fdba5723b"} {
		if _, err := ParseGUID(bad); err == nil {
			t.Errorf("ParseGUID(%q) accepted", bad)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("MustGUID did not panic")
		}
	}()
	MustGUID("nope")
}

// TestParameterizedIID checks the algorithm against interface IDs that
// Windows' own metadata gives.
func TestParameterizedIID(t *testing.T) {
	for sig, want := range map[string]string{
		// IIterable<String>
		"pinterface({faa585ea-6214-4217-afda-7f46de5869b3};string)": "{e2fcc7c1-3bfc-5a0b-b2b0-72e769d1cb7e}",
		// IVectorView<String>
		"pinterface({bbe1fa4c-b0e3-4583-baef-1f1b2e483e56};string)": "{2f13c006-a03a-5f69-b090-75a43e33423e}",
	} {
		if got := FormatGUID(ParameterizedIID(sig)); got != want {
			t.Errorf("ParameterizedIID(%s) = %s, want %s", sig, got, want)
		}
	}
}
