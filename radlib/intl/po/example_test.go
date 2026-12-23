package po_test

import (
	"bytes"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radlib/intl/po"
)

const examplePO = `msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=3; plural=(n==1 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);\n"

msgid "Hello, {name}!"
msgstr "Cześć, {name}!"

msgctxt "menu"
msgid "Open"
msgstr "Otwórz"

msgid "{count} file"
msgid_plural "{count} files"
msgstr[0] "# plik"
msgstr[1] "# pliki"
msgstr[2] "# plików"
`

// A PO file loaded into an intl/message catalog: the plural entry is
// selected by Polish CLDR rules, and the context is part of the key.
func Example() {
	f, err := po.ReadPO(strings.NewReader(examplePO), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	cat, _ := message.NewCatalog("en")
	if err := f.AddTo(cat, "pl", nil); err != nil {
		fmt.Println(err)
		return
	}
	p := cat.Printer("pl")
	fmt.Println(p.T("Hello, {name}!", message.Args{"name": "Ala"}))
	fmt.Println(p.T(po.Key("menu", "Open"), nil))
	for _, n := range []int{1, 3, 5, 22} {
		fmt.Println(p.T("{count} file", message.Args{"count": n}))
	}
	// Output:
	// Cześć, Ala!
	// Otwórz
	// 1 plik
	// 3 pliki
	// 5 plików
	// 22 pliki
}

// ParsePluralForms evaluates a Plural-Forms header as gettext does.
func ExampleParsePluralForms() {
	pf, err := po.ParsePluralForms("nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, n := range []uint64{1, 2, 5, 11, 21} {
		fmt.Print(pf.Index(n), " ")
	}
	fmt.Println()
	// Output: 0 1 2 2 0
}

// A File built in code, written as PO and compiled to MO.
func ExampleFile_WriteMO() {
	f := &po.File{
		Header: po.Entry{Str: []string{"Content-Type: text/plain; charset=UTF-8\nLanguage: de\n"}},
		Entries: []*po.Entry{
			{References: []string{"main.go:10"}, ID: "Quit", Str: []string{"Beenden"}},
			{Flags: []string{"fuzzy"}, ID: "Save", Str: []string{"Sichern"}},
		},
	}
	var text bytes.Buffer
	f.WritePO(&text)
	fmt.Print(text.String())

	var bin bytes.Buffer
	f.WriteMO(&bin)
	mo, err := po.ReadMO(&bin, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("in the mo file:", len(mo.Entries), mo.Entries[0].ID, mo.HeaderField("Language"))
	// Output:
	// msgid ""
	// msgstr ""
	// "Content-Type: text/plain; charset=UTF-8\n"
	// "Language: de\n"
	//
	// #: main.go:10
	// msgid "Quit"
	// msgstr "Beenden"
	//
	// #, fuzzy
	// msgid "Save"
	// msgstr "Sichern"
	// in the mo file: 1 Quit de
}
