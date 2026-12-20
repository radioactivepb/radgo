package spell_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/text/spell"
)

func Example() {
	d, err := spell.Open("testdata/mini.aff", "testdata/mini.dic")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Check("spelling"), d.Check("speling"))
	fmt.Println(d.Suggest("speling"))
	// Output:
	// true false
	// [spelling spell]
}

func ExampleOpenLang() {
	d, err := spell.OpenLang("en_US")
	if err != nil {
		fmt.Println("no en_US dictionary installed:", err)
		return
	}
	fmt.Println(d.Check("color"))
}

func ExampleDictionary_Misspellings() {
	d, err := spell.Open("testdata/mini.aff", "testdata/mini.dic")
	if err != nil {
		log.Fatal(err)
	}
	text := "Hello wrold, spell chekking!"
	for _, m := range d.Misspellings(text) {
		fmt.Printf("%d-%d %s %q\n", m.Start, m.End, m.Word, d.Suggest(m.Word))
	}
	// Output:
	// 6-11 wrold ["world"]
	// 19-27 chekking ["checking"]
}

func ExampleDictionary_Add() {
	d, err := spell.Open("testdata/mini.aff", "testdata/mini.dic")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.Check("radlib"))
	d.Add("radlib") // a personal word
	fmt.Println(d.Check("radlib"), d.Check("Radlib"))
	d.AddWithAffix("radui", "hello") // inflects like "hello"
	fmt.Println(d.Check("raduis"))
	d.Remove("hello")
	fmt.Println(d.Check("hello"))
	// Output:
	// false
	// true true
	// true
	// false
}
