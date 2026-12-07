package xkb

// finish resolves names, assigns automatic key types and computes the
// virtual modifier mapping, the same way libxkbcommon's compiler does.
func (p *parser) finish() error {
	km := p.km
	for len(km.mapping) < len(km.mods) {
		km.mapping = append(km.mapping, 0)
	}
	explicitMap := make([]bool, len(km.mods))
	for i := range km.mapping {
		if km.mapping[i]&(1<<31) != 0 {
			km.mapping[i] &^= 1 << 31
			explicitMap[i] = true
		}
	}
	for i := 0; i < 8; i++ {
		km.mapping[i] = 1 << i
	}

	for _, k := range p.pending {
		code, ok := km.keycodes[k.name]
		if !ok {
			continue // symbols for a key the keycodes section lacks
		}
		k.code = code
		if old, dup := km.keys[code]; dup {
			mergeKey(old, k)
			continue
		}
		km.keys[code] = k
	}

	// modifier_map entries name keys or keysyms.
	for _, m := range p.modmaps {
		if m.mod < 0 {
			continue
		}
		if m.key != "" {
			if code, ok := km.keycodes[m.key]; ok {
				if k := km.keys[code]; k != nil {
					k.modmap |= 1 << m.mod
				}
			}
			continue
		}
		if k := km.keyForSym(m.sym); k != nil {
			k.modmap |= 1 << m.mod
		}
	}

	// Key types: explicit, default for the key, or automatic.
	for _, k := range km.keys {
		for gi := range k.groups {
			g := &k.groups[gi]
			if !g.explicit && k.defaultType != "" {
				g.typeName = k.defaultType
			}
			if g.typeName == "" {
				g.typeName = autoType(g.levels)
			}
			g.typ = km.types[g.typeName]
			if g.typ == nil {
				g.typ = &keyType{name: g.typeName, numLevels: 1}
			}
		}
	}

	// Virtual modifier mapping from interprets and modifier_map.
	interps := sortInterps(p.interps)
	for _, k := range km.keys {
		vmods := k.vmods
		if !k.hasVmods {
			for _, g := range k.groups {
				for lvl, syms := range g.levels {
					if len(syms) != 1 {
						continue
					}
					in := findInterp(interps, syms[0], k.modmap, lvl)
					if in != nil && in.vmod >= 8 && (lvl == 0 || !in.levelOne) {
						vmods |= 1 << in.vmod
					}
				}
			}
		}
		for i := 8; i < len(km.mods); i++ {
			if vmods&(1<<i) != 0 && !explicitMap[i] {
				km.mapping[i] |= k.modmap
			}
		}
	}
	return nil
}

func mergeKey(dst, src *key) {
	for i, g := range src.groups {
		for len(dst.groups) <= i {
			dst.groups = append(dst.groups, keyGroup{})
		}
		if g.levels != nil {
			dst.groups[i].levels = g.levels
		}
		if g.explicit {
			dst.groups[i].typeName, dst.groups[i].explicit = g.typeName, true
		}
	}
	if src.repeat >= 0 {
		dst.repeat = src.repeat
	}
	if src.hasVmods {
		dst.vmods, dst.hasVmods = src.vmods, true
	}
	if src.defaultType != "" {
		dst.defaultType = src.defaultType
	}
}

// keyForSym finds the key with the lowest keycode that has sym in the
// lowest group and level, as modifier_map requires.
func (km *Keymap) keyForSym(sym Keysym) *key {
	var best *key
	bestG, bestL := 1<<30, 1<<30
	for _, k := range km.keys {
		for gi, g := range k.groups {
			for li, syms := range g.levels {
				for _, s := range syms {
					if s != sym {
						continue
					}
					if gi < bestG || (gi == bestG && li < bestL) || (gi == bestG && li == bestL && k.code < best.code) {
						best, bestG, bestL = k, gi, li
					}
				}
			}
		}
	}
	return best
}

// autoType picks a key type the way xkbcomp does when none is given.
func autoType(levels [][]Keysym) string {
	sym := func(i int) Keysym {
		if i < len(levels) && len(levels[i]) > 0 {
			return levels[i][0]
		}
		return NoSymbol
	}
	switch w := len(levels); {
	case w <= 1:
		return "ONE_LEVEL"
	case w == 2:
		s0, s1 := sym(0), sym(1)
		switch {
		case s0.isLower() && s1.isUpper():
			return "ALPHABETIC"
		case s0.IsKeypad() || s1.IsKeypad():
			return "KEYPAD"
		}
		return "TWO_LEVEL"
	case w <= 4:
		s0, s1, s2, s3 := sym(0), sym(1), sym(2), sym(3)
		switch {
		case s0.isLower() && s1.isUpper():
			if s2.isLower() && s3.isUpper() {
				return "FOUR_LEVEL_ALPHABETIC"
			}
			return "FOUR_LEVEL_SEMIALPHABETIC"
		case s0.IsKeypad() || s1.IsKeypad():
			return "FOUR_LEVEL_KEYPAD"
		}
		return "FOUR_LEVEL"
	}
	return "ONE_LEVEL"
}

// sortInterps orders interprets like libxkbcommon: those naming a keysym
// before Any, and within each, by predicate specificity.
func sortInterps(in []interp) []interp {
	order := []int{predExactly, predAllOf, predNoneOf, predAnyOf, predAnyOfOrNone}
	out := make([]interp, 0, len(in))
	for _, any := range []bool{false, true} {
		for _, pred := range order {
			for _, i := range in {
				if i.any == any && i.pred == pred {
					out = append(out, i)
				}
			}
		}
	}
	return out
}

func findInterp(interps []interp, sym Keysym, modmap uint32, level int) *interp {
	for i := range interps {
		in := &interps[i]
		if !in.any && in.sym != sym {
			continue
		}
		mods := modmap
		if in.levelOne && level != 0 {
			mods = 0
		}
		var ok bool
		switch in.pred {
		case predNoneOf:
			ok = in.mods&mods == 0
		case predAnyOfOrNone:
			ok = mods == 0 || in.mods&mods != 0
		case predAnyOf:
			ok = in.mods&mods != 0
		case predAllOf:
			ok = in.mods&mods == in.mods
		case predExactly:
			ok = in.mods == mods
		}
		if ok {
			return in
		}
	}
	return nil
}
