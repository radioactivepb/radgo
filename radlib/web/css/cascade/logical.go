package cascade

import "strings"

// physical maps a logical property (margin-inline-start, inline-size,
// border-start-end-radius) to the physical property it sets for the
// given writing-mode and direction. Other names are returned as they
// are.
func physical(name, wm, dir string) string {
	if !strings.Contains(name, "inline") && !strings.Contains(name, "block") && !strings.Contains(name, "start") && !strings.Contains(name, "end") {
		return name
	}
	vertical := wm != "" && wm != "horizontal-tb"
	// Sizes.
	switch name {
	case "inline-size", "block-size", "min-inline-size", "min-block-size", "max-inline-size", "max-block-size":
		prefix, axis := "", name
		if i := strings.IndexByte(name, '-'); strings.HasPrefix(name, "min-") || strings.HasPrefix(name, "max-") {
			prefix, axis = name[:i+1], name[i+1:]
		}
		return prefix + sizeName(axis == "inline-size", vertical, "width", "height")
	case "contain-intrinsic-inline-size", "contain-intrinsic-block-size":
		return "contain-intrinsic-" + sizeName(strings.Contains(name, "inline"), vertical, "width", "height")
	case "overflow-inline", "overflow-block":
		return "overflow-" + sizeName(name == "overflow-inline", vertical, "x", "y")
	}
	// Corners: border-{start,end}-{start,end}-radius.
	if strings.HasPrefix(name, "border-") && strings.HasSuffix(name, "-radius") {
		mid := strings.TrimSuffix(strings.TrimPrefix(name, "border-"), "-radius")
		parts := strings.Split(mid, "-")
		if len(parts) == 2 && isStartEnd(parts[0]) && isStartEnd(parts[1]) {
			b := side("block-"+parts[0], wm, dir)
			i := side("inline-"+parts[1], wm, dir)
			v, h := b, i
			if b == "left" || b == "right" {
				v, h = i, b
			}
			return "border-" + v + "-" + h + "-radius"
		}
		return name
	}
	// Sides: <prefix>-{inline,block}-{start,end}[-<suffix>].
	for _, ax := range [...]string{"-inline-", "-block-"} {
		i := strings.Index(name, ax)
		if i < 0 {
			continue
		}
		prefix := name[:i]
		rest := name[i+len(ax):]
		edge, suffix, _ := strings.Cut(rest, "-")
		if !isStartEnd(edge) || !logicalPrefixes[prefix] {
			return name
		}
		if (suffix != "") != (prefix == "border") {
			return name
		}
		phys := side(ax[1:]+edge, wm, dir)
		out := prefix + "-" + phys
		if prefix == "inset" {
			out = phys
		}
		if suffix != "" {
			out += "-" + suffix
		}
		return out
	}
	return name
}

// logicalPrefixes are the properties with logical side longhands.
var logicalPrefixes = map[string]bool{
	"margin": true, "padding": true, "inset": true, "border": true,
	"scroll-margin": true, "scroll-padding": true,
}

func isStartEnd(s string) bool { return s == "start" || s == "end" }

// sizeName picks the physical name of an inline or block dimension.
func sizeName(inline, vertical bool, horizontal, verticalName string) string {
	if inline != vertical {
		return horizontal
	}
	return verticalName
}

// side maps "inline-start", "block-end" and so on to top, right,
// bottom or left.
func side(logical, wm, dir string) string {
	rtl := dir == "rtl"
	switch logical {
	case "block-start", "block-end":
		start := logical == "block-start"
		switch wm {
		case "vertical-rl", "sideways-rl":
			return pick(start, "right", "left")
		case "vertical-lr", "sideways-lr":
			return pick(start, "left", "right")
		}
		return pick(start, "top", "bottom")
	}
	start := logical == "inline-start"
	if rtl {
		start = !start
	}
	switch wm {
	case "vertical-rl", "sideways-rl", "vertical-lr":
		return pick(start, "top", "bottom")
	case "sideways-lr":
		return pick(start, "bottom", "top")
	}
	return pick(start, "left", "right")
}

func pick(first bool, a, b string) string {
	if first {
		return a
	}
	return b
}
