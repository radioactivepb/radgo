package lsp

import (
	"context"
	"encoding/json"
	"errors"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
)

// handle answers the server's requests and notifications. The connection
// runs it for one message at a time, in arrival order.
func (c *Client) handle(ctx context.Context, req *jsonrpc.Request) (any, error) {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	switch req.Method {
	case "textDocument/publishDiagnostics":
		c.publishDiagnostics(req.Params)
	case "window/logMessage", "window/showMessage":
		var m Message
		if json.Unmarshal(req.Params, &m) == nil && c.opt.OnMessage != nil {
			m.Show = req.Method == "window/showMessage"
			c.opt.OnMessage(m)
		}
	case "window/showMessageRequest":
		var m Message
		if json.Unmarshal(req.Params, &m) == nil && c.opt.OnMessage != nil {
			m.Show = true
			c.opt.OnMessage(m)
		}
		return nil, nil // no action chosen
	case "$/progress":
		var p struct {
			Token json.RawMessage `json:"token"`
			Value Progress        `json:"value"`
		}
		if json.Unmarshal(req.Params, &p) == nil && c.opt.OnProgress != nil {
			p.Value.Token = string(p.Token)
			c.opt.OnProgress(p.Value)
		}
	case "workspace/configuration":
		var p struct {
			Items json.RawMessage `json:"items"`
		}
		type item struct {
			ScopeURI URI    `json:"scopeUri"`
			Section  string `json:"section"`
		}
		var items []item
		err := json.Unmarshal(req.Params, &p)
		if err == nil {
			items, err = decodeList[item](p.Items, c.opt.MaxItems)
		}
		if err != nil {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
		}
		out := make([]any, len(items))
		if c.opt.Settings != nil {
			for i, it := range items {
				out[i] = c.opt.Settings(it.ScopeURI, it.Section)
			}
		}
		return out, nil
	case "workspace/workspaceFolders":
		f := c.opt.WorkspaceFolders
		if f == nil && c.opt.RootURI != "" {
			f = []WorkspaceFolder{{URI: c.opt.RootURI, Name: baseName(c.opt.RootURI)}}
		}
		return f, nil
	case "workspace/semanticTokens/refresh":
		for _, d := range c.Documents() {
			if f := d.opt.OnSemanticTokensRefresh; f != nil {
				f()
			}
		}
		return nil, nil
	case "workspace/diagnostic/refresh", "workspace/inlayHint/refresh", "workspace/codeLens/refresh":
		for _, d := range c.Documents() {
			f := d.opt.OnDiagnosticsRefresh
			switch req.Method {
			case "workspace/inlayHint/refresh":
				f = d.opt.OnInlayHintRefresh
			case "workspace/codeLens/refresh":
				f = d.opt.OnCodeLensRefresh
			}
			if f != nil {
				f()
			}
		}
		return nil, nil
	case "window/workDoneProgress/create", "client/registerCapability", "client/unregisterCapability",
		"workspace/inlineValue/refresh", "workspace/foldingRange/refresh":
		return nil, nil
	case "window/showDocument":
		return map[string]bool{"success": false}, nil
	case "workspace/applyEdit":
		return c.applyEdit(ctx, req.Params), nil
	default:
		if req.IsNotification() {
			return nil, nil // $/logTrace, telemetry/event, $/setTrace and the like
		}
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "lsp: not supported: " + req.Method}
	}
	return nil, nil
}

type applyResult struct {
	Applied       bool   `json:"applied"`
	FailureReason string `json:"failureReason,omitempty"`
}

// applyEdit answers workspace/applyEdit through Options.OnApplyEdit.
func (c *Client) applyEdit(ctx context.Context, params json.RawMessage) applyResult {
	if c.opt.OnApplyEdit == nil {
		return applyResult{FailureReason: "the client does not apply edits"}
	}
	var p struct {
		Label string          `json:"label"`
		Edit  json.RawMessage `json:"edit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return applyResult{FailureReason: "lsp: " + err.Error()}
	}
	var e WorkspaceEdit
	if !isNull(p.Edit) {
		switch err := e.decode(p.Edit, c.opt.MaxItems); {
		case errors.Is(err, ErrTooLarge):
			return applyResult{FailureReason: "lsp: too many edits"}
		case err != nil:
			return applyResult{FailureReason: "lsp: " + err.Error()}
		}
	}
	if err := c.opt.OnApplyEdit(ctx, p.Label, &e); err != nil {
		return applyResult{FailureReason: err.Error()}
	}
	return applyResult{Applied: true}
}

// decodeList decodes the JSON array raw. Of one with more than limit
// elements it returns the first limit and ErrTooLarge, without decoding
// the others.
func decodeList[T any](raw json.RawMessage, limit int) ([]T, error) {
	items, err := elements(raw, limit)
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	out := make([]T, len(items))
	for i, x := range items {
		if err := json.Unmarshal(x, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, err
}

// publishDiagnostics hands diagnostics to the open document they are for,
// or else to Options.OnDiagnostics.
func (c *Client) publishDiagnostics(params json.RawMessage) {
	var p struct {
		URI         URI             `json:"uri"`
		Version     *int32          `json:"version"`
		Diagnostics json.RawMessage `json:"diagnostics"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	diags, err := decodeList[Diagnostic](p.Diagnostics, c.opt.MaxItems)
	if err != nil && !errors.Is(err, ErrTooLarge) { // too many are cut
		return
	}
	var v int32
	if p.Version != nil {
		v = *p.Version
	}
	if c.docDiagnostics(p.URI, v, p.Version != nil, diags) {
		return
	}
	if c.opt.OnDiagnostics != nil {
		c.opt.OnDiagnostics(p.URI, v, p.Version != nil, diags)
	}
}
