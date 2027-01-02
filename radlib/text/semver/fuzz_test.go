package semver

import (
	"errors"
	"slices"
	"testing"
)

var fuzzSeeds = []string{
	"", "1.2.3", "v1.2.3", "1.0.0-alpha.1+build.7", "01.2.3", "1.2.3-0123", "1.2.3beta", "v1.2",
	"18446744073709551615.0.0", "18446744073709551616.0.0", "1.2.3-", "1.2.3+", " =v1.2.3 ",
	"^1.2.3 || >=2.5.0 <3", "1.2.3 - 2.3.4", "~>1.2", ">*", "<0.0.0-0", "x.x.x", "> =1.2.3",
}

// FuzzParse checks Parse against the specification's regular expression
// and the String round trip.
func FuzzParse(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		checkSpec(t, s)
	})
}

// FuzzParseDialects checks that every dialect agrees with Strict on what
// it produces, and that NPM acceptance implies NPMLoose acceptance.
func FuzzParseDialects(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var npm Version
		var npmErr error
		for _, d := range []Dialect{Strict, NPM, NPMLoose, GoModule} {
			v, err := ParseWith(s, &Options{Dialect: d})
			if d == NPM {
				npm, npmErr = v, err
			}
			if err != nil {
				var se *SyntaxError
				if !errors.As(err, &se) || !(errors.Is(err, ErrInvalid) || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrOverflow)) {
					t.Fatalf("ParseWith(%q, %v): %v", s, d, err)
				}
				continue
			}
			if w, err := Parse(v.String()); err != nil || w != v {
				t.Fatalf("ParseWith(%q, %v) = %v, which Parse reads as %v, %v", s, d, v, w, err)
			}
			if d == NPMLoose && npmErr == nil && v != npm {
				t.Fatalf("ParseWith(%q): NPM %v, NPMLoose %v", s, npm, v)
			}
		}
		if npmErr == nil {
			if _, err := ParseWith(s, &Options{Dialect: NPMLoose}); err != nil {
				t.Fatalf("ParseWith(%q): NPM accepts it, NPMLoose: %v", s, err)
			}
		}
	})
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// FuzzCompare checks the order laws of Compare and CompareBuild.
func FuzzCompare(f *testing.F) {
	f.Add("1.0.0-alpha", "1.0.0-alpha.1", "1.0.0+01")
	f.Add("1.0.0+1", "1.0.0+01", "1.0.0+1.a")
	f.Fuzz(func(t *testing.T, x, y, z string) {
		lo := &Options{Dialect: NPMLoose}
		a, err1 := ParseWith(x, lo)
		b, err2 := ParseWith(y, lo)
		c, err3 := ParseWith(z, lo)
		if err1 != nil || err2 != nil || err3 != nil {
			return
		}
		for _, f := range []func(a, b Version) int{Compare, CompareBuild} {
			if f(a, a) != 0 || sign(f(a, b)) != -sign(f(b, a)) {
				t.Fatalf("not reflexive or antisymmetric: %v %v", a, b)
			}
			if f(a, b) <= 0 && f(b, c) <= 0 && f(a, c) > 0 {
				t.Fatalf("not transitive: %v %v %v", a, b, c)
			}
		}
		if (Compare(a, b) == 0) != (a.Core() == b.Core() && a.Prerelease() == b.Prerelease()) {
			t.Fatalf("Compare(%v, %v) = %d", a, b, Compare(a, b))
		}
		if (CompareBuild(a, b) == 0) != (a == b) {
			t.Fatalf("CompareBuild(%v, %v) = %d", a, b, CompareBuild(a, b))
		}
		vs := []Version{c, b, a, b}
		Sort(vs)
		if !slices.IsSortedFunc(vs, CompareBuild) {
			t.Fatalf("Sort: %v", vs)
		}
	})
}

// FuzzInc checks that increments give valid, greater versions.
func FuzzInc(f *testing.F) {
	f.Add("1.2.3-alpha.9.beta", uint8(Prerelease), "alpha")
	f.Add("1.2.4-beta.0", uint8(Prerelease), "alpha")
	f.Add("1.2.3", uint8(PreMajor), "")
	f.Fuzz(func(t *testing.T, s string, part uint8, preid string) {
		v, err := ParseWith(s, &Options{Dialect: NPMLoose})
		if err != nil {
			return
		}
		p := Part(part)
		w, err := v.Inc(p, preid)
		if err != nil {
			if w != v || !(errors.Is(err, ErrInvalid) || errors.Is(err, ErrOverflow)) {
				t.Fatalf("%v.Inc(%v, %q) = %v, %v", v, p, preid, w, err)
			}
			return
		}
		// A long preid can make a version that is over the default
		// length for parsing.
		_, err = ParseWith(w.String(), &Options{MaxLength: len(w.String())})
		if w.Build() != "" || err != nil {
			t.Fatalf("%v.Inc(%v, %q) = %v", v, p, preid, w)
		}
		if p == Prerelease && preid != "" {
			plain, err := v.Inc(Prerelease, "")
			if err != nil || plain.Core() != w.Core() {
				t.Fatalf("%v.Inc(prerelease, %q) = %v, without preid %v", v, preid, w, plain)
			}
			return
		}
		if Compare(w, v) <= 0 {
			t.Fatalf("%v.Inc(%v, %q) = %v, not greater", v, p, preid, w)
		}
	})
}

// FuzzParseRange checks that ranges parse in bounded time, that String
// round-trips, and that Contains agrees with a direct evaluation of Sets.
func FuzzParseRange(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s, false, false, "1.2.3")
	}
	f.Add("^1.2.3-beta.2", false, false, "1.2.3-beta.3")
	f.Fuzz(func(t *testing.T, s string, loose, incPre bool, vs string) {
		o := &Options{IncludePrerelease: incPre}
		if loose {
			o.Dialect = NPMLoose
		}
		r, err := ParseRange(s, o)
		if err != nil {
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("ParseRange(%q): %T", s, err)
			}
			return
		}
		r2, err := ParseRange(r.String(), o)
		if err != nil {
			t.Fatalf("ParseRange(%q) = %q, reparsed: %v", s, r, err)
		}
		if r3, err := ParseRange(r2.String(), o); err != nil || r3.String() != r2.String() {
			t.Fatalf("ParseRange(%q) = %q, %q, %q, %v", s, r, r2, r3, err)
		}
		n := 0
		for _, set := range r.Sets() {
			n += len(set)
			for _, c := range set {
				if c.Version.Build() != "" || c.Op < OpEQ || c.Op > OpGE {
					t.Fatalf("ParseRange(%q): comparator %v", s, c)
				}
			}
		}
		if n > DefaultMaxComparators {
			t.Fatalf("ParseRange(%q): %d comparators", s, n)
		}
		v, err := ParseWith(vs, &Options{Dialect: NPMLoose})
		if err != nil {
			return
		}
		want := false
		for _, set := range r.Sets() {
			ok := true
			for _, c := range set {
				ok = ok && c.Matches(v)
			}
			if ok && v.IsPrerelease() && !incPre {
				ok = slices.ContainsFunc(set, func(c Comparator) bool {
					return c.Version.IsPrerelease() && c.Version.Core() == v.Core()
				})
			}
			want = want || ok
		}
		if r.Contains(v) != want {
			t.Fatalf("ParseRange(%q).Contains(%v) = %v", s, v, !want)
		}
		if r2.Contains(v) != want {
			t.Fatalf("ParseRange(%q) = %q, whose text %q contains %v: %v", s, r, r2, v, !want)
		}
	})
}
