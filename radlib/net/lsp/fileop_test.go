package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A workspace edit with a file operation keeps its error through
// encoding/json. Go 1.27's decoder replaces an error from UnmarshalJSON
// that matches errors.ErrUnsupported with one of its own, which dropped
// such code actions from the list and hid the reason from Rename.
func TestFileOperationEdits(t *testing.T) {
	for _, kind := range []string{"create", "rename", "delete"} {
		edit := `{"documentChanges": [{"kind": "` + kind + `", "uri": "file:///w/b.go", "oldUri": "file:///w/a.go", "newUri": "file:///w/b.go"}]}`
		var w WorkspaceEdit
		if err := json.Unmarshal([]byte(edit), &w); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: decode: %v, want ErrUnsupported", kind, err)
		}
		var in struct{ Edit WorkspaceEdit }
		if err := json.Unmarshal([]byte(`{"edit": `+edit+`}`), &in); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: decode in a struct: %v, want ErrUnsupported", kind, err)
		}
		var a CodeAction
		if err := json.Unmarshal([]byte(`{"title": "t", "edit": `+edit+`}`), &a); err != nil || a.Disabled == "" || a.Edit != nil {
			t.Errorf("%s: code action %+v, %v; want it with Disabled set", kind, a, err)
		}
	}
}

// Rename answered with a file operation says so, and applyEdit gives the
// server the reason.
func TestFileOperationRequests(t *testing.T) {
	opt := &Options{OnApplyEdit: func(context.Context, string, *WorkspaceEdit) error {
		t.Error("OnApplyEdit called for a file operation")
		return nil
	}}
	_, s, d, _ := openDoc(t, "package a\n", opt, nil)
	edit := map[string]any{"documentChanges": []any{map[string]any{"kind": "rename", "oldUri": docURI, "newUri": "file:///w/b.go"}}}
	s.Handle("textDocument/rename", func(context.Context, json.RawMessage) (any, error) { return edit, nil })
	_, err := d.Rename(8, "b").Wait(testCtx(t))
	if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "file operations") {
		t.Errorf("rename: %v, want ErrUnsupported naming file operations", err)
	}
	var res applyResult
	if err := s.Conn.Call(testCtx(t), "workspace/applyEdit", map[string]any{"edit": edit}, &res); err != nil || res.Applied || !strings.Contains(res.FailureReason, "files") {
		t.Errorf("applyEdit: %+v, %v; want the reason", res, err)
	}
}
