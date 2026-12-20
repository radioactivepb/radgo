package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A DatePicker is as wide as its widest date, also in a style that
// names the weekday, and never draws the date over its icon (#255).
func TestIssue255DatePickerWidestDate(t *testing.T) {
	for _, tag := range []string{"en-US", "de-DE", "fr-FR", "fi-FI", "ru-RU", "ja-JP"} {
		for _, style := range []string{"full", "long", "medium", "short"} {
			dp := NewDatePicker(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), nil)
			dp.DateStyle = style
			dp.Calendar().Locale = tag
			calRoot(t, "en-US", dp)
			th := dp.Theme()
			f := th.Body()
			size := dp.Measure(Constraints{MaxW: 1e6, MaxH: 1e6})
			reserved := size.W - 2*th.Padding - 26
			toIcon := size.W - 2*th.Padding - datePickerIcon - datePickerGap
			// The year Measure looks at is not one of these.
			for _, year := range []int{2026, 2004, 1999} {
				wmax, worst := 0.0, ""
				for d := time.Date(year, 1, 1, 12, 0, 0, 0, time.UTC); d.Year() == year; d = d.AddDate(0, 0, 1) {
					dp.SetSelected(d)
					if w := f.Advance(dp.Text()); w > wmax {
						wmax, worst = w, dp.Text()
					}
				}
				// Another year's digits and weekdays may add a pixel or two.
				if wmax > reserved+2 {
					t.Errorf("%s %s: widest date of %d %q is %.1f wide, Measure reserved %.1f", tag, style, year, worst, wmax, reserved)
				}
				if wmax > toIcon {
					t.Errorf("%s %s: widest date of %d %q is %.1f wide and is cut short: %.1f to the icon", tag, style, year, worst, wmax, toIcon)
				}
			}
			if again := dp.Measure(Constraints{MaxW: 1e6, MaxH: 1e6}); again != size {
				t.Errorf("%s %s: Measure changed with the date: %v, then %v", tag, style, size, again)
			}
		}
	}
	// The width follows the style and the locale.
	dp := NewDatePicker(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	calRoot(t, "en-US", dp)
	c := Constraints{MaxW: 1e6, MaxH: 1e6}
	medium := dp.Measure(c).W
	dp.DateStyle = "full"
	full := dp.Measure(c).W
	dp.Calendar().Locale = "ja-JP"
	ja := dp.Measure(c).W
	if !(full > medium+50) || !(ja < full-50) {
		t.Errorf("Measure: en-US medium %.1f, en-US full %.1f, ja-JP full %.1f", medium, full, ja)
	}
}

// The date is drawn clear of the icon: at its natural width, and cut
// short where the picker is given less room than it asks for.
func TestIssue255DatePickerIconClear(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		for _, width := range []float64{0, 120} { // 0: the width it asks for
			name := fmt.Sprintf("rtl %v, width %v", rtl, width)
			frame := func(sel time.Time) (*gfx.Surface, gfx.Rect, *DatePicker) {
				dp := NewDatePicker(sel, nil)
				dp.DateStyle = "full"
				dp.Placeholder = ""
				dp.Calendar().Locale = "en-US"
				var w Widget = dp
				if width > 0 {
					w = WithSize(dp, width, 0)
				}
				r, h := newTestRoot(t, 400, 100, Column(w).WithAlign(AlignStart).WithPadding(Pad(10)))
				if rtl {
					r.SetDirection(DirRTL)
				}
				fb := frameOf(r, h)
				return fb, dp.WindowRect(), dp
			}
			empty, wr, _ := frame(time.Time{})
			// 30 September 2026 is the widest date of the year in en-US.
			dated, wr2, dp := frame(time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC))
			if wr != wr2 {
				t.Fatalf("%s: the picker is at %+v without a date and %+v with one", name, wr, wr2)
			}
			if width > 0 && wr.W != width {
				t.Fatalf("%s: the picker is %v wide", name, wr.W)
			}
			th := dp.Theme()
			// The icon and the gap beside it look the same with and
			// without a date.
			zone := gfx.Rect{X: wr.X + wr.W - th.Padding - datePickerIcon - datePickerGap + 1, Y: wr.Y + 3, W: datePickerIcon + datePickerGap - 1, H: wr.H - 6}
			text := gfx.Rect{X: wr.X + th.Padding, Y: wr.Y + 3, W: wr.W - 2*th.Padding - datePickerIcon - datePickerGap, H: wr.H - 6}
			if rtl {
				zone.X = wr.X + th.Padding
				text.X = zone.X + zone.W + 1
			}
			diff := 0
			for y := int(zone.Y); y < int(zone.Y+zone.H); y++ {
				for x := int(zone.X); x < int(zone.X+zone.W); x++ {
					i := y*empty.Stride + x*4
					if [4]uint8(empty.Pix[i:i+4]) != [4]uint8(dated.Pix[i:i+4]) {
						diff++
					}
				}
			}
			if diff > 0 {
				t.Errorf("%s: %d pixels of the icon and its gap differ with a date: the date is drawn over them", name, diff)
			}
			if lo, _ := inkX(dated, zone, th.Control); lo < 0 {
				t.Errorf("%s: no icon in %+v", name, zone)
			}
			if lo, _ := inkX(dated, text, th.Control); lo < 0 {
				t.Errorf("%s: no date in %+v", name, text)
			}
		}
	}
}
