package updateprompt

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// pageSetup offers a release with no download, as update.Forge finds
// it, with a stand-in for the browser that returns what fail holds.
func pageSetup(t *testing.T, page string, fail *error, opt *Options) (*widgettest.Harness, *Flow, *[]string) {
	t.Helper()
	var opened []string
	done := make(chan struct{}, 8)
	old := openURL
	openURL = func(_ context.Context, u string) error {
		defer func() { done <- struct{}{} }()
		opened = append(opened, u)
		return *fail
	}
	t.Cleanup(func() { openURL = old })
	content := widget.Column()
	h := widgettest.New(t, content, nil)
	f := New(h.Root(), &update.Release{Manifest: update.Manifest{Version: "1.4.0", Page: page}}, opt)
	content.Add(widget.NewLabel("content"))
	content.Add(f.Banner())
	h.Frame()
	return h, f, &opened
}

func TestPromptPageDialog(t *testing.T) {
	var fail error
	later := 0
	h, f, opened := pageSetup(t, "https://example.org/v1.4.0", &fail, &Options{OnLater: func() { later++ }})
	f.ShowDialog()
	h.Frame()
	if len(h.FindAll(a11y.RoleButton, "Install")) != 0 {
		t.Error("Install offered for a release with no download")
	}
	h.Press(window.KeyEnter, 0) // the page button is the default
	promptWait(t, h, f, Dismissed)
	if len(*opened) != 1 || (*opened)[0] != "https://example.org/v1.4.0" || later != 1 || promptDialogShowing(h) {
		t.Fatalf("opened %q, later %d, dialog %v", *opened, later, promptDialogShowing(h))
	}
}

func TestPromptPageBannerFails(t *testing.T) {
	fail := errors.New("no browser")
	h, f, opened := pageSetup(t, "https://example.org/v1.4.0", &fail, nil)
	h.Find(a11y.RoleButton, "Open release page").Click()
	promptWait(t, h, f, Failed)
	if m := f.Message(); !strings.HasPrefix(m, "The release page could not be opened: ") || !strings.Contains(m, "no browser") {
		t.Errorf("message %q", m)
	}
	fail = nil
	h.Find(a11y.RoleButton, "Retry").Click()
	promptWait(t, h, f, Dismissed)
	if len(*opened) != 2 {
		t.Errorf("opened %q", *opened)
	}
}

func TestPromptPageOnlyHTTPS(t *testing.T) {
	var fail error
	for _, page := range []string{"", "http://example.org/", "file:///bin/sh", "example.org"} {
		h, _, opened := pageSetup(t, page, &fail, nil)
		if len(h.FindAll(a11y.RoleButton, "Open release page")) != 0 || len(h.FindAll(a11y.RoleButton, "Install")) != 1 {
			t.Errorf("page %q offered", page)
		}
		if len(*opened) != 0 {
			t.Errorf("page %q opened", page)
		}
	}
}
