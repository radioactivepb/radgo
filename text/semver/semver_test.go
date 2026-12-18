package semver

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// specRE is the regular expression suggested by the SemVer 2.0.0 FAQ
// ("Is there a suggested regular expression (RegEx) to check a SemVer
// string?"), the oracle for Parse. Go's $ without (?m) matches only at the
// very end, unlike PCRE's, which also matches before a final newline.
var specRE = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

// checkSpec compares Parse with specRE on s.
func checkSpec(t *testing.T, s string) {
	t.Helper()
	v, err := Parse(s)
	m := specRE.FindStringSubmatch(s)
	if len(s) > DefaultMaxLength {
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("Parse(%d bytes): %v, want ErrTooLarge", len(s), err)
		}
		return
	}
	if m == nil {
		if err == nil {
			t.Errorf("Parse(%q) = %v, the spec's expression rejects it", s, v)
		}
		var se *SyntaxError
		if err != nil && !errors.As(err, &se) {
			t.Errorf("Parse(%q): %T, want *SyntaxError", s, err)
		}
		return
	}
	if errors.Is(err, ErrOverflow) {
		return // above math.MaxUint64: the expression has no size limit
	}
	if err != nil {
		t.Errorf("Parse(%q): %v, the spec's expression accepts it", s, err)
		return
	}
	if v.String() != s || v.Prerelease() != m[4] || v.Build() != m[5] {
		t.Errorf("Parse(%q) = %v (pre %q build %q), want captures %q", s, v, v.Prerelease(), v.Build(), m[1:])
	}
	if w, err := Parse(v.String()); err != nil || w != v {
		t.Errorf("Parse(Parse(%q).String()) = %v, %v", s, w, err)
	}
}

func TestSpecList(t *testing.T) {
	b, err := os.ReadFile("testdata/versions.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		s, err := unquoteLine(line)
		if err != nil {
			t.Fatalf("versions.txt: %q: %v", line, err)
		}
		checkSpec(t, s)
		n++
	}
	// Cases that a text file cannot hold well.
	for _, s := range []string{"1.2.3\n", "1.2.3\x00", "\n1.2.3", strings.Repeat("1", 300) + ".0.0",
		"1.0.0-" + strings.Repeat("a", DefaultMaxLength-6), "1.0.0-" + strings.Repeat("a", DefaultMaxLength-5)} {
		checkSpec(t, s)
	}
	t.Logf("%d listed versions", n)
}

// unquoteLine reads a versions.txt line: a Go-quoted string after the
// expected verdict, which is only a reader's note.
func unquoteLine(line string) (string, error) {
	_, q, _ := strings.Cut(line, " ")
	var s string
	err := json.Unmarshal([]byte(q), &s)
	return s, err
}

func TestSpecOrder(t *testing.T) {
	// Section 11's examples, in order.
	chains := [][]string{
		{"1.0.0", "2.0.0", "2.1.0", "2.1.1"},
		{"1.0.0-alpha", "1.0.0"},
		{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"},
	}
	for _, chain := range chains {
		for i := range chain {
			for j := range chain {
				a, b := MustParse(chain[i]), MustParse(chain[j])
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if got := Compare(a, b); got != want {
					t.Errorf("Compare(%v, %v) = %d, want %d", a, b, got, want)
				}
			}
		}
	}
	// Section 10: build metadata is ignored for precedence.
	if !MustParse("1.0.0+20130313144700").Equal(MustParse("1.0.0+exp.sha.5114f85")) {
		t.Error("build metadata changes precedence")
	}
	// Numeric identifiers of any size compare numerically.
	if Compare(MustParse("1.0.0-99999999999999999999999"), MustParse("1.0.0-100000000000000000000000")) != -1 {
		t.Error("long numeric identifiers do not compare numerically")
	}
}

func TestCompareBuild(t *testing.T) {
	order := []string{"1.0.0-a", "1.0.0", "1.0.0+001", "1.0.0+01", "1.0.0+1", "1.0.0+1.a", "1.0.0+01.b", "1.0.0+2", "1.0.0+10", "1.0.0+a", "1.0.0+b", "1.0.1"}
	for i := range order {
		for j := range order {
			a, b := MustParse(order[i]), MustParse(order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := CompareBuild(a, b); got != want {
				t.Errorf("CompareBuild(%v, %v) = %d, want %d", a, b, got, want)
			}
		}
	}
	vs := []Version{MustParse("1.0.0+b"), MustParse("1.0.0"), MustParse("1.0.0+a")}
	Sort(vs)
	if got := []string{vs[0].String(), vs[1].String(), vs[2].String()}; !slices.Equal(got, []string{"1.0.0", "1.0.0+a", "1.0.0+b"}) {
		t.Errorf("Sort = %v", got)
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct {
		in, msg string
		off     int
		err     error
	}{
		{"", "missing major version", 0, ErrInvalid},
		{"1.2", "missing patch version", 3, ErrInvalid},
		{"1.2.", "missing patch version", 4, ErrInvalid},
		{"1.2.3.4", `unexpected "." after version`, 5, ErrInvalid},
		{"1.x.3", `unexpected "x" in minor version`, 2, ErrInvalid},
		{"1;2.3", `unexpected ";" after major version`, 1, ErrInvalid},
		{"1.2.03", "leading zero in patch version", 4, ErrInvalid},
		{"1.2.3-01", "leading zero in pre-release identifier", 6, ErrInvalid},
		{"1.2.3-a..b", "empty pre-release identifier", 8, ErrInvalid},
		{"1.2.3+", "empty build identifier", 6, ErrInvalid},
		{"1.2.3-é", `invalid character "é" in pre-release identifier`, 6, ErrInvalid},
		{"1.2.3+a+b", `invalid character "+" in build identifier`, 7, ErrInvalid},
		{"1.2.3-\xff", `invalid character "\xff" in pre-release identifier`, 6, ErrInvalid},
		{"0.18446744073709551616.0", "minor version overflows uint64", 2, ErrOverflow},
		{strings.Repeat("9", 257), "longer than 256 bytes", 256, ErrTooLarge},
	} {
		_, err := Parse(c.in)
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("Parse(%q): %v, want *SyntaxError", c.in, err)
			continue
		}
		if se.Msg != c.msg || se.Offset != c.off || !errors.Is(err, c.err) {
			t.Errorf("Parse(%q): %q at %d (%v), want %q at %d (%v)", c.in, se.Msg, se.Offset, se.Err, c.msg, c.off, c.err)
		}
		if len(se.Input) > maxErrInput+3 {
			t.Errorf("Parse(%q): SyntaxError.Input has %d bytes", c.in, len(se.Input))
		}
		if !strings.HasPrefix(err.Error(), "semver: ") {
			t.Errorf("error %q lacks the package prefix", err)
		}
	}
	if _, err := ParseWith("1.2.3", &Options{Dialect: 9}); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("unknown dialect: %v", err)
	}
	if _, err := ParseRange("1.2.3", &Options{Dialect: GoModule}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GoModule range: %v", err)
	}
	if _, err := ParseWith("1.2.3-abc", &Options{MaxLength: 5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxLength: %v", err)
	}
	if v, err := ParseWith("1.2.3", &Options{MaxLength: -1}); err != nil || v != New(1, 2, 3) {
		t.Errorf("negative MaxLength: %v, %v", v, err)
	}
}

func TestLimits(t *testing.T) {
	if v, err := Parse("18446744073709551615.18446744073709551615.18446744073709551615"); err != nil || v.Major() != math.MaxUint64 {
		t.Errorf("MaxUint64: %v, %v", v, err)
	}
	for _, s := range []string{"18446744073709551616.0.0", "0.0.18446744073709551616", "99999999999999999999.0.0"} {
		if _, err := Parse(s); !errors.Is(err, ErrOverflow) {
			t.Errorf("Parse(%q): %v, want ErrOverflow", s, err)
		}
	}
	top := New(math.MaxUint64, math.MaxUint64, math.MaxUint64)
	for _, p := range []Part{Major, Minor, Patch, PreMajor, PreMinor, PrePatch, Prerelease} {
		if _, err := top.Inc(p, ""); !errors.Is(err, ErrOverflow) {
			t.Errorf("Inc(%v) at MaxUint64: %v", p, err)
		}
	}
	for _, s := range []string{"^18446744073709551615.0.0", "~0.18446744073709551615", "18446744073709551615.x", ">0.18446744073709551615"} {
		if _, err := ParseRange(s, nil); !errors.Is(err, ErrOverflow) {
			t.Errorf("ParseRange(%q): %v, want ErrOverflow", s, err)
		}
	}
	if _, err := ParseRange("1.2.3 - 1.2.18446744073709551615", &Options{IncludePrerelease: true}); !errors.Is(err, ErrOverflow) {
		t.Errorf("hyphen upper bound: %v", err)
	}
	if r, err := ParseRange("1.2.3 - 1.2.18446744073709551615", nil); err != nil || r.String() != ">=1.2.3 <=1.2.18446744073709551615" {
		t.Errorf("hyphen upper bound without IncludePrerelease: %v, %v", r, err)
	}
	long := strings.Repeat("1.2.3 ", 700)
	if _, err := ParseRange(long, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("long range: %v", err)
	}
	many := strings.Repeat("^1.2.3 ", 129)
	if _, err := ParseRange(many, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("258 comparators: %v", err)
	}
	if _, err := ParseRange(many, &Options{MaxComparators: 300}); err != nil {
		t.Errorf("258 comparators under MaxComparators 300: %v", err)
	}
	if _, err := ParseRange("1.2.3 || 1.2.3-"+strings.Repeat("a", 300), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("long version in range: %v", err)
	}
	if _, err := ParseRange("1.2.3\u00a0|| 2", nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("no-break space: %v", err)
	}
}

func TestDialects(t *testing.T) {
	for _, c := range []struct {
		in   string
		d    Dialect
		want string // "" means an error
	}{
		{"v1.2.3", Strict, ""},
		{"v1.2.3", NPM, "1.2.3"},
		{" v1.2.3-a+b\t", NPM, "1.2.3-a+b"},
		{"=1.2.3", NPM, ""},
		{"vv1.2.3", NPM, ""},
		{"=v 1.2.3", NPMLoose, "1.2.3"},
		{"01.02.03-0099.x+007", NPMLoose, "1.2.3-99.x+007"},
		{"1.2.3beta", NPMLoose, "1.2.3-beta"},
		{"1.2.34.5", NPMLoose, "1.2.3-4.5"},
		{"v1", GoModule, "1.0.0"},
		{"v1.2", GoModule, "1.2.0"},
		{"v1.2-pre", GoModule, ""},
		{"1.2.3", GoModule, ""},
		{"v1.2.3+incompatible", GoModule, "1.2.3+incompatible"},
	} {
		v, err := ParseWith(c.in, &Options{Dialect: c.d})
		if c.want == "" {
			if err == nil {
				t.Errorf("ParseWith(%q, %v) = %v, want an error", c.in, c.d, v)
			}
			continue
		}
		if err != nil || v.String() != c.want {
			t.Errorf("ParseWith(%q, %v) = %v, %v; want %s", c.in, c.d, v, err, c.want)
		}
	}
	for d, s := range map[Dialect]string{Strict: "strict", NPM: "npm", NPMLoose: "npm-loose", GoModule: "go-module", 9: "Dialect(9)"} {
		if d.String() != s {
			t.Errorf("Dialect(%d).String() = %q", d, d.String())
		}
	}
}

func TestXMod(t *testing.T) {
	b, err := os.ReadFile("testdata/xmod.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Results []struct {
			In, Canonical, Major, Prerelease, Build string
			Valid                                   bool
		}
		Compare [][3]any
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	gm := &Options{Dialect: GoModule}
	for _, c := range d.Results {
		v, err := ParseWith(c.In, gm)
		if errors.Is(err, ErrOverflow) {
			continue // x/mod has no size limit
		}
		if (err == nil) != c.Valid {
			t.Errorf("ParseWith(%q, GoModule): %v, x/mod valid %v", c.In, err, c.Valid)
			continue
		}
		if err != nil {
			continue
		}
		if tag := tagNoBuild(v); tag != c.Canonical {
			t.Errorf("ParseWith(%q).Tag() without build = %q, x/mod Canonical %q", c.In, tag, c.Canonical)
		}
		if c.Build != "" && v.Tag() != c.Canonical+c.Build {
			t.Errorf("ParseWith(%q).Tag() = %q, want %q", c.In, v.Tag(), c.Canonical+c.Build)
		}
	}
	for _, c := range d.Compare {
		a, err1 := ParseWith(c[0].(string), gm)
		b, err2 := ParseWith(c[1].(string), gm)
		if err1 != nil || err2 != nil {
			continue // ErrOverflow, as above
		}
		if got, want := Compare(a, b), int(c[2].(float64)); got != want {
			t.Errorf("Compare(%v, %v) = %d, x/mod %d", a, b, got, want)
		}
	}
}

// tagNoBuild is v.Tag() without build metadata, for TestXMod.
func tagNoBuild(v Version) string {
	w, err := v.WithBuild()
	if err != nil {
		panic(err)
	}
	return w.Tag()
}

func TestWith(t *testing.T) {
	v := MustParse("1.2.3-a+b")
	w, err := v.WithPrerelease("rc", "1")
	if err != nil || w.String() != "1.2.3-rc.1+b" {
		t.Errorf("WithPrerelease = %v, %v", w, err)
	}
	w, err = v.WithPrerelease()
	if err != nil || w.String() != "1.2.3+b" {
		t.Errorf("WithPrerelease() = %v, %v", w, err)
	}
	for _, ids := range [][]string{{""}, {"01"}, {"a.b"}, {"é"}} {
		if w, err := v.WithPrerelease(ids...); !errors.Is(err, ErrInvalid) || w != v {
			t.Errorf("WithPrerelease(%q) = %v, %v", ids, w, err)
		}
	}
	w, err = v.WithBuild("001", "x-y")
	if err != nil || w.String() != "1.2.3-a+001.x-y" {
		t.Errorf("WithBuild = %v, %v", w, err)
	}
	if _, err := v.WithBuild("a+b"); !errors.Is(err, ErrInvalid) {
		t.Errorf("WithBuild(a+b): %v", err)
	}
	if got := MustParse("1.0.0-a.b.1").PrereleaseIdentifiers(); !slices.Equal(got, []string{"a", "b", "1"}) {
		t.Errorf("PrereleaseIdentifiers = %q", got)
	}
	if got := New(1, 0, 0).BuildIdentifiers(); got != nil {
		t.Errorf("BuildIdentifiers = %q", got)
	}
	var zero Version
	if zero.String() != "0.0.0" || zero.Tag() != "v0.0.0" || !IsValid(zero.String()) {
		t.Errorf("zero Version = %v", zero)
	}
}

func TestText(t *testing.T) {
	type doc struct {
		V Version `json:"v"`
	}
	b, err := json.Marshal(doc{MustParse("1.2.3-rc.1+b")})
	if err != nil || string(b) != `{"v":"1.2.3-rc.1+b"}` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
	var d doc
	if err := json.Unmarshal(b, &d); err != nil || d.V != MustParse("1.2.3-rc.1+b") {
		t.Errorf("Unmarshal = %v, %v", d.V, err)
	}
	d.V = New(9, 9, 9)
	if err := json.Unmarshal([]byte(`{"v":"v1.2.3"}`), &d); err == nil || d.V != New(9, 9, 9) {
		t.Errorf("Unmarshal(v1.2.3) = %v, %v; want an error and no change", d.V, err)
	}
}

func TestRanges(t *testing.T) {
	for _, c := range []struct {
		in, want string
		incPre   bool
		yes, no  []string
	}{
		{in: "", want: "", yes: []string{"0.0.0", "99.0.0"}, no: []string{"1.0.0-rc.1"}},
		{in: "*", want: "", incPre: true, yes: []string{"1.0.0-rc.1"}},
		{in: "^1.2.3", want: ">=1.2.3 <2.0.0-0", yes: []string{"1.2.3", "1.9.9"}, no: []string{"2.0.0", "1.2.2", "1.3.0-rc.1", "2.0.0-0"}},
		{in: "^1.2.3-beta.2", want: ">=1.2.3-beta.2 <2.0.0-0", yes: []string{"1.2.3-beta.3", "1.2.3"}, no: []string{"1.2.3-beta.1", "1.2.4-beta.3"}},
		{in: "~1.2", want: ">=1.2.0 <1.3.0-0"},
		{in: "^0.0.3", want: ">=0.0.3 <0.0.4-0"},
		{in: "1.x", want: ">=1.0.0 <2.0.0-0"},
		{in: "1.x", want: ">=1.0.0-0 <2.0.0-0", incPre: true, yes: []string{"1.0.0-0", "1.5.0-rc.1"}},
		{in: ">1.2", want: ">=1.3.0"},
		{in: "<=1.2", want: "<1.3.0-0"},
		{in: "1.2 - 2", want: ">=1.2.0 <3.0.0-0"},
		{in: "1.2.3 - 2.3.4", want: ">=1.2.3 <=2.3.4"},
		{in: "1.2.3 - 2.3.4", want: ">=1.2.3-0 <2.3.5-0", incPre: true},
		{in: ">*", want: "<0.0.0-0", no: []string{"0.0.0", "1.0.0"}},
		{in: "1.2.3+a - 2.0.0+b", want: ">=1.2.3 <=2.0.0"},
		{in: ">=1.2.3+b <2", want: ">=1.2.3 <2.0.0-0"},
		{in: "1.2.3 2.0.0", want: "1.2.3 2.0.0", no: []string{"1.2.3", "2.0.0"}},
		{in: "<0.0.0-0 || 1.2.3", want: "1.2.3"},
		{in: "1.2.3 || * || 2", want: ""},
		{in: ">=0.0.0-0", want: "", incPre: true},
		{in: ">=0.0.0-0", want: ">=0.0.0-0"},
		{in: "  1.2.3 \t\v||\n 2.0.0 ", want: "1.2.3||2.0.0", yes: []string{"2.0.0"}},
	} {
		o := &Options{IncludePrerelease: c.incPre}
		r, err := ParseRange(c.in, o)
		if err != nil {
			t.Errorf("ParseRange(%q): %v", c.in, err)
			continue
		}
		if r.String() != c.want || r.IncludePrerelease() != c.incPre {
			t.Errorf("ParseRange(%q, incPre %v) = %q, want %q", c.in, c.incPre, r, c.want)
		}
		for _, s := range c.yes {
			if !r.Contains(MustParse(s)) {
				t.Errorf("%q does not contain %s", c.in, s)
			}
		}
		for _, s := range c.no {
			if r.Contains(MustParse(s)) {
				t.Errorf("%q contains %s", c.in, s)
			}
		}
		// The text round trip keeps the sets.
		r2, err := ParseRange(r.String(), o)
		if err != nil || r2.String() != r.String() {
			t.Errorf("ParseRange(%q) = %q, %v", r.String(), r2, err)
		}
	}
	var zero Range
	if zero.String() != "<0.0.0-0" || zero.Contains(New(1, 0, 0)) || zero.Sets() != nil {
		t.Error("zero Range")
	}
	any := MustParseRange("*")
	if sets := any.Sets(); len(sets) != 1 || sets[0] == nil || len(sets[0]) != 0 {
		t.Errorf("Sets(*) = %#v", sets)
	}
	r := MustParseRange("^1.2.3")
	sets := r.Sets()
	sets[0][0].Op = OpLT
	if r.String() != ">=1.2.3 <2.0.0-0" {
		t.Error("Sets aliases the Range")
	}
	vs := []Version{MustParse("1.3.0"), MustParse("1.4.0+a"), MustParse("1.4.0+b"), MustParse("2.0.0"), MustParse("1.2.0")}
	if v, ok := r.MaxSatisfying(vs); !ok || v.String() != "1.4.0+a" {
		t.Errorf("MaxSatisfying = %v, %v", v, ok)
	}
	if v, ok := r.MinSatisfying(vs); !ok || v.String() != "1.3.0" {
		t.Errorf("MinSatisfying = %v, %v", v, ok)
	}
	if v, ok := r.MaxSatisfying(nil); ok || v != (Version{}) {
		t.Errorf("MaxSatisfying(nil) = %v, %v", v, ok)
	}
	for op, s := range map[Op]string{OpEQ: "=", OpLT: "<", OpLE: "<=", OpGT: ">", OpGE: ">=", 0: "Op(0)"} {
		if op.String() != s {
			t.Errorf("Op(%d).String() = %q", op, op.String())
		}
	}
	c := Comparator{Op: OpEQ, Version: MustParse("1.0.0+b")}
	if c.String() != "1.0.0+b" || !c.Matches(MustParse("1.0.0+x")) || (Comparator{}).Matches(New(0, 0, 0)) {
		t.Error("Comparator")
	}
}

func TestPartString(t *testing.T) {
	for p, s := range map[Part]string{Major: "major", Release: "release", Prerelease: "prerelease", 0: "Part(0)", 9: "Part(9)"} {
		if p.String() != s {
			t.Errorf("Part(%d).String() = %q", p, p.String())
		}
	}
	if _, err := New(1, 2, 3).Inc(0, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("Inc(0): %v", err)
	}
	if v, err := MustParse("1.2.3+b").IncPatch(); err != nil || v.String() != "1.2.4" {
		t.Errorf("IncPatch = %v, %v", v, err)
	}
	if v, err := New(1, 2, 3).IncMajor(); err != nil || v.String() != "2.0.0" {
		t.Errorf("IncMajor = %v, %v", v, err)
	}
	if v, err := New(1, 2, 3).IncMinor(); err != nil || v.String() != "1.3.0" {
		t.Errorf("IncMinor = %v, %v", v, err)
	}
	if v, err := MustParse("1.2.3-999999999999999999999").Inc(Prerelease, ""); err != nil || v.String() != "1.2.3-1000000000000000000000" {
		t.Errorf("Inc of a long numeric identifier = %v, %v", v, err)
	}
}
