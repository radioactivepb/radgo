package xlsx

import (
	"archive/zip"
	"bytes"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Regression tests for the 0.7 bug hunt: small files and format codes that
// cost seconds or hundreds of megabytes.

const ampT = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// ampBook builds a workbook with one sheet, s1, from the pieces given.
func ampBook(t *testing.T, sheets, data, sst, format string) []byte {
	t.Helper()
	rel := func(id, typ, target string) string {
		return `<Relationship Id="` + id + `" Type="` + ampT + typ + `" Target="` + target + `"/>`
	}
	parts := map[string]string{
		"_rels/.rels":                `<Relationships>` + rel("r", "officeDocument", "xl/workbook.xml") + `</Relationships>`,
		"xl/workbook.xml":            `<workbook xmlns:r="x"><sheets>` + sheets + `</sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships>` + rel("s1", "worksheet", "worksheets/sheet1.xml") + rel("st", "styles", "styles.xml") + rel("ss", "sharedStrings", "sharedStrings.xml") + `</Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData>` + data + `</sheetData></worksheet>`,
		"xl/sharedStrings.xml":       `<sst>` + sst + `</sst>`,
		"xl/styles.xml":              `<styleSheet><numFmts><numFmt numFmtId="200" formatCode="` + format + `"/></numFmts><cellXfs><xf numFmtId="0"/><xf numFmtId="200"/></cellXfs></styleSheet>`,
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, s := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const ampSheet = `<sheet name="a" r:id="s1"/>`

func ampOpen(t *testing.T, b []byte) *Workbook {
	t.Helper()
	wb, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

// ampCost runs f and fails if it allocates more than maxMB or takes much
// longer than maxTime.
func ampCost(t *testing.T, maxMB uint64, maxTime time.Duration, f func()) {
	t.Helper()
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	start := time.Now()
	f()
	d := time.Since(start)
	runtime.ReadMemStats(&b)
	if testutil.RaceEnabled {
		maxTime *= 10
		maxMB *= 2
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > maxMB {
		t.Errorf("allocated %d MB, want at most %d", mb, maxMB)
	}
	if d > maxTime {
		t.Errorf("took %v, want at most %v", d, maxTime)
	}
}

func TestLongFormatCodeCost(t *testing.T) {
	for _, c := range []struct {
		name, code string
		v          float64
		calls      int
	}{
		{"literals", strings.Repeat("x", 1000) + "0", 1, 1000},
		{"optional decimals", "0." + strings.Repeat("#", 1000), 1, 2000},
		{"commas", "0" + strings.Repeat(",", 1000), 1, 20000},
		{"fraction digits of a second", "ss." + strings.Repeat("0", 1000), 1.5, 1000},
		{"exponent digits", "0E+" + strings.Repeat("0", 1000), 1, 1000},
		{"fraction", "# ?????/?????", 0.1234567, 200000},
	} {
		t.Run(c.name, func(t *testing.T) {
			ampCost(t, 600, 3*time.Second, func() {
				for range c.calls {
					FormatNumber(c.v, c.code, false)
				}
			})
		})
	}
}

// Fractions are the closest ones with the digits of the format.
func TestNearestFractionMatchesSearch(t *testing.T) {
	for _, v := range []float64{0, 0.5, 1.0 / 3, 0.1234567, 0.999999, 0.0001, 0.00004, 3.14159265358979, 2.71828, 0.2625, 1234.5678, 1e-9, 0.5000001} {
		for _, digits := range []int{3, 4} {
			maxDen := []int{3: 999, 4: 9999}[digits]
			num, den, best := 0, 1, -1.0
			for d := 1; d <= maxDen; d++ {
				n := float64(int(v*float64(d) + 0.5))
				e := v - n/float64(d)
				if e < 0 {
					e = -e
				}
				if best < 0 || e < best-1e-12 {
					best, num, den = e, int(n), d
				}
			}
			code := strings.Repeat("?", digits) + "/" + strings.Repeat("?", digits)
			gn, gd, ok := strings.Cut(strings.ReplaceAll(FormatNumber(v, code, false), " ", ""), "/")
			want := strconv.Itoa(num) + "/" + strconv.Itoa(den)
			if got := gn + "/" + gd; !ok || num != 0 && got != want {
				t.Errorf("%v as %s: %q, want %q", v, code, got, want)
			}
		}
	}
}

func TestTextFormatRepeatsText(t *testing.T) {
	b := ampBook(t, ampSheet, `<row>`+strings.Repeat(`<c t="s" s="1"><v>0</v></c>`, 20)+`</row>`,
		`<si><t>`+strings.Repeat("a", 64<<10)+`</t></si>`, strings.Repeat("@", 1000))
	s := ampOpen(t, b).Sheets[0]
	ampCost(t, 100, 5*time.Second, func() {
		rows, err := s.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(rows[0][0]); n > 1<<20 {
			t.Errorf("a cell of %d bytes from a 64 KiB string", n)
		}
	})
}

func TestReadAllTextBound(t *testing.T) {
	b := ampBook(t, ampSheet, strings.Repeat(`<row><c t="s" s="1"><v>0</v></c></row>`, 5000),
		`<si><t>`+strings.Repeat("a", 64<<10)+`</t></si>`, `&quot;x&quot;@`)
	if _, err := ampOpen(t, b).Sheets[0].ReadAll(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("320 MiB of formatted text: %v, want ErrTooLarge", err)
	}
}
