// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import "strings"

// A phoneTable holds PHONE rules (Aspell-style phonetic code): pairs of
// search and replacement strings, ending with two empty strings.
type phoneTable struct {
	rules []string
	hash  [256]int
}

const maxPhonetUTF8Len = 256 * 4

// parsePhone is AffixMgr::parse_phonetable.
func (d *Dictionary) parsePhone(line string, r *lineReader) bool {
	if d.phone != nil {
		return false
	}
	f := fields(line)
	if len(f) < 2 {
		return false
	}
	n := atoi(f[1])
	if n < 1 {
		return false
	}
	t := &phoneTable{}
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		g := fields(nl)
		if len(g) < 1 || !strings.HasPrefix(g[0], "PHONE") {
			return false
		}
		if len(g) < 3 {
			return false
		}
		t.rules = append(t.rules, g[1], strings.ReplaceAll(g[2], "_", ""))
	}
	t.rules = append(t.rules, "", "")
	for i := range t.hash {
		t.hash[i] = -1
	}
	for i := 0; t.rules[i] != ""; i += 2 {
		k := t.rules[i][0]
		if t.hash[k] < 0 {
			t.hash[k] = i
		}
	}
	d.phone = t
	return true
}

func isAlphaC(c byte) bool {
	if c < 128 {
		return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
	}
	return true
}

func isDigitC(c byte) bool { return c >= '0' && c <= '9' }

// at reads s like a C string: zero past the end.
func at(s string, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}

// phoneBudget is the work one Suggest may spend on phonetic codes, in
// PHONE rules tried. Hunspell does not bound this, and the format does
// not either: the cost of one code is the word's letters times the rules
// that share a first letter, squared for the rules that look at
// follow-up rules, and there is one code per near dictionary entry. A
// 44 KB .aff took 11 s on a 10-word .dic (#425). Real tables have a few
// hundred rules and stay far below it: about 200 steps a word. It is a
// variable so that tests can change it.
var phoneBudget = 1 << 27

// phonet is Hunspell's phonet: the phonetic code of an upper-case word.
// Each rule tried is charged to *work; when that goes below zero phonet
// stops and reports false. A nil work means no limit.
func phonet(inword string, t *phoneTable, work *int) (string, bool) {
	if len(inword) > maxPhonetUTF8Len {
		return "", true
	}
	// A rule costs one step, and more if it is long: matching and its
	// letter class scan are bounded by the rule's length.
	spend := func(rule string) bool {
		if work == nil {
			return true
		}
		*work -= 1 + len(rule)/32
		return *work >= 0
	}
	if i := strings.IndexByte(inword, 0); i >= 0 {
		inword = inword[:i]
	}
	word := []byte(inword)
	w := func(i int) byte {
		if i < 0 || i >= len(word) {
			return 0
		}
		return word[i]
	}
	// strmove(&word[dst], &word[src]) for dst < src.
	strmove := func(dst, src int) {
		if src > len(word) {
			src = len(word)
		}
		word = append(word[:dst], word[src:]...)
	}
	ln := len(inword)
	var target []byte
	i, k, z := 0, 0, 0
	p0 := -333
	for {
		c := w(i)
		if c == 0 {
			break
		}
		n := t.hash[c]
		z0 := 0
		if n >= 0 && t.rules[n] != "" {
			for at(t.rules[n], 0) == c {
				k = 1
				p := 5
				rule := t.rules[n]
				if !spend(rule) {
					return "", false
				}
				s := 1
				for at(rule, s) != 0 && w(i+k) == rule[s] && !isDigitC(rule[s]) && strings.IndexByte("(-<^$", rule[s]) < 0 {
					k++
					s++
				}
				if at(rule, s) == '(' {
					if isAlphaC(w(i+k)) && strings.IndexByte(rule[s+1:], w(i+k)) >= 0 {
						k++
						for at(rule, s) != 0 && rule[s] != ')' {
							s++
						}
						if at(rule, s) == ')' {
							s++
						}
					}
				}
				p0 = int(at(rule, s))
				k0 := k
				for at(rule, s) == '-' && k > 1 {
					k--
					s++
				}
				if at(rule, s) == '<' {
					s++
				}
				if isDigitC(at(rule, s)) {
					p = int(rule[s] - '0')
					s++
				}
				if at(rule, s) == '^' && at(rule, s+1) == '^' {
					s++
				}
				cs := at(rule, s)
				if cs == 0 || (cs == '^' && (i == 0 || !isAlphaC(w(i-1))) &&
					(at(rule, s+1) != '$' || !isAlphaC(w(i+k0)))) ||
					(cs == '$' && i > 0 && isAlphaC(w(i-1)) && !isAlphaC(w(i+k0))) {
					// Follow-up rules.
					c0 := w(i + k - 1)
					n0 := t.hash[c0]
					if k > 1 && n0 >= 0 && p0 != '-' && w(i+k) != 0 && t.rules[n0] != "" {
						for at(t.rules[n0], 0) == c0 {
							k0 = k
							p0 = 5
							r0 := t.rules[n0]
							if !spend(r0) {
								return "", false
							}
							s = 1
							for at(r0, s) != 0 && w(i+k0) == r0[s] && !isDigitC(r0[s]) && strings.IndexByte("(-<^$", r0[s]) < 0 {
								k0++
								s++
							}
							if at(r0, s) == '(' {
								if isAlphaC(w(i+k0)) && strings.IndexByte(r0[s+1:], w(i+k0)) >= 0 {
									k0++
									for at(r0, s) != ')' && at(r0, s) != 0 {
										s++
									}
									if at(r0, s) == ')' {
										s++
									}
								}
							}
							for at(r0, s) == '-' {
								s++
							}
							if at(r0, s) == '<' {
								s++
							}
							if isDigitC(at(r0, s)) {
								p0 = int(r0[s] - '0')
								s++
							}
							if at(r0, s) == 0 || (at(r0, s) == '$' && !isAlphaC(w(i+k0))) {
								if k0 == k || p0 < p {
									n0 += 2
									continue
								}
								break
							}
							n0 += 2
						}
						if p0 >= p && at(t.rules[n0], 0) == c0 {
							n += 2
							continue
						}
					}
					// Replace.
					rep := t.rules[n+1]
					s = 0
					p0 = 0
					if t.rules[n] != "" && strings.IndexByte(t.rules[n][1:], '<') >= 0 {
						p0 = 1
					}
					if p0 == 1 && z == 0 {
						if len(target) > 0 && at(rep, 0) != 0 &&
							(target[len(target)-1] == c || target[len(target)-1] == rep[0]) {
							target = target[:len(target)-1]
						}
						z0 = 1
						z = 1
						k0 = 0
						for at(rep, s) != 0 && w(i+k0) != 0 {
							word[i+k0] = rep[s]
							k0++
							s++
						}
						if k > k0 {
							strmove(i+k0, i+k)
						}
						c = w(i)
					} else {
						i += k - 1
						z = 0
						for at(rep, s) != 0 && at(rep, s+1) != 0 && len(target) < ln {
							if len(target) == 0 || target[len(target)-1] != rep[s] {
								target = append(target, rep[s])
							}
							s++
						}
						c = at(rep, s)
						if t.rules[n] != "" && strings.Contains(t.rules[n][1:], "^^") {
							if c != 0 {
								target = append(target, c)
							}
							strmove(0, i+1)
							i = 0
							z0 = 1
						}
					}
					break
				}
				n += 2
			}
		}
		if z0 == 0 {
			if k != 0 && p0 == 0 && len(target) < ln && c != 0 {
				target = append(target, c)
			}
			i++
			z = 0
			k = 0
		}
	}
	return string(target), true
}
