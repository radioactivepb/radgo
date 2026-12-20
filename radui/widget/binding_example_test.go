package widget_test

import (
	"fmt"
	"strconv"
	"sync"

	"git.radon.win/radon/radgo/radui/widget"
)

// A settings struct of Values drives a form: the switch and the menu's
// checkable action both show Settings.Wrap, a change made by either
// reaches the other, and the app's own logic subscribes to the Value
// instead of to the widgets.
func ExampleValue() {
	type Settings struct {
		Wrap *widget.Value[bool]
		Font *widget.Value[string]
	}
	s := Settings{Wrap: widget.NewValue(false), Font: widget.NewValue("Mono")}

	wrapSwitch := widget.NewSwitch("Word wrap", nil)
	defer wrapSwitch.BindOn(s.Wrap)()
	wrapAction := widget.NewAction("view.wrap", "Word Wrap", nil)
	wrapAction.SetCheckable(true)
	defer wrapAction.BindChecked(s.Wrap)()
	font := widget.NewTextField("Font")
	defer font.BindText(s.Font)()

	s.Wrap.Subscribe(func(on bool) { fmt.Println("wrap is now", on) })

	wrapAction.Run() // what choosing the menu item does
	fmt.Println("switch:", wrapSwitch.On())

	s.Wrap.Set(false) // the program changes the setting
	fmt.Println("switch:", wrapSwitch.On(), "action:", wrapAction.Checked())
	fmt.Println("font field:", font.Text())
	// Output:
	// wrap is now true
	// switch: true
	// wrap is now false
	// switch: false action: false
	// font field: Mono
}

// Bind connects a Value to any widget with an On... callback and a
// setter, and to views that only show a value.
func ExampleBind() {
	unread := widget.NewValue(3)
	badge := widget.NewLabel("")
	_, unbindLabel := widget.Bind(unread, func(n int) { badge.SetText(strconv.Itoa(n) + " unread") })
	defer unbindLabel()

	open := widget.NewValue(false)
	more := widget.NewExpander("More", widget.NewLabel("details"))
	edited, unbind := widget.Bind(open, more.SetExpanded)
	more.OnToggle = edited
	defer unbind()

	unread.Set(4)
	more.Toggle() // as a click on the header does
	fmt.Println(badge.Text(), open.Get())
	open.Set(false)
	fmt.Println(more.Expanded())
	// Output:
	// 4 unread true
	// false
}

// chanPoster runs posted functions where its channel is drained; a
// Root's Post does the same at the Root's next Frame.
type chanPoster chan func()

func (p chanPoster) Post(fn func()) { p <- fn }

// A worker reports progress from its own goroutine with PostSet. The
// updates wait for the UI goroutine, and those that pile up while it
// is busy are folded into one.
func ExampleValue_PostSet() {
	ui := make(chanPoster, 16) // in an app: the *widget.Root
	progress := widget.NewValue(0)
	calls := 0
	progress.Subscribe(func(int) { calls++ })

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 100; i++ {
			progress.PostSet(ui, i)
		}
	}()
	wg.Wait()

	// The UI goroutine's loop runs what was posted.
	for len(ui) > 0 {
		(<-ui)()
	}
	fmt.Println(progress.Get(), "after", calls, "update")
	// Output: 100 after 1 update
}
