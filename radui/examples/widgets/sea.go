package main

import "git.radon.win/radon/radgo/radui/widget"

// seaParagraphs are short texts in Thai, Lao, Khmer and Myanmar, which
// put no spaces between words. Each wraps at word boundaries that
// radlib/unicode/linebreak/dict finds (smoke list item for radgo #10).
var seaParagraphs = []string{
	// Thai: Thai is a tonal language written without spaces between words...
	"ภาษาไทยเป็นภาษาที่มีระดับเสียงของคำแน่นอนหรือวรรณยุกต์เช่นเดียวกับภาษาจีน และออกเสียงแยกคำต่อคำ ภาษาไทยเขียนโดยไม่เว้นวรรคระหว่างคำ จึงต้องใช้พจนานุกรมเพื่อหาตำแหน่งที่ตัดบรรทัดได้",
	// Lao: Lao is the official language of the Lao People's Democratic Republic...
	"ພາສາລາວເປັນພາສາທາງການຂອງສາທາລະນະລັດປະຊາທິປະໄຕປະຊາຊົນລາວ ພາສາລາວຂຽນໂດຍບໍ່ມີຍະຫວ່າງລະຫວ່າງຄຳ ຄືກັນກັບພາສາໄທ",
	// Khmer: Khmer is the native language of the Khmer people and the official language of Cambodia...
	"ភាសាខ្មែរគឺជាភាសាកំណើតរបស់ជនជាតិខ្មែរនិងជាភាសាផ្លូវការរបស់ប្រទេសកម្ពុជា។ ភាសាខ្មែរសរសេរដោយមិនដកឃ្លារវាងពាក្យ",
	// Myanmar: Burmese is the official language of Myanmar...
	"မြန်မာဘာသာစကားသည်မြန်မာနိုင်ငံ၏ရုံးသုံးဘာသာစကားဖြစ်သည်။ မြန်မာစာကိုစကားလုံးများကြားတွင်နေရာလွတ်မထားဘဲရေးသားသည်။",
}

// seaPage shows the paragraphs as wrapping labels and in a text area
// with soft wrap, to check by eye that lines end between words.
func seaPage() widget.Widget {
	kids := []widget.Widget{
		widget.NewHeading("Thai, Lao, Khmer and Myanmar"),
		widget.NewParagraph("Resize the window: each paragraph should wrap between words, with no line wider than the window and no vowel sign or tone mark starting a line."),
	}
	for _, p := range seaParagraphs {
		kids = append(kids, widget.NewParagraph(p))
	}
	area := widget.NewTextArea()
	area.SetLabel("Soft-wrapped text")
	area.SetText(seaParagraphs[0])
	kids = append(kids, area)
	col := widget.Column(kids...).WithGap(12)
	return widget.NewScrollView(widget.Padded(widget.Pad(16), col))
}
