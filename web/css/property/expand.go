package property

import (
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/css"
)

// An Expander splits a shorthand value into values for its longhands,
// in [Property.Longhands] order. A nil entry means the longhand is reset
// to its initial value. It reports false if it cannot expand the value.
type Expander func(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool)

// SetExpander installs a custom expander for a shorthand in r,
// replacing the built-in one. It panics on [Standard].
func (r *Registry) SetExpander(name string, fn Expander) {
	if r == standard {
		panic("property: SetExpander on the Standard registry; use NewRegistry")
	}
	r.mu.Lock()
	if r.expanders == nil {
		r.expanders = map[string]Expander{}
	}
	r.expanders[strings.ToLower(name)] = fn
	r.mu.Unlock()
}

func (r *Registry) expander(name string) Expander {
	for ; r != nil; r = r.parent {
		r.mu.RLock()
		fn := r.expanders[name]
		r.mu.RUnlock()
		if fn != nil {
			return fn
		}
	}
	return builtinExpanders[name]
}

// Expand returns the values a shorthand declaration gives its
// longhands, in [Property.Longhands] order. Longhands the value leaves
// out get the keyword initial, or the value the shorthand defines for
// them (flex: 1 sets flex-basis to 0%). A CSS-wide keyword applies to
// every longhand. Values containing var() must be substituted first.
// Expand reports false for invalid values and for shorthands it cannot
// split.
func (r *Registry) Expand(name string, vs []css.Value) ([][]css.Value, bool) {
	p := r.Lookup(name)
	if p == nil || !p.IsShorthand() {
		return nil, false
	}
	if kw, ok := IsWideKeyword(vs); ok {
		out := make([][]css.Value, len(p.Longhands))
		for i := range out {
			out[i] = keyword(kw)
		}
		return out, true
	}
	if HasVar(vs) || !r.Valid(name, vs) {
		return nil, false
	}
	var out [][]css.Value
	var ok bool
	if fn := r.expander(p.Name); fn != nil {
		out, ok = fn(r, p, vs)
	} else {
		out, ok = expandGeneric(r, p, vs)
	}
	if !ok {
		return nil, false
	}
	for i := range out {
		if out[i] == nil {
			out[i] = keyword("initial")
		}
	}
	return out, true
}

func keyword(s string) []css.Value {
	return []css.Value{{Token: css.Token{Type: css.Ident, Value: s}}}
}

// join turns whitespace-free tokens back into a value, with a space
// between tokens and after commas.
func join(ts []css.Value) []css.Value {
	out := make([]css.Value, 0, 2*len(ts))
	for i, t := range ts {
		if i > 0 && t.Type != css.Comma {
			out = append(out, css.Value{Token: css.Token{Type: css.Whitespace, Value: " "}})
		}
		out = append(out, t)
	}
	return out
}

// top returns the captures that are not nested in another capture.
func top(caps []Capture) []Capture {
	var out []Capture
	for _, c := range caps {
		if c.Depth == 0 {
			out = append(out, c)
		}
	}
	return out
}

func index(names []string, s string) int {
	for i, n := range names {
		if n == s {
			return i
		}
	}
	return -1
}

// expandGeneric handles the shorthands whose grammar names its parts:
// repeated values spread over sides (margin: 1px 2px), pairs that copy
// the first value (gap: 1em), and named or typed parts in any order
// (border: 1px solid red).
func expandGeneric(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	caps, ts, ok := r.Captures(p.Syntax(), vs)
	if !ok {
		return nil, false
	}
	out := make([][]css.Value, len(p.Longhands))
	// Positional: one part repeated, as in margin, overflow or
	// scroll-padding. Each part is one token in all such shorthands.
	if rep := repeatRoot(p.Syntax().root); rep != nil && (len(p.Longhands) == 2 || len(p.Longhands) == 4) && len(ts) <= len(p.Longhands) {
		if r.Match(&Syntax{root: rep}, ts) {
			parts := make([][]css.Value, len(ts))
			for i := range ts {
				parts[i] = ts[i : i+1]
			}
			return spread(parts, len(p.Longhands))
		}
	}
	tc := top(caps)
	if len(tc) == 0 {
		return nil, false
	}
	for _, c := range tc {
		val := join(ts[c.Start:c.End])
		// A reference to another shorthand (border-inline is
		// <'border-block-start'>): expand it and give each part to the
		// longhands with the same suffix.
		if q := r.Lookup(c.Name); c.Property && q != nil && q.IsShorthand() && index(p.Longhands, c.Name) < 0 {
			sub, ok := r.Expand(q.Name, val)
			if !ok {
				return nil, false
			}
			for k, ql := range q.Longhands {
				suffix := strings.TrimPrefix(ql, q.Name)
				for i, l := range p.Longhands {
					if out[i] == nil && strings.HasSuffix(l, suffix) {
						out[i] = sub[k]
					}
				}
			}
			continue
		}
		if i := index(p.Longhands, c.Name); i >= 0 && c.Property {
			out[i] = val
			continue
		}
		// A type: give it to the longhands defined as exactly that type
		// (border's <line-width> goes to all four border-*-width).
		found := false
		for i, l := range p.Longhands {
			lp := r.Lookup(l)
			if out[i] == nil && lp != nil && lp.def == "<"+c.Name+">" {
				out[i] = val
				found = true
			}
		}
		if !found {
			// Or to the first unset longhand that accepts it.
			for i, l := range p.Longhands {
				if out[i] == nil && r.Valid(l, val) {
					out[i] = val
					found = true
					break
				}
			}
		}
		if !found {
			return nil, false
		}
	}
	// Two-value shorthands copy the first value to the second when it
	// fits (gap: 1em, place-items: center). place-content with a
	// baseline alignment sets justify-content to start.
	if len(p.Longhands) == 2 && out[0] != nil && out[1] == nil && len(tc) == 1 {
		switch {
		case p.Name == "place-content" && strings.Contains(strings.ToLower(css.Serialize(out[0])), "baseline"):
			out[1] = keyword("start")
		case r.Valid(p.Longhands[1], out[0]):
			out[1] = out[0]
		}
	}
	return out, true
}

// repeatRoot returns the repetition a box-like shorthand's grammar is
// made of (<'margin-top'>{1,4}, [ auto | <length> ]{1,4}), looking
// through brackets and into the first of several alternatives.
func repeatRoot(n *node) *node {
	for {
		switch {
		case n.kind == seqNode && len(n.kids) == 1 && !n.required:
			n = n.kids[0]
		case n.kind == oneNode:
			n = n.kids[0]
		case n.kind == multNode && !n.hash && n.hi > 1:
			return n
		default:
			return nil
		}
	}
}

// spread applies the 1-to-4 (or 1-to-2) value rule for sides.
func spread(parts [][]css.Value, n int) ([][]css.Value, bool) {
	out := make([][]css.Value, n)
	switch n {
	case 2:
		if len(parts) > 2 {
			return nil, false
		}
		out[0] = parts[0]
		out[1] = parts[len(parts)-1]
	case 4:
		switch len(parts) {
		case 1:
			out[0], out[1], out[2], out[3] = parts[0], parts[0], parts[0], parts[0]
		case 2:
			out[0], out[1], out[2], out[3] = parts[0], parts[1], parts[0], parts[1]
		case 3:
			out[0], out[1], out[2], out[3] = parts[0], parts[1], parts[2], parts[1]
		case 4:
			copy(out, parts)
		default:
			return nil, false
		}
	default:
		if len(parts) != n {
			return nil, false
		}
		copy(out, parts)
	}
	return out, true
}

// expandSame gives every longhand the shorthand's value (marker sets
// marker-start, marker-mid and marker-end alike).
func expandSame(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	out := make([][]css.Value, len(p.Longhands))
	for i := range out {
		out[i] = css.TrimWhitespace(vs)
	}
	return out, true
}

var builtinExpanders map[string]Expander

func init() {
	builtinExpanders = map[string]Expander{
		"flex":          expandFlex,
		"marker":        expandSame,
		"font":          expandFont,
		"border-radius": expandBorderRadius,
		"grid-area":     expandGridLines,
		"grid-row":      expandGridLines,
		"grid-column":   expandGridLines,
		"white-space":   expandWhiteSpace,
		"background":    expandLayers,
		"mask":          expandLayers,
		"transition":    expandLayers,
		"animation":     expandLayers,
		// Positions split into -x and -y longhands, per layer.
		"background-position":   expandPositions,
		"mask-position":         expandPositions,
		"-webkit-mask-position": expandPositions,
		"animation-range":       expandAnimationRange,
		"list-style":            expandListStyle,
		"font-variant":          expandFontVariant,
		"grid-template":         expandGridTemplate,
		"grid":                  expandGrid,
		"font-synthesis":        expandFontSynthesis,
		"column-rule":           expandRule,
		"page-break-before":     expandPageBreak,
		"page-break-after":      expandPageBreak,
		"page-break-inside":     expandPageBreak,
	}
}

// expandListStyle gives "none" to whichever of list-style-image and
// list-style-type the value does not otherwise set.
func expandListStyle(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	nones := 0
	var rest []css.Value
	for _, t := range ts {
		if t.IsIdent("none") {
			nones++
		} else {
			rest = append(rest, t)
		}
	}
	if nones == 0 {
		return expandGeneric(r, p, vs)
	}
	out := make([][]css.Value, len(p.Longhands))
	if len(rest) > 0 {
		var ok bool
		if out, ok = expandGeneric(r, p, join(rest)); !ok {
			return nil, false
		}
	}
	for i, l := range p.Longhands {
		if (l == "list-style-image" || l == "list-style-type") && out[i] == nil {
			out[i] = keyword("none")
		}
	}
	return out, true
}

// expandFontSynthesis turns the listed features on (auto) and the rest
// off (none).
func expandFontSynthesis(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	on := map[string]bool{}
	for _, t := range nonWS(vs) {
		on[strings.ToLower(t.Value)] = true
	}
	out := make([][]css.Value, len(p.Longhands))
	for i, l := range p.Longhands {
		feature := strings.TrimPrefix(l, "font-synthesis-")
		if on[feature] {
			out[i] = keyword("auto")
		} else {
			out[i] = keyword("none")
		}
	}
	return out, true
}

// expandRule handles column-rule (and similar width/style/color
// shorthands) with the plain <line-width> || <line-style> || <color>
// grammar; the gap-decoration lists of newer drafts are not split.
func expandRule(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	caps, ts, ok := r.Captures(MustParseSyntax("<line-width> || <line-style> || <color>"), vs)
	if !ok {
		return nil, false
	}
	out := make([][]css.Value, len(p.Longhands))
	for _, c := range top(caps) {
		suffix := map[string]string{"line-width": "-width", "line-style": "-style", "color": "-color"}[c.Name]
		for i, l := range p.Longhands {
			if strings.HasSuffix(l, suffix) {
				out[i] = join(ts[c.Start:c.End])
			}
		}
	}
	return out, true
}

// expandPageBreak maps the legacy page-break-* values onto break-*.
func expandPageBreak(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	if len(ts) != 1 || ts[0].Type != css.Ident || len(p.Longhands) != 1 {
		return nil, false
	}
	if strings.EqualFold(ts[0].Value, "always") {
		return [][]css.Value{keyword("page")}, true
	}
	return [][]css.Value{ts}, true
}

// expandPositions splits a list of <position> into the -x and -y
// longhands.
func expandPositions(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	if len(p.Longhands) != 2 {
		return nil, false
	}
	var xs, ys []css.Value
	for i, layer := range css.SplitCommas(nonWS(vs)) {
		x, y := SplitPosition(nonWS(layer))
		if i > 0 {
			sep := []css.Value{{Token: css.Token{Type: css.Comma, Value: ","}}, {Token: css.Token{Type: css.Whitespace, Value: " "}}}
			xs, ys = append(xs, sep...), append(ys, sep...)
		}
		xs, ys = append(xs, join(x)...), append(ys, join(y)...)
	}
	return [][]css.Value{xs, ys}, true
}

// expandAnimationRange expands "start end?" per layer: a lone named
// range (cover 20%) also ends that range; a lone length leaves the end
// normal.
func expandAnimationRange(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	var starts, ends []css.Value
	for i, layer := range css.SplitCommas(nonWS(vs)) {
		ts := nonWS(layer)
		// The end starts at the second range name or the second
		// length-like value.
		split := len(ts)
		for j := 1; j < len(ts); j++ {
			if ts[j].Type == css.Ident || ts[j-1].Type != css.Ident || ts[j-1].IsIdent("normal") {
				split = j
				break
			}
		}
		start, end := ts[:split], ts[split:]
		if len(end) == 0 {
			if start[0].Type == css.Ident && !strings.EqualFold(start[0].Value, "normal") {
				end = start[:1]
			} else {
				end = keyword("normal")
			}
		}
		if i > 0 {
			sep := []css.Value{{Token: css.Token{Type: css.Comma, Value: ","}}, {Token: css.Token{Type: css.Whitespace, Value: " "}}}
			starts, ends = append(starts, sep...), append(ends, sep...)
		}
		starts, ends = append(starts, join(start)...), append(ends, join(end)...)
	}
	return [][]css.Value{starts, ends}, true
}

func expandFlex(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	num := func(s string) []css.Value {
		return []css.Value{{Token: css.Token{Type: css.Number, Value: s, Num: float64(s[0] - '0'), Integer: true, Repr: s}}}
	}
	if len(ts) == 1 && ts[0].Type == css.Ident {
		switch strings.ToLower(ts[0].Value) {
		case "none":
			return [][]css.Value{num("0"), num("0"), keyword("auto")}, true
		case "auto":
			return [][]css.Value{num("1"), num("1"), keyword("auto")}, true
		}
	}
	caps, ts, _ := r.Captures(p.Syntax(), vs)
	out := make([][]css.Value, 3)
	for _, c := range top(caps) {
		if i := index(p.Longhands, c.Name); i >= 0 {
			out[i] = join(ts[c.Start:c.End])
		}
	}
	if out[0] == nil {
		out[0] = num("1")
	}
	if out[1] == nil {
		out[1] = num("1")
	}
	if out[2] == nil {
		out[2] = []css.Value{{Token: css.Token{Type: css.Percentage, Num: 0, Value: "0", Repr: "0", Integer: true}}}
	}
	return out, true
}

func expandFont(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	caps, ts, ok := r.Captures(p.Syntax(), vs)
	if !ok {
		return nil, false
	}
	out := make([][]css.Value, len(p.Longhands))
	set := func(name string, val []css.Value) {
		if i := index(p.Longhands, name); i >= 0 {
			out[i] = val
		}
	}
	for _, c := range top(caps) {
		val := join(ts[c.Start:c.End])
		switch c.Name {
		case "font-variant-css2":
			set("font-variant-caps", val)
		case "font-width-css3":
			set("font-width", val) // font-stretch is its legacy alias
		case "system-font-family-name":
			// System fonts set every longhand from the platform; leave
			// that to the caller's computed-value step.
			return nil, false
		default:
			set(c.Name, val)
		}
	}
	return out, true
}

func expandBorderRadius(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	slash := -1
	for i, t := range ts {
		if t.IsDelim('/') {
			slash = i
		}
	}
	single := func(xs []css.Value) [][]css.Value {
		parts := make([][]css.Value, len(xs))
		for i := range xs {
			parts[i] = xs[i : i+1]
		}
		return parts
	}
	h, v := ts, []css.Value(nil)
	if slash >= 0 {
		h, v = ts[:slash], ts[slash+1:]
	}
	hs, ok := spread(single(h), 4)
	if !ok {
		return nil, false
	}
	out := make([][]css.Value, 4)
	if v == nil {
		copy(out, hs)
		return out, true
	}
	vv, ok := spread(single(v), 4)
	if !ok {
		return nil, false
	}
	for i := range out {
		if css.Serialize(hs[i]) == css.Serialize(vv[i]) {
			out[i] = hs[i]
		} else {
			out[i] = join([]css.Value{hs[i][0], vv[i][0]})
		}
	}
	return out, true
}

// expandGridLines handles grid-row, grid-column and grid-area: parts
// split by "/", and an omitted end copies a <custom-ident> start.
func expandGridLines(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	var parts [][]css.Value
	start := 0
	for i := 0; i <= len(ts); i++ {
		if i == len(ts) || ts[i].IsDelim('/') {
			parts = append(parts, join(ts[start:i]))
			start = i + 1
		}
	}
	isIdent := func(v []css.Value) bool {
		return len(v) == 1 && v[0].Type == css.Ident && !strings.EqualFold(v[0].Value, "auto")
	}
	fill := func(from []css.Value) []css.Value {
		if isIdent(from) {
			return from
		}
		return keyword("auto")
	}
	out := make([][]css.Value, len(p.Longhands))
	copy(out, parts)
	if len(p.Longhands) == 2 {
		if out[1] == nil {
			out[1] = fill(out[0])
		}
		return out, true
	}
	// grid-area: row-start / column-start / row-end / column-end.
	if out[1] == nil {
		out[1] = fill(out[0])
	}
	if out[2] == nil {
		out[2] = fill(out[0])
	}
	if out[3] == nil {
		out[3] = fill(out[1])
	}
	return out, true
}

func expandWhiteSpace(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	if len(ts) == 1 && ts[0].Type == css.Ident {
		pairs := map[string][2]string{
			"normal":   {"collapse", "wrap"},
			"pre":      {"preserve", "nowrap"},
			"nowrap":   {"collapse", "nowrap"},
			"pre-wrap": {"preserve", "wrap"},
			"pre-line": {"preserve-breaks", "wrap"},
		}
		if pr, ok := pairs[strings.ToLower(ts[0].Value)]; ok {
			out := make([][]css.Value, len(p.Longhands))
			for i, l := range p.Longhands {
				switch l {
				case "white-space-collapse":
					out[i] = keyword(pr[0])
				case "text-wrap-mode":
					out[i] = keyword(pr[1])
				}
			}
			return out, true
		}
	}
	return expandGeneric(r, p, vs)
}

// layerMap says, for a layered shorthand, which longhand each captured
// type or property feeds. Names listed twice take their occurrences in
// order (the first <time> of a transition is its duration, the second
// its delay).
var layerMap = map[string]struct {
	layer, final string
	parts        map[string][]string
}{
	"background": {"bg-layer", "final-bg-layer", map[string][]string{
		"bg-image":         {"background-image"},
		"bg-position":      {"background-position"},
		"bg-size":          {"background-size"},
		"repeat-style":     {"background-repeat"},
		"attachment":       {"background-attachment"},
		"visual-box":       {"background-origin", "background-clip"},
		"bg-clip":          {"background-clip"},
		"background-color": {"background-color"},
	}},
	"mask": {"mask-layer", "", map[string][]string{
		"mask-reference":       {"mask-image"},
		"position":             {"mask-position"},
		"bg-size":              {"mask-size"},
		"repeat-style":         {"mask-repeat"},
		"geometry-box":         {"mask-origin", "mask-clip"},
		"compositing-operator": {"mask-composite"},
		"masking-mode":         {"mask-mode"},
	}},
	"transition": {"single-transition", "", map[string][]string{
		"single-transition-property": {"transition-property"},
		"time":                       {"transition-duration", "transition-delay"},
		"easing-function":            {"transition-timing-function"},
		"transition-behavior-value":  {"transition-behavior"},
	}},
	"animation": {"single-animation", "", map[string][]string{
		"time":                             {"animation-duration", "animation-delay"},
		"easing-function":                  {"animation-timing-function"},
		"single-animation-iteration-count": {"animation-iteration-count"},
		"single-animation-direction":       {"animation-direction"},
		"single-animation-fill-mode":       {"animation-fill-mode"},
		"single-animation-play-state":      {"animation-play-state"},
		"keyframes-name":                   {"animation-name"},
		"single-animation-timeline":        {"animation-timeline"},
		"animation-delay-start":            {"animation-delay"},
	}},
}

// expandLayers handles comma-separated layered shorthands (background,
// mask, transition, animation): each longhand gets one comma-separated
// entry per layer.
func expandLayers(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	lm := layerMap[p.Name]
	ts := nonWS(vs)
	var layers [][]css.Value
	start := 0
	for i := 0; i <= len(ts); i++ {
		if i == len(ts) || ts[i].Type == css.Comma {
			layers = append(layers, ts[start:i])
			start = i + 1
		}
	}
	perLayer := make([]map[string][]css.Value, len(layers))
	for li, layer := range layers {
		def := lm.layer
		if li == len(layers)-1 && lm.final != "" {
			def = lm.final
		}
		got := map[string][]css.Value{}
		perLayer[li] = got
		if len(layer) == 1 && layer[0].Type == css.Ident && strings.EqualFold(layer[0].Value, "none") {
			// "none" is an image, transition property or animation name.
			switch p.Name {
			case "background":
				got["background-image"] = layer
			case "mask":
				got["mask-image"] = layer
			case "transition":
				got["transition-property"] = layer
			case "animation":
				got["animation-name"] = layer
			}
			continue
		}
		caps, lts, ok := r.Captures(MustParseSyntax("<"+def+">"), layer)
		if !ok {
			return nil, false
		}
		used := map[string]int{}
		for _, c := range caps {
			if c.Depth != 1 {
				continue
			}
			targets := lm.parts[c.Name]
			if targets == nil && c.Property && index(p.Longhands, c.Name) >= 0 {
				targets = []string{c.Name}
			}
			if targets == nil {
				continue
			}
			val := join(lts[c.Start:c.End])
			switch c.Name {
			case "visual-box", "geometry-box":
				// One box sets origin and clip; a second sets clip.
				if used[c.Name] == 0 {
					got[targets[0]] = val
					got[targets[1]] = val
				} else {
					got[targets[1]] = val
				}
				used[c.Name]++
				continue
			}
			n := used[c.Name]
			used[c.Name]++
			if n < len(targets) {
				got[targets[n]] = val
			}
		}
		// Bare "none" or a keyword inside: transition-property "none"
		// and animation-name "none" are keywords, not captures; so is
		// mask's no-clip.
		for _, t := range lts {
			if p.Name == "mask" && t.IsIdent("no-clip") {
				got["mask-clip"] = []css.Value{t}
			}
			if t.Type == css.Ident && strings.EqualFold(t.Value, "none") {
				switch p.Name {
				case "transition":
					if got["transition-property"] == nil {
						got["transition-property"] = []css.Value{t}
					}
				case "animation":
					if got["animation-name"] == nil {
						got["animation-name"] = []css.Value{t}
					}
				}
			}
		}
	}
	out := make([][]css.Value, len(p.Longhands))
	for i, l := range p.Longhands {
		if l == "background-color" {
			out[i] = perLayer[len(layers)-1]["background-color"]
			continue
		}
		var vals []css.Value
		set := false
		for li := range layers {
			if v := layerValue(perLayer[li], l); len(v) != 1 || !v[0].IsIdent("initial") {
				set = true
			}
		}
		if !set {
			continue // reset-only or unset in every layer: initial
		}
		for li := range layers {
			v := layerValue(perLayer[li], l)
			if li > 0 {
				vals = append(vals, css.Value{Token: css.Token{Type: css.Comma, Value: ","}},
					css.Value{Token: css.Token{Type: css.Whitespace, Value: " "}})
			}
			vals = append(vals, v...)
		}
		out[i] = vals
	}
	return out, true
}

// layerValue returns a layer's value for a longhand, splitting
// positions into their x and y longhands.
func layerValue(got map[string][]css.Value, longhand string) []css.Value {
	for _, base := range [...]string{"background-position", "mask-position", "-webkit-mask-position"} {
		if strings.HasPrefix(longhand, base+"-") {
			src := got[strings.TrimPrefix(base, "-webkit-")]
			if src == nil {
				return keyword("initial")
			}
			x, y := SplitPosition(nonWS(src))
			if strings.HasSuffix(longhand, "-x") {
				return join(x)
			}
			return join(y)
		}
	}
	if v := got[longhand]; v != nil {
		return v
	}
	return keyword("initial")
}

// SplitPosition splits a <position> (1 to 4 whitespace-free tokens) into
// its horizontal and vertical parts, as the background-position-x and
// -y longhands take them: "top" gives (center, top), "10px bottom 5px"
// gives (10px, bottom 5px).
func SplitPosition(ts []css.Value) (x, y []css.Value) {
	center := keyword("center")
	axis := func(v css.Value) byte {
		if v.Type != css.Ident {
			return 0
		}
		switch strings.ToLower(v.Value) {
		case "left", "right", "x-start", "x-end":
			return 'x'
		case "top", "bottom", "y-start", "y-end":
			return 'y'
		case "center":
			return 'c'
		}
		return 0
	}
	switch len(ts) {
	case 1:
		if axis(ts[0]) == 'y' {
			return center, ts
		}
		return ts, center
	case 2:
		if axis(ts[0]) == 'y' || axis(ts[1]) == 'x' {
			return ts[1:], ts[:1]
		}
		return ts[:1], ts[1:]
	}
	// Three or four values: keywords, each optionally followed by an
	// offset.
	var groups [][]css.Value
	for i := 0; i < len(ts); i++ {
		if axis(ts[i]) != 0 || len(groups) == 0 {
			groups = append(groups, ts[i:i+1])
		} else {
			groups[len(groups)-1] = append(groups[len(groups)-1][:len(groups[len(groups)-1]):len(groups[len(groups)-1])], ts[i])
		}
	}
	if len(groups) != 2 {
		return ts, center
	}
	if axis(groups[0][0]) == 'y' || axis(groups[1][0]) == 'x' {
		return groups[1], groups[0]
	}
	return groups[0], groups[1]
}

// expandFontVariant sorts the keywords and functions of font-variant
// into the font-variant-* longhands that accept them.
func expandFontVariant(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	out := make([][]css.Value, len(p.Longhands))
	if len(ts) == 1 && ts[0].Type == css.Ident {
		switch strings.ToLower(ts[0].Value) {
		case "normal", "none":
			for i, l := range p.Longhands {
				out[i] = keyword("normal")
				if l == "font-variant-ligatures" {
					out[i] = ts
				}
			}
			return out, true
		}
	}
	parts := make([][]css.Value, len(p.Longhands))
	for _, t := range ts {
		placed := false
		for i, l := range p.Longhands {
			if r.Valid(l, []css.Value{t}) && !t.IsIdent("normal") && !t.IsIdent("none") {
				parts[i] = append(parts[i], t)
				placed = true
				break
			}
		}
		if !placed {
			return nil, false
		}
	}
	for i, l := range p.Longhands {
		if parts[i] == nil {
			continue
		}
		v := join(parts[i])
		if !r.Valid(l, v) {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

// gridTemplate expands the grid-template value forms into rows,
// columns and areas.
func gridTemplate(r *Registry, ts []css.Value) (rows, cols, areas []css.Value, ok bool) {
	if len(ts) == 1 && ts[0].IsIdent("none") {
		return keyword("none"), keyword("none"), keyword("none"), true
	}
	slash := -1
	for i, t := range ts {
		if t.IsDelim('/') {
			slash = i
			break
		}
	}
	hasString := false
	for _, t := range ts {
		if t.Type == css.String {
			hasString = true
		}
	}
	if !hasString {
		if slash < 0 {
			return nil, nil, nil, false
		}
		return join(ts[:slash]), join(ts[slash+1:]), keyword("none"), true
	}
	// The ASCII-art form: rows of [names]? "string" size? [names]?,
	// then an optional / column list. Adjacent line-name blocks merge.
	head := ts
	cols = keyword("none")
	if slash >= 0 {
		head, cols = ts[:slash], join(ts[slash+1:])
	}
	var rowParts, strs []css.Value
	var pendingNames []css.Value
	flushNames := func() {
		if len(pendingNames) > 0 { // [] names nothing
			rowParts = append(rowParts, css.Value{Token: css.Token{Type: css.LeftBracket, Value: "["}, Children: join(pendingNames)})
			pendingNames = nil
		}
	}
	for i := 0; i < len(head); i++ {
		t := head[i]
		switch {
		case t.Type == css.LeftBracket:
			pendingNames = append(pendingNames, nonWS(t.Children)...)
		case t.Type == css.String:
			flushNames()
			strs = append(strs, t)
			// The row's size follows its string; auto when absent.
			if i+1 < len(head) && head[i+1].Type != css.String && head[i+1].Type != css.LeftBracket {
				rowParts = append(rowParts, head[i+1])
				i++
			} else {
				rowParts = append(rowParts, keyword("auto")...)
			}
		default:
			return nil, nil, nil, false
		}
	}
	flushNames()
	return join(rowParts), cols, join(strs), true
}

func expandGridTemplate(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	rows, cols, areas, ok := gridTemplate(r, nonWS(vs))
	if !ok {
		return nil, false
	}
	out := make([][]css.Value, len(p.Longhands))
	for i, l := range p.Longhands {
		switch l {
		case "grid-template-rows":
			out[i] = rows
		case "grid-template-columns":
			out[i] = cols
		case "grid-template-areas":
			out[i] = areas
		}
	}
	return out, true
}

// expandGrid handles grid: a grid-template value, or auto-flow on one
// axis with explicit tracks on the other.
func expandGrid(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
	ts := nonWS(vs)
	set := map[string][]css.Value{}
	slash := -1
	for i, t := range ts {
		if t.IsDelim('/') {
			slash = i
			break
		}
	}
	// autoFlow strips a leading "auto-flow && dense?" and reports
	// whether it was there and whether dense was.
	autoFlow := func(part []css.Value) (dense bool, rest []css.Value, ok bool) {
		n := 0
		for n < len(part) && n < 2 && (part[n].IsIdent("auto-flow") || part[n].IsIdent("dense")) {
			if part[n].IsIdent("auto-flow") {
				ok = true
			} else {
				dense = true
			}
			n++
		}
		return dense, part[n:], ok
	}
	if slash >= 0 {
		left, right := ts[:slash], ts[slash+1:]
		if dense, rest, ok := autoFlow(right); ok {
			flow := keyword("column")
			if dense {
				flow = join([]css.Value{flow[0], keyword("dense")[0]})
			}
			set["grid-template-rows"] = join(left)
			set["grid-template-columns"] = keyword("none")
			set["grid-template-areas"] = keyword("none")
			set["grid-auto-flow"] = flow
			if len(rest) > 0 {
				set["grid-auto-columns"] = join(rest)
			}
		} else if dense, rest, ok := autoFlow(left); ok {
			flow := keyword("row")
			if dense {
				flow = keyword("dense") // row is the default
			}
			set["grid-template-columns"] = join(right)
			set["grid-template-rows"] = keyword("none")
			set["grid-template-areas"] = keyword("none")
			set["grid-auto-flow"] = flow
			if len(rest) > 0 {
				set["grid-auto-rows"] = join(rest)
			}
		}
	}
	if len(set) == 0 {
		rows, cols, areas, ok := gridTemplate(r, ts)
		if !ok {
			return nil, false
		}
		set["grid-template-rows"], set["grid-template-columns"], set["grid-template-areas"] = rows, cols, areas
	}
	out := make([][]css.Value, len(p.Longhands))
	for i, l := range p.Longhands {
		out[i] = set[l]
	}
	return out, true
}
