package semver

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
)

// nodeData is testdata/node.json, written by testdata/node/gen.mjs: what
// node-semver 7.7.2 answers for our own corpus (testdata/node/corpus.json)
// and seeded mutations of it.
type nodeData struct {
	Generator     map[string]any `json:"generator"`
	RangeVersions []string       `json:"rangeVersions"`
	Versions      []struct {
		In    string      `json:"in"`
		NPM   *nodeSemVer `json:"npm"`
		Loose *nodeSemVer `json:"loose"`
	} `json:"versions"`
	Compare [][4]any `json:"compare"`
	Inc     []struct {
		V, Release, Preid string
		Out               *string
	} `json:"inc"`
	Ranges []struct {
		In                string  `json:"in"`
		Loose             bool    `json:"loose"`
		IncludePrerelease bool    `json:"includePrerelease"`
		Out               *string `json:"out"`
		Sat               string  `json:"sat"`
	} `json:"ranges"`
}

type nodeSemVer struct {
	Version string `json:"version"`
	Build   string `json:"build"`
}

func loadNode(t *testing.T) *nodeData {
	t.Helper()
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var d nodeData
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return &d
}

// maxSafe is JavaScript's Number.MAX_SAFE_INTEGER.
const maxSafe = 1<<53 - 1

// bigNumber reports whether s has a run of 16 or more digits: a number
// that node-semver rejects or handles as an imprecise float (a listed
// difference: we accept up to 2^64-1).
var bigNumber = regexp.MustCompile(`\d{16,}`)

func TestNodeVersions(t *testing.T) {
	d := loadNode(t)
	skipped := 0
	for _, c := range d.Versions {
		for _, k := range []struct {
			d    Dialect
			want *nodeSemVer
		}{{NPM, c.NPM}, {NPMLoose, c.Loose}} {
			v, err := ParseWith(c.In, &Options{Dialect: k.d})
			if bigNumber.MatchString(c.In) {
				skipped++
				continue
			}
			switch {
			case k.want == nil && err == nil:
				t.Errorf("ParseWith(%q, %v) = %v, node-semver rejects it", c.In, k.d, v)
			case k.want != nil && err != nil:
				t.Errorf("ParseWith(%q, %v): %v, node-semver gives %s", c.In, k.d, err, k.want.Version)
			case k.want != nil:
				if got := v.Core().String() + pre(v); got != k.want.Version || v.Build() != k.want.Build {
					t.Errorf("ParseWith(%q, %v) = %v, node-semver gives %s+%s", c.In, k.d, v, k.want.Version, k.want.Build)
				}
			}
		}
	}
	t.Logf("%d versions, %d skipped for numbers of 16 digits or more", len(d.Versions), skipped)
}

func pre(v Version) string {
	if v.pre == "" {
		return ""
	}
	return "-" + v.pre
}

func TestNodeCompare(t *testing.T) {
	d := loadNode(t)
	for _, c := range d.Compare {
		a, b := MustParse(c[0].(string)), MustParse(c[1].(string))
		want, wantBuild := int(c[2].(float64)), int(c[3].(float64))
		if got := Compare(a, b); got != want {
			t.Errorf("Compare(%v, %v) = %d, node-semver %d", a, b, got, want)
		}
		got := CompareBuild(a, b)
		// node-semver's compareBuild returns 0 for "+01" and "+1"; ours
		// orders them by bytes so that 0 means ==.
		if wantBuild == 0 && a != b {
			if got == 0 || got != -CompareBuild(b, a) {
				t.Errorf("CompareBuild(%v, %v) = %d, want a nonzero antisymmetric order", a, b, got)
			}
			continue
		}
		if got != wantBuild {
			t.Errorf("CompareBuild(%v, %v) = %d, node-semver %d", a, b, got, wantBuild)
		}
	}
}

var nodeParts = map[string]Part{
	"major": Major, "minor": Minor, "patch": Patch, "premajor": PreMajor,
	"preminor": PreMinor, "prepatch": PrePatch, "prerelease": Prerelease, "release": Release,
}

func TestNodeInc(t *testing.T) {
	d := loadNode(t)
	for _, c := range d.Inc {
		v, err := ParseWith(c.V, &Options{Dialect: NPM})
		if err != nil {
			if c.Out != nil {
				t.Errorf("ParseWith(%q): %v, node-semver increments it to %s", c.V, err, *c.Out)
			}
			continue
		}
		p, ok := nodeParts[c.Release]
		if !ok {
			p = Part(99)
		}
		got, err := v.Inc(p, c.Preid)
		switch {
		case c.Out == nil && err == nil:
			t.Errorf("%v.Inc(%v, %q) = %v, node-semver fails", v, p, c.Preid, got)
		case c.Out != nil && err != nil:
			t.Errorf("%v.Inc(%v, %q): %v, node-semver gives %s", v, p, c.Preid, err, *c.Out)
		case c.Out != nil && got.String() != *c.Out:
			t.Errorf("%v.Inc(%v, %q) = %v, node-semver gives %s", v, p, c.Preid, got, *c.Out)
		}
		if err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrOverflow) {
			t.Errorf("%v.Inc(%v, %q): error %v matches no sentinel", v, p, c.Preid, err)
		}
	}
}

func TestNodeRanges(t *testing.T) {
	d := loadNode(t)
	vs := make([]Version, len(d.RangeVersions))
	for i, s := range d.RangeVersions {
		vs[i] = MustParse(s)
	}
	skipped, checked := 0, 0
	for _, c := range d.Ranges {
		if bigNumber.MatchString(c.In) {
			skipped++
			continue
		}
		o := Options{IncludePrerelease: c.IncludePrerelease}
		if c.Loose {
			o.Dialect = NPMLoose
		}
		o = resolve(&o)
		r, err := parseRangeDrop(c.In, &o, true)
		name := c.In + " " + o.Dialect.String()
		if c.IncludePrerelease {
			name += " includePrerelease"
		}
		switch {
		case c.Out == nil && err == nil:
			t.Errorf("ParseRange(%s) = %q, node-semver rejects it", name, r)
			continue
		case c.Out != nil && err != nil:
			t.Errorf("ParseRange(%s): %v, node-semver gives %q", name, err, *c.Out)
			continue
		case c.Out == nil:
			var se *SyntaxError
			if !errors.As(err, &se) {
				t.Errorf("ParseRange(%s): %T, want *SyntaxError", name, err)
			}
			continue
		}
		checked++
		if r.String() != *c.Out {
			t.Errorf("ParseRange(%s) = %q, node-semver %q", name, r, *c.Out)
		}
		var sat strings.Builder
		for _, v := range vs {
			if r.Contains(v) {
				sat.WriteByte('1')
			} else {
				sat.WriteByte('0')
			}
		}
		if sat.String() != c.Sat {
			t.Errorf("ParseRange(%s) contains %s, node-semver %s (versions %v)", name, sat.String(), c.Sat, d.RangeVersions)
		}
		// Without the test-only drop mode, NPMLoose either agrees or
		// fails; the other dialects never drop anything.
		r2, err := ParseRange(c.In, &o)
		if err == nil && r2.String() != r.String() {
			t.Errorf("ParseRange(%s) = %q without drop, %q with", name, r2, r)
		}
		if err != nil && !c.Loose {
			t.Errorf("ParseRange(%s): %v without drop", name, err)
		}
	}
	t.Logf("%d range cases checked, %d skipped for numbers of 16 digits or more", checked, skipped)
}
