package semver_test

import (
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radlib-go/v2/internal/sketch/text/semver"
)

// The examples have no "// Output:" lines while the package is a sketch;
// they compile but are not run.

// Example is the quick start of the package documentation.
func Example() {
	v := semver.MustParse("1.4.0-rc.1+build.7")
	fmt.Println(v.Major(), v.Minor(), v.Patch(), v.Prerelease(), v.Build())
	fmt.Println(v.Less(semver.MustParse("1.4.0")))

	t, err := semver.ParseWith("v1.4", &semver.Options{Dialect: semver.GoModule})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(t, t.Tag())

	r := semver.MustParseRange("^1.2.3 || >=2.5.0 <3")
	fmt.Println(r.Contains(semver.MustParse("1.9.0")), r.Contains(semver.MustParse("2.0.0")))

	next, err := v.Inc(semver.Minor, "")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(next)
	// Would print:
	// 1 4 0 rc.1 build.7
	// true
	// 1.4.0 v1.4.0
	// true false
	// 1.4.0
}

func ExampleParse() {
	v, err := semver.Parse("1.4.0-rc.1+build.7")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(v.Major(), v.Minor(), v.Patch(), v.Prerelease(), v.Build())
	fmt.Println(v)
	// Would print:
	// 1 4 0 rc.1 build.7
	// 1.4.0-rc.1+build.7
}

func ExampleParse_errors() {
	for _, s := range []string{"1.2", "v1.2.3", "01.2.3", "1.2.3-", "18446744073709551616.0.0"} {
		_, err := semver.Parse(s)
		var se *semver.SyntaxError
		if errors.As(err, &se) {
			fmt.Printf("%-26q %v overflow=%v\n", s, se.Msg, errors.Is(err, semver.ErrOverflow))
		}
	}
	// Would print (messages not final):
	// "1.2"                      missing patch version overflow=false
	// "v1.2.3"                   unexpected "v" overflow=false
	// "01.2.3"                   leading zero in major version overflow=false
	// "1.2.3-"                   empty pre-release identifier overflow=false
	// "18446744073709551616.0.0" major version overflows uint64 overflow=true
}

func ExampleCompareBuild() {
	vs := []semver.Version{
		semver.MustParse("1.0.0+b"),
		semver.MustParse("1.0.0"),
		semver.MustParse("1.0.0+a"),
	}
	semver.Sort(vs)
	fmt.Println(vs, vs[1].Equal(vs[2]), vs[1] == vs[2])
	// Would print:
	// [1.0.0 1.0.0+a 1.0.0+b] true false
}

func ExampleParseWith() {
	// A Go module version or git tag.
	v, err := semver.ParseWith("v1.2", &semver.Options{Dialect: semver.GoModule})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(v, v.Tag())
	// Would print:
	// 1.2.0 v1.2.0
}

func ExampleCompare() {
	vs := []semver.Version{
		semver.MustParse("1.0.0"),
		semver.MustParse("1.0.0-beta.11"),
		semver.MustParse("1.0.0-alpha"),
		semver.MustParse("1.0.0-beta.2"),
		semver.MustParse("1.0.0-alpha.1"),
	}
	slices.SortFunc(vs, semver.Compare)
	fmt.Println(vs)
	// Would print:
	// [1.0.0-alpha 1.0.0-alpha.1 1.0.0-beta.2 1.0.0-beta.11 1.0.0]
}

func ExampleVersion_Inc() {
	v := semver.MustParse("1.2.3")
	next, _ := v.Inc(semver.PreMinor, "rc")
	fmt.Println(next)
	next, _ = next.Inc(semver.Prerelease, "rc")
	fmt.Println(next)
	next, _ = next.Inc(semver.Minor, "")
	fmt.Println(next)
	// Would print:
	// 1.3.0-rc.0
	// 1.3.0-rc.1
	// 1.3.0
}

func ExampleParseRange() {
	r, err := semver.ParseRange("^1.2.3 || >=2.5.0 <3", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(r)
	for _, s := range []string{"1.9.0", "2.0.0", "2.5.1", "1.3.0-rc.1"} {
		fmt.Println(s, r.Contains(semver.MustParse(s)))
	}
	// Would print:
	// >=1.2.3 <2.0.0-0||>=2.5.0 <3.0.0-0
	// 1.9.0 true
	// 2.0.0 false
	// 2.5.1 true
	// 1.3.0-rc.1 false
}

func ExampleRange_MaxSatisfying() {
	r := semver.MustParseRange("~1.4")
	available := []semver.Version{
		semver.MustParse("1.3.9"),
		semver.MustParse("1.4.2"),
		semver.MustParse("1.4.10"),
		semver.MustParse("1.5.0-rc.1"),
	}
	if v, ok := r.MaxSatisfying(available); ok {
		fmt.Println(v)
	}
	// Would print:
	// 1.4.10
}
