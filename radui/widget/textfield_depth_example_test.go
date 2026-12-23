package widget_test

import (
	"fmt"
	"unicode"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

// A sign-in form: a server address with an icon and a clear button, a
// password the user can reveal, and a read-only API key to select and
// copy.
func ExampleTextField_SetClearButton() {
	server := widget.NewTextField("https://")
	server.SetLeadingIcon(icon.Link)
	server.SetClearButton(true)
	server.SetMaxLength(256)

	pass := widget.NewPasswordField("Password")
	pass.SetRevealButton(true)

	key := widget.NewTextField("")
	key.SetText("sk-0123456789")
	key.SetReadOnly(true)

	_ = widget.Form("Server", server, "Password", pass, "API key", key)
}

// A PIN field takes up to four digits: Filter drops anything else the
// user types or pastes, and the length limit cuts a paste. A program's
// Replace that would pass the limit is refused whole, never cut.
func ExampleTextField_SetMaxLength() {
	pin := widget.NewTextField("PIN")
	pin.Filter = unicode.IsDigit
	pin.SetMaxLength(4)
	pin.Replace(0, 0, "123456") // too long: refused, the text stays empty
	fmt.Printf("%q\n", pin.Text())
	pin.Replace(0, 0, "1234")
	fmt.Println(pin.Text(), pin.MaxLength())
	// Output:
	// ""
	// 1234 4
}

// A chat composer starts one line tall, grows with its text up to five
// lines, then scrolls.
func ExampleTextArea_autoGrow() {
	msg := widget.NewTextArea()
	msg.Placeholder = "Message"
	msg.Lines, msg.MaxLines = 1, 5
	msg.SetIndent("") // Tab moves the focus on
	_ = msg
}
