package collate_test

import (
	"fmt"
	"sort"

	"git.radon.win/radon/radgo/radlib/intl/collate"
)

// New builds a Collator for a locale; Compare orders strings the way that
// language's readers expect. Swedish sorts ä after z, German with a.
func Example() {
	words := []string{"zebra", "äpple", "apple", "Zoo"}
	for _, tag := range []string{"de", "sv"} {
		c, err := collate.New([]string{tag}, collate.Options{})
		if err != nil {
			panic(err)
		}
		s := append([]string(nil), words...)
		sort.Slice(s, func(i, j int) bool { return c.Compare(s[i], s[j]) < 0 })
		fmt.Println(tag, s)
	}

	// Strength Base ignores case and accents.
	base, _ := collate.New([]string{"en"}, collate.Options{Sensitivity: "base"})
	fmt.Println(base.Compare("resume", "Résumé"))
	// Output:
	// de [apple äpple zebra Zoo]
	// sv [apple zebra Zoo äpple]
	// 0
}
