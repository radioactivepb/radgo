package lsp

import (
	"context"
	"encoding/json"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
)

// handle answers the server's requests and notifications. The connection
// runs it for one message at a time, in arrival order.
func (c *Client) handle(ctx context.Context, req *jsonrpc.Request) (any, error) {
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
			Items []struct {
				ScopeURI URI    `json:"scopeUri"`
				Section  string `json:"section"`
			} `json:"items"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
		}
		if len(p.Items) > c.opt.MaxItems {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "too many items"}
		}
		out := make([]any, len(p.Items))
		if c.opt.Settings != nil {
			for i, it := range p.Items {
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
		c.refresh(func(o *DocumentOptions) func() { return o.OnSemanticTokensRefresh })
		return nil, nil
	case "workspace/diagnostic/refresh":
		c.refresh(func(o *DocumentOptions) func() { return o.OnDiagnosticsRefresh })
		return nil, nil
	case "workspace/inlayHint/refresh":
		c.refresh(func(o *DocumentOptions) func() { return o.OnInlayHintsRefresh })
		return nil, nil
	case "workspace/codeLens/refresh":
		c.refresh(func(o *DocumentOptions) func() { return o.OnCodeLensRefresh })
		return nil, nil
	case "workspace/foldingRange/refresh":
		c.refresh(func(o *DocumentOptions) func() { return o.OnFoldingRangesRefresh })
		return nil, nil
	case "window/workDoneProgress/create", "client/registerCapability", "client/unregisterCapability",
		"workspace/inlineValue/refresh":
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

// refresh runs, for every open document, the callback that pick takes
// from its options.
func (c *Client) refresh(pick func(*DocumentOptions) func()) {
	for _, d := range c.Documents() {
		if f := pick(&d.opt); f != nil {
			f()
		}
	}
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
		Label string        `json:"label"`
		Edit  WorkspaceEdit `json:"edit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return applyResult{FailureReason: "lsp: " + err.Error()}
	}
	n := 0
	for _, es := range p.Edit.Changes {
		n += len(es)
	}
	if n > c.opt.MaxItems {
		return applyResult{FailureReason: "lsp: too many edits"}
	}
	if err := c.opt.OnApplyEdit(ctx, p.Label, &p.Edit); err != nil {
		return applyResult{FailureReason: err.Error()}
	}
	return applyResult{Applied: true}
}

// publishDiagnostics hands diagnostics to the open document they are for,
// or else to Options.OnDiagnostics.
func (c *Client) publishDiagnostics(params json.RawMessage) {
	var p struct {
		URI         URI          `json:"uri"`
		Version     *int32       `json:"version"`
		Diagnostics []Diagnostic `json:"diagnostics"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if len(p.Diagnostics) > c.opt.MaxItems {
		p.Diagnostics = p.Diagnostics[:c.opt.MaxItems]
	}
	var v int32
	if p.Version != nil {
		v = *p.Version
	}
	if c.docDiagnostics(p.URI, v, p.Version != nil, p.Diagnostics) {
		return
	}
	if c.opt.OnDiagnostics != nil {
		c.opt.OnDiagnostics(p.URI, v, p.Version != nil, p.Diagnostics)
	}
}
