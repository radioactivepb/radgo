// Package chart draws charts for dashboards, monitors and reports with
// the radui Painter: lines and areas over numbers or time, bars,
// sparklines, gauges and donuts.
//
// Data lives in a Series, a bounded buffer of (x, y) points in x order
// that one or more charts show at once. Appending a point repaints
// every chart that shows the series. A Series keeps at most its
// capacity (DefaultCapacity unless SeriesOptions says otherwise); the
// oldest points go first, so a live chart runs for days in a fixed
// amount of memory.
//
//	cpu := chart.NewSeries("CPU", nil)
//	cpu.AppendTime(time.Now(), 42)
//
// Times are x values in seconds since the Unix epoch: TimeX and XTime
// convert. An Axis with Time set puts ticks on calendar steps and
// labels them in the Root's locale with intl/datetime; numeric axes
// use intl/number.
//
// Series without a colour of their own take one of eight palette
// colours (LightPalette or DarkPalette, by the theme's scheme), in a
// fixed order, and keep it, so a series has the same colour in every
// chart. Axis labels and grid lines use the theme's text and border
// colours.
//
// # Bad numbers
//
// Data often comes from outside the program. A NaN or infinite y value
// is a gap in the line. Series.Append refuses an x that is not finite
// or that is less than the newest x, and Series.SetPoints refuses
// unordered input whole. Axis ranges and ticks stay finite and bounded
// for any float64 input.
//
// # Threading
//
// Everything in this package is for the UI goroutine, like package
// widget. A sampler on another goroutine hands values over with
// widget.Root.Post.
//
// A chart watches its series while it has a Root. A Root that is never
// taken down, such as the one widget/pdfexport lays the content out in,
// keeps such a chart, and repaints it, for as long as the series lives.
// To export charts over live data, draw them over copies of the series
// (SetPoints).
//
// # Words
//
// The few words charts make up themselves (the spoken summary, the
// "Other" slice, the "Copy data" menu item) are English. Apps that show
// another language replace them: see the SetDescription,
// SetOtherLabel and PointLabel members, and Base.ContextMenu.
//
// # Status
//
// Experimental: its API was read for the compatibility promise in 1.5, which
// found nothing to change. What is missing is a check of what screen readers
// say on Windows; on macOS a line chart's values were heard with VoiceOver
// (0.3). Visual output is checked by golden tests only.
package chart
