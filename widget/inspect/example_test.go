package inspect_test

import (
	"log"
	"os"
	"time"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/inspect"
	"git.radon.win/radon/radui-go/v2/window"
)

// An app attaches the inspector in debug runs only; Ctrl+Shift+I (or
// Cmd+Shift+I) then shows and hides it.
func ExampleAttach() {
	var root *widget.Root // the window's root, from widget.NewRoot
	if root != nil && os.Getenv("MYAPP_INSPECT") != "" {
		ins := inspect.Attach(root, nil)
		defer ins.Detach()
	}
}

// F12 instead of the default key, without the repaint flashes, and the
// panel's text logged five seconds after showing it.
func ExampleInspector_Report() {
	var root *widget.Root // the window's root
	if root == nil {
		return
	}
	ins := inspect.Attach(root, &inspect.Options{Key: window.KeyF12, Flash: -1})
	ins.Show()
	root.After(5*time.Second, func() { log.Print(ins.Report()) })
}
