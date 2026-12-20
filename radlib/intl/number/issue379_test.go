package number

import "testing"

// SYS-9: the locale's currencyDecimal / currencyGroup symbols (fr-CH: ".")
// are only applied when the numbering system is latn. With another
// numbering system the other latn symbols of the locale are still used
// (fr-CH group "'"), but the currency decimal is not, so the amount is
// written with a decimal comma. ICU 78.3 / CLDR 48 (Node 22
// Intl.NumberFormat) gives "๕.๙๓ CNY" and "١٬٢٣٤٫... -> ٥.٩٣".
func TestIssue379CurrencyDecimalOtherNumberingSystem(t *testing.T) {
	latn, err := New("fr-CH", Options{Style: "currency", Currency: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := latn.Format(5.93), "5.93\u00a0CNY"; got != want {
		t.Fatalf("latn: got %q want %q", got, want)
	}
	for nu, want := range map[string]string{
		"thai":     "๕.๙๓\u00a0CNY",
		"fullwide": "５.９３\u00a0CNY",
		"deva":     "५.९३\u00a0CNY",
	} {
		f, err := New("fr-CH", Options{Style: "currency", Currency: "CNY", NumberingSystem: nu})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(5.93); got != want {
			t.Errorf("fr-CH CNY numberingSystem=%s: got %q, want %q (as with latn digits and in ICU)", nu, got, want)
		}
	}
}
