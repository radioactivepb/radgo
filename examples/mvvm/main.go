// Command mvvm is a sign-up form built as model, view-model and view
// on radui's Values, bindings and Actions. docs/mvvm.md walks through
// it.
package main

import (
	"context"
	"log"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

func main() {
	vm := NewSignUpVM(&Accounts{})
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Sign up", Width: 420, Height: 320},
	}, func(*widget.Root) widget.Widget {
		w, _ := newView(vm) // the view lives as long as the app
		return w
	})
	if err != nil {
		log.Fatal(err)
	}
}
