package shape

// Normalization modes (HarfBuzz's hb_ot_shape_normalization_mode_t).
const (
	normNone = iota
	normDecomposed
	normComposedDiacritics
	normComposedDiacriticsNoShortCircuit
	normAuto
)

// Mark zeroing (hb_ot_shape_zero_width_marks_type_t).
const (
	zeroMarksNone = iota
	zeroMarksByGDEFEarly
	zeroMarksByGDEFLate
)

// shaper is a script-specific shaper (hb_ot_shaper_t).
type shaper struct {
	name              string
	collectFeatures   func(*planner)
	overrideFeatures  func(*planner)
	dataCreate        func(*plan) any
	preprocessText    func(*plan, *buffer, *Font)
	postprocessGlyphs func(*plan, *buffer, *Font)
	decompose         func(c *normCtx, ab rune) (a, b rune, ok bool)
	compose           func(c *normCtx, a, b rune) (rune, bool)
	setupMasks        func(*plan, *buffer, *Font)
	reorderMarks      func(p *plan, b *buffer, start, end int)
	gposTag           uint32
	normPref          int
	zeroWidthMarks    int
	fallbackPosition  bool
}

// segmentProps identify what a plan was made for.
type segmentProps struct {
	dir      Direction
	script   string // ISO 15924
	language string // BCP 47, lower case
}

type planner struct {
	font   *Font
	props  segmentProps
	mb     mapBuilder
	shaper *shaper

	scriptZeroMarks        bool
	scriptFallbackPosition bool
}

// plan is a compiled shaping plan (hb_ot_shape_plan_t).
type plan struct {
	props  segmentProps
	shaper *shaper
	m      otMap
	data   any

	fracMask, numrMask, dnomMask uint32
	rtlmMask                     uint32
	kernMask                     uint32
	userGlobalMask               uint32

	hasFrac                          bool
	hasVert                          bool
	requestedKerning                 bool
	hasGPOSMark                      bool
	zeroMarks                        bool
	fallbackGlyphClasses             bool
	fallbackMarkPositioning          bool
	adjustMarkPositioningWhenZeroing bool
	applyGPOS                        bool
	applyKern                        bool
	applyFallbackKern                bool
	kernMachine, kernCross           bool

	morxFlags []uint32 // per chain of the font's morx table

	// visits is the most lookup numbers read from one table's features
	// to make the plan, and cost what Options.WorkLeft pays for it each time
	// if it was cut short.
	visits, cost int
}

func newPlanner(f *Font, props segmentProps) *planner {
	pl := &planner{font: f, props: props}
	scriptTags, langTags := otTagsFromScriptAndLanguage(props.script, props.language)
	pl.mb.font = f
	for t := 0; t < 2; t++ {
		tb := pl.mb.table(t)
		pl.mb.scriptIndex[t], pl.mb.chosenScript[t], pl.mb.foundScript[t] = tb.selectScript(scriptTags)
		pl.mb.langIndex[t] = defaultLangSys
		if pl.mb.scriptIndex[t] != noScriptIndex {
			pl.mb.langIndex[t] = tb.selectLanguage(pl.mb.scriptIndex[t], langTags)
		}
	}
	pl.shaper = categorize(props.script, props.dir, pl.mb.chosenScript[0])
	pl.scriptZeroMarks = pl.shaper.zeroWidthMarks != zeroMarksNone
	pl.scriptFallbackPosition = pl.shaper.fallbackPosition
	if f.morx != nil && pl.shaper != shaperDefault {
		// The font's state machines do the script's work.
		pl.shaper = shaperDumber
	}
	return pl
}

func featureValue(f Feature) uint32 {
	if f.Value <= mapMaxValue {
		return f.Value
	}
	return 0
}

func (pl *planner) collectFeatures(user []Feature) {
	mb := &pl.mb
	mb.enable("rvrn")
	mb.addGSUBPause(nil)
	switch pl.props.dir {
	case LTR:
		mb.enable("ltra")
		mb.enable("ltrm")
	case RTL:
		mb.enable("rtla")
		mb.add("rtlm")
	}
	mb.add("frac")
	mb.add("numr")
	mb.add("dnom")
	mb.enableFeature(tagOf("rand"), fRandom, mapMaxValue)
	mb.enable("Harf")
	mb.enable("HARF")
	if pl.shaper.collectFeatures != nil {
		pl.shaper.collectFeatures(pl)
	}
	mb.enable("Buzz")
	mb.enable("BUZZ")
	for _, t := range []string{"abvm", "blwm", "ccmp", "locl"} {
		mb.addFlags(t, fGlobal)
	}
	mb.addFlags("mark", fGlobalManualJoiners)
	mb.addFlags("mkmk", fGlobalManualJoiners)
	mb.addFlags("rlig", fGlobal)
	if pl.props.dir.IsHorizontal() {
		for _, t := range []string{"calt", "clig", "curs", "dist"} {
			mb.addFlags(t, fGlobal)
		}
		mb.addFlags("kern", fGlobalHasFallback)
		mb.addFlags("liga", fGlobal)
		mb.addFlags("rclt", fGlobal)
	} else {
		mb.addFeature(tagOf("vkrn"), fGlobalHasFallback, 0)
		mb.enableFeature(tagOf("vert"), fGlobalSearch, 1)
	}
	for _, f := range user {
		flags := fNone
		if f.global() {
			flags = fGlobal
		}
		mb.addFeature(tagOf(f.Tag), flags, featureValue(f))
	}
	if pl.shaper.overrideFeatures != nil {
		pl.shaper.overrideFeatures(pl)
	}
}

func (pl *planner) compile(user []Feature) *plan {
	f := pl.font
	p := &plan{props: pl.props, shaper: pl.shaper}
	pl.mb.compile(&p.m)
	for _, uf := range user {
		if uf.global() {
			m, _, _ := p.m.getMask(tagOf(uf.Tag))
			p.userGlobalMask |= m
		}
	}
	p.fracMask = p.m.get1Mask(tagOf("frac"))
	p.numrMask = p.m.get1Mask(tagOf("numr"))
	p.dnomMask = p.m.get1Mask(tagOf("dnom"))
	hasFrac := p.fracMask != 0 || (p.numrMask != 0 && p.dnomMask != 0)
	p.fracMask &^= p.userGlobalMask
	p.numrMask &^= p.userGlobalMask
	p.dnomMask &^= p.userGlobalMask
	p.hasFrac = hasFrac && (p.fracMask|p.numrMask|p.dnomMask) != 0

	p.rtlmMask = p.m.get1Mask(tagOf("rtlm"))
	vert := tagOf("vert")
	if pl.props.dir.IsVertical() {
		_, inGSUB := f.gsub.findFeature(vert)
		_, inGPOS := f.gpos.findFeature(vert)
		p.hasVert = p.m.get1Mask(vert) != 0 || inGSUB || inGPOS
	}
	kernTag := tagOf("kern")
	if !pl.props.dir.IsHorizontal() {
		kernTag = tagOf("vkrn")
	}
	p.kernMask, _, _ = p.m.getMask(kernTag)
	p.requestedKerning = p.kernMask != 0

	hasGPOSKern := p.m.featureIndex(1, kernTag) != noFeatureIndex
	if !hasGPOSKern && f.gpos != nil {
		if ri := f.gpos.requiredFeature(pl.mb.scriptIndex[1], pl.mb.langIndex[1]); ri != noFeatureIndex {
			hasGPOSKern = f.gpos.featureTag(ri) == kernTag
		}
	}
	disableGPOS := p.shaper.gposTag != 0 && p.shaper.gposTag != p.m.chosenScript[1]

	p.fallbackGlyphClasses = !f.gdef.hasClasses

	hasGPOS := !disableGPOS && f.gpos != nil
	p.applyGPOS = hasGPOS
	needsKerning := !hasGPOSKern || !p.applyGPOS
	hasKern, machine, cross := kernInfo(f.kern)
	p.kernMachine, p.kernCross = machine, cross
	if needsKerning && hasKern {
		p.applyKern = pl.scriptFallbackPosition
	}
	p.applyFallbackKern = false // the OpenType font functions provide no pair kerning
	p.zeroMarks = pl.scriptZeroMarks && (!p.applyKern || !machine)
	p.hasGPOSMark = p.applyGPOS && pl.mb.hasFeature(tagOf("mark"))
	p.adjustMarkPositioningWhenZeroing = !p.applyGPOS && (!p.applyKern || !cross)
	p.fallbackMarkPositioning = p.adjustMarkPositioningWhenZeroing && pl.scriptFallbackPosition

	if f.morx != nil {
		p.adjustMarkPositioningWhenZeroing = false
		p.morxFlags = f.morx.compileFlags(user)
	}
	if p.shaper.dataCreate != nil {
		p.data = p.shaper.dataCreate(p)
	}
	return p
}

// The bounds on a Font's cached plans: their number, and the lookups and
// features they hold together (a few MB).
const (
	maxPlans    = 256
	maxPlanSize = 1 << 17
)

// planFreeLookups is how many lookup numbers per table a plan may read
// without a charge to Options.WorkLeft: more than real fonts have.
const planFreeLookups = 1024

// size is what a cached plan keeps, in lookups or about as much.
func (p *plan) size(key string) int {
	return len(p.m.lookups[0]) + len(p.m.lookups[1]) + len(p.m.features) + len(p.morxFlags) + len(key)/32 + 1
}

// planID is what a cached plan is filed under. limit is 0 for a full
// plan, which serves every caller whose limit covers what it read, and
// for a plan cut short it is the limit that it was made with: only that
// very limit makes the same plan.
type planID struct {
	key   string
	limit int
}

// planFor returns the plan for props and user features. A new plan costs
// what the font's features list, and cost is what to take from
// Options.WorkLeft for it: spare is what is left of that. A plan that spare
// cuts short is cached too, and costs the same each time, so that what a
// call gets and pays does not hang on whether such a plan was cached.
func (f *Font) planFor(props segmentProps, user []Feature, spare int) (p *plan, cost int) {
	key := planKey(props, user)
	limit := planFreeLookups + min(spare, maxPlanLookups-planFreeLookups)
	f.mu.Lock()
	if p = f.plans[planID{key, 0}]; p == nil || p.visits > limit {
		p = f.plans[planID{key, limit}]
	}
	f.mu.Unlock()
	if p != nil {
		return p, p.cost
	}
	pl := newPlanner(f, props)
	pl.mb.visitLimit = limit
	pl.collectFeatures(user)
	p = pl.compile(user)
	for _, n := range pl.mb.visits {
		cost += max(0, n-planFreeLookups)
		p.visits = max(p.visits, n)
	}
	id := planID{key, 0}
	if pl.mb.cut && limit < maxPlanLookups {
		id.limit, p.cost = limit, cost
	}
	size := p.size(key)
	f.mu.Lock()
	if f.plans[id] == nil {
		if len(f.plans) >= maxPlans || f.planSize+size > maxPlanSize {
			clear(f.plans)
			f.planSize = 0
		}
		f.plans[id] = p
		f.planSize += size
	}
	f.mu.Unlock()
	return p, cost
}

func planKey(props segmentProps, user []Feature) string {
	b := make([]byte, 0, 32+len(user)*16)
	b = append(b, byte(props.dir))
	b = append(b, props.script...)
	b = append(b, 0)
	b = append(b, props.language...)
	for _, f := range user {
		b = append(b, 0)
		b = append(b, f.Tag...)
		b = append(b, byte(featureValue(f)))
		if f.global() {
			b = append(b, 'g')
		}
	}
	return string(b)
}

func categorize(script string, dir Direction, gsubScript uint32) *shaper {
	switch script {
	case "Arab", "Syrc":
		if (gsubScript != tagDFLT || script == "Arab") && dir.IsHorizontal() {
			return shaperArabic
		}
		return shaperDefault
	case "Thai", "Laoo":
		return shaperThai
	case "Hang":
		return shaperHangul
	case "Hebr":
		return shaperHebrew
	case "Beng", "Deva", "Gujr", "Guru", "Knda", "Mlym", "Orya", "Taml", "Telu":
		switch {
		case gsubScript == tagDFLT || gsubScript == tagLatn:
			return shaperDefault
		case gsubScript&0xFF == '3':
			return shaperUSE
		}
		return shaperIndic
	case "Khmr":
		return shaperKhmer
	case "Qaag":
		return shaperMyanmarZawgyi
	case "Mymr":
		if gsubScript == tagDFLT || gsubScript == tagLatn || gsubScript == tagOf("mymr") {
			return shaperDefault
		}
		return shaperMyanmar
	case "Tibt", "Mong", "Sinh", "Buhd", "Hano", "Tglg", "Tagb", "Limb", "Tale",
		"Bugi", "Khar", "Sylo", "Tfng", "Bali", "Nkoo", "Phag", "Cham", "Kali",
		"Lepc", "Rjng", "Saur", "Sund", "Egyp", "Java", "Kthi", "Mtei", "Lana",
		"Tavt", "Batk", "Brah", "Mand", "Cakm", "Plrd", "Shrd", "Takr", "Dupl",
		"Gran", "Khoj", "Sind", "Mahj", "Mani", "Modi", "Hmng", "Phlp", "Sidd",
		"Tirh", "Ahom", "Mult", "Adlm", "Bhks", "Marc", "Newa", "Gonm", "Soyo",
		"Zanb", "Dogr", "Gong", "Rohg", "Maka", "Medf", "Sogo", "Sogd", "Elym",
		"Nand", "Hmnp", "Wcho", "Chrs", "Diak", "Kits", "Yezi", "Cpmn", "Ougr",
		"Tnsa", "Toto", "Vith", "Kawi", "Nagm", "Gara", "Gukh", "Krai", "Onao",
		"Sunu", "Todr", "Tutg", "Berf", "Sidt", "Tayo", "Tols", "Jurc", "Pcun",
		"Seal":
		if gsubScript == tagDFLT || gsubScript == tagLatn {
			return shaperDefault
		}
		return shaperUSE
	}
	return shaperDefault
}

var shaperDefault = &shaper{
	name:             "default",
	normPref:         normAuto,
	zeroWidthMarks:   zeroMarksByGDEFLate,
	fallbackPosition: true,
}

// shaperDumber leaves everything to the font (morx).
var shaperDumber = &shaper{
	name:           "dumber",
	normPref:       normNone,
	zeroWidthMarks: zeroMarksNone,
}
