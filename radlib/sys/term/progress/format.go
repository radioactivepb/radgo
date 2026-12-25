package progress

import (
	"fmt"
	"math/bits"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// rateWindow is how far back the rate looks.
const rateWindow = 5 * time.Second

var (
	spinUnicode = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spinASCII   = []string{"|", "/", "-", "\\"}
)

// line formats a bar. cols 0 means a plain line, with no bar or spinner.
// Called with d.mu held.
func (d *Display) line(b *Bar, cols int) string {
	var parts []string
	label := b.label
	if cols > 0 {
		label = ansi.Truncate(label, max(cols/3, 8), d.tail(), ansi.Runes)
	}
	switch {
	case b.ended && b.failed != "":
		mark := "✗"
		if d.ascii || cols == 0 {
			mark = "FAILED"
		}
		parts = append(parts, mark, label+":", b.failed)
	case b.ended:
		mark := "✓"
		if d.ascii || cols == 0 {
			mark = "done"
		}
		parts = append(parts, mark, label, counts(b))
		end := b.endAt // the line may be written later (holding)
		if end.IsZero() {
			end = d.now()
		}
		if el := end.Sub(b.start); el >= time.Second {
			parts = append(parts, "in "+duration(el))
		}
	default:
		if cols == 0 {
			parts = append(parts, label+":")
			if b.total > 0 {
				parts = append(parts, strings.TrimSpace(percent(b)))
			}
		} else if b.total < 0 {
			frames := spinUnicode
			if d.ascii {
				frames = spinASCII
			}
			parts = append(parts, frames[d.frame%len(frames)], label)
		} else {
			parts = append(parts, label, "", percent(b)) // "" is the bar
		}
		parts = append(parts, counts(b))
		now := d.now()
		if r := rate(b, now); r != "" {
			parts = append(parts, r)
		}
		if e := eta(b, now); e != "" {
			parts = append(parts, e)
		}
	}
	if b.text != "" && !b.ended {
		parts = append(parts, b.text)
	}
	if cols == 0 {
		return strings.Join(nonEmpty(parts), " ")
	}
	// Give the bar the room the other parts leave, within limits.
	for i, p := range parts {
		if p == "" && i == 1 && !b.ended {
			rest := ansi.Width(strings.Join(parts, " "), ansi.Runes) + 2
			parts[i] = d.bar(b, min(max(cols-1-rest, 10), 40))
		}
	}
	return ansi.Truncate(strings.Join(parts, " "), cols-1, d.tail(), ansi.Runes)
}

func nonEmpty(p []string) []string {
	out := p[:0:0]
	for _, s := range p {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// bar draws the filled bar, w cells wide inside its brackets.
func (d *Display) bar(b *Bar, w int) string {
	fill := 0
	if b.total > 0 {
		fill = part(b.done, b.total, w)
	}
	if d.ascii {
		return "[" + strings.Repeat("#", fill) + strings.Repeat("-", w-fill) + "]"
	}
	return "[" + strings.Repeat("█", fill) + strings.Repeat("░", w-fill) + "]"
}

func percent(b *Bar) string {
	if b.total <= 0 {
		return ""
	}
	return fmt.Sprintf("%3d%%", part(b.done, b.total, 100))
}

// part is done out of total as a part of whole, from 0 to whole, rounded
// down. total is above 0; done times whole may be past int64.
func part(done, total int64, whole int) int {
	hi, lo := bits.Mul64(uint64(min(max(done, 0), total)), uint64(whole))
	q, _ := bits.Div64(hi, lo, uint64(total))
	return int(q)
}

func counts(b *Bar) string {
	if b.unit == Bytes {
		if b.total >= 0 {
			return size(b.done) + "/" + size(b.total)
		}
		return size(b.done)
	}
	if b.total >= 0 {
		return fmt.Sprintf("%d/%d", b.done, b.total)
	}
	return fmt.Sprint(b.done)
}

// tail marks cut text.
func (d *Display) tail() string {
	if d.ascii {
		return "..."
	}
	return "…"
}

// perSecond is the recent rate up to now, or a negative number if
// unknown. With no new samples the rate falls as time goes on.
func perSecond(b *Bar, now time.Time) float64 {
	if len(b.samples) < 2 {
		return -1
	}
	f, l := b.samples[0], b.samples[len(b.samples)-1]
	if l.t.Sub(f.t) < 500*time.Millisecond {
		return -1
	}
	dt := max(now.Sub(f.t), l.t.Sub(f.t)).Seconds()
	return float64(l.n-f.n) / dt
}

func rate(b *Bar, now time.Time) string {
	r := perSecond(b, now)
	if r < 0 {
		return ""
	}
	if b.unit == Bytes {
		return size(int64(r)) + "/s"
	}
	return fmt.Sprintf("%.1f/s", r)
}

func eta(b *Bar, now time.Time) string {
	r := perSecond(b, now)
	if r <= 0 || b.total <= 0 || b.done >= b.total {
		return ""
	}
	left := time.Duration(float64(b.total-b.done) / r * float64(time.Second))
	if left > 100*time.Hour {
		return ""
	}
	return "ETA " + duration(left)
}

// duration formats d as m:ss or h:mm:ss.
func duration(d time.Duration) string {
	s := int64(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// size formats n bytes with binary units.
func size(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n)
	for _, u := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		f /= 1024
		// From 1023.95 on, one decimal would show "1024.0".
		if f < 1023.95 || u == "PiB" {
			return fmt.Sprintf("%.1f %s", f, u)
		}
	}
	return ""
}
