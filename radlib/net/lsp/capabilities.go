package lsp

import (
	"encoding/json"
	"slices"
)

// TextDocumentSyncKind is how the server wants document changes sent.
type TextDocumentSyncKind int

// Sync kinds.
const (
	SyncNone        TextDocumentSyncKind = 0
	SyncFull        TextDocumentSyncKind = 1
	SyncIncremental TextDocumentSyncKind = 2
)

// ServerCapabilities is the part of the server's initialize answer the
// client uses. Raw holds the whole capabilities object for the rest.
type ServerCapabilities struct {
	PositionEncoding string
	// OpenClose says the server wants didOpen and didClose.
	OpenClose bool
	// Change is how document changes are sent.
	Change TextDocumentSyncKind
	// Save says the server wants didSave; SaveText that it wants the
	// text with it.
	Save, SaveText bool

	Completion                bool
	CompletionTriggers        []string
	CompletionResolve         bool
	Hover                     bool
	SignatureHelp             bool
	SignatureTriggers         []string
	SignatureRetriggers       []string
	Definition                bool
	Declaration               bool
	TypeDefinition            bool
	Implementation            bool
	References                bool
	Rename                    bool
	PrepareRename             bool
	Formatting                bool
	RangeFormatting           bool
	CodeAction                bool
	CodeActionKinds           []string
	CodeActionResolve         bool
	ExecuteCommands           []string
	WorkspaceFoldersSupported bool

	// SemanticTokens says the server answers Document.SemanticTokens,
	// SemanticTokensDelta that it can answer with only what changed, and
	// SemanticTokensRange that it answers Document.SemanticTokensRange.
	// A server may have any of them without the others, but for delta,
	// which needs the first.
	//
	// Experimental: new in 0.4.
	SemanticTokens, SemanticTokensDelta, SemanticTokensRange bool
	// SemanticTokenTypes and SemanticTokenModifiers are the names the
	// server's tokens can have (its legend), at most 1000 types and 32
	// modifiers. Names of more than 100 bytes are empty.
	//
	// Experimental: new in 0.4.
	SemanticTokenTypes, SemanticTokenModifiers []string

	// PullDiagnostics says the server answers Document.PullDiagnostics,
	// InlayHint that it answers Document.InlayHints, FoldingRange
	// Document.FoldingRanges, CodeLens Document.CodeLenses,
	// DocumentSymbol Document.Symbols and WorkspaceSymbol
	// Client.WorkspaceSymbols. InlayHintResolve, CodeLensResolve and
	// WorkspaceSymbolResolve say it fills in the rest of one when asked.
	//
	// Experimental: new in 0.6.
	PullDiagnostics, InlayHint, InlayHintResolve bool
	// Experimental: new in 0.6.
	FoldingRange, CodeLens, CodeLensResolve bool
	// Experimental: new in 0.6.
	DocumentSymbol, WorkspaceSymbol, WorkspaceSymbolResolve bool

	Raw json.RawMessage

	diagnosticID string // DiagnosticOptions.identifier
}

// provider is a capability that is a boolean or an options object; any
// object (even empty) means true.
type provider struct {
	on  bool
	raw json.RawMessage
}

func (p *provider) UnmarshalJSON(b []byte) error {
	if isNull(b) {
		return nil
	}
	var v bool
	if json.Unmarshal(b, &v) == nil {
		p.on = v
		return nil
	}
	p.on, p.raw = true, append(json.RawMessage(nil), b...)
	return nil
}

// decode fills v from the options object, if there is one.
func (p provider) decode(v any) {
	if p.raw != nil {
		json.Unmarshal(p.raw, v) // a malformed options object is ignored
	}
}

// field decodes m[key] into a T; ok is false when it is missing, null or
// does not decode.
func field[T any](m map[string]json.RawMessage, key string) (v T, ok bool) {
	raw, found := m[key]
	if !found || isNull(raw) {
		return v, false
	}
	if json.Unmarshal(raw, &v) != nil {
		var zero T
		return zero, false
	}
	return v, true
}

// decodeCapabilities reads the capabilities object of an initialize
// result. Unknown or malformed parts are left at their zero values.
func decodeCapabilities(raw json.RawMessage) *ServerCapabilities {
	var m map[string]json.RawMessage
	json.Unmarshal(raw, &m) // not an object: no capabilities
	c := &ServerCapabilities{Raw: raw, PositionEncoding: "utf-16"}
	if e, ok := field[string](m, "positionEncoding"); ok && e != "" {
		c.PositionEncoding = e
	}
	if kind, ok := field[int](m, "textDocumentSync"); ok {
		c.OpenClose, c.Change = kind != 0, TextDocumentSyncKind(kind)
	} else if s, ok := field[struct {
		OpenClose bool     `json:"openClose"`
		Change    int      `json:"change"`
		Save      provider `json:"save"`
	}](m, "textDocumentSync"); ok {
		c.OpenClose, c.Change, c.Save = s.OpenClose, TextDocumentSyncKind(s.Change), s.Save.on
		var o struct {
			IncludeText bool `json:"includeText"`
		}
		s.Save.decode(&o)
		c.SaveText = o.IncludeText
	}
	if c.Change < SyncNone || c.Change > SyncIncremental {
		c.Change = SyncFull
	}
	if p, ok := field[struct {
		TriggerCharacters []string `json:"triggerCharacters"`
		ResolveProvider   bool     `json:"resolveProvider"`
	}](m, "completionProvider"); ok {
		c.Completion, c.CompletionTriggers, c.CompletionResolve = true, p.TriggerCharacters, p.ResolveProvider
	}
	if p, ok := field[struct {
		TriggerCharacters   []string `json:"triggerCharacters"`
		RetriggerCharacters []string `json:"retriggerCharacters"`
	}](m, "signatureHelpProvider"); ok {
		c.SignatureHelp, c.SignatureTriggers, c.SignatureRetriggers = true, p.TriggerCharacters, p.RetriggerCharacters
	}
	on := func(key string) provider {
		p, _ := field[provider](m, key)
		return p
	}
	c.Hover = on("hoverProvider").on
	c.Definition = on("definitionProvider").on
	c.Declaration = on("declarationProvider").on
	c.TypeDefinition = on("typeDefinitionProvider").on
	c.Implementation = on("implementationProvider").on
	c.References = on("referencesProvider").on
	rename := on("renameProvider")
	c.Rename = rename.on
	var ro struct {
		PrepareProvider bool `json:"prepareProvider"`
	}
	rename.decode(&ro)
	c.PrepareRename = ro.PrepareProvider
	c.Formatting = on("documentFormattingProvider").on
	c.RangeFormatting = on("documentRangeFormattingProvider").on
	ca := on("codeActionProvider")
	c.CodeAction = ca.on
	var co struct {
		CodeActionKinds []string `json:"codeActionKinds"`
		ResolveProvider bool     `json:"resolveProvider"`
	}
	ca.decode(&co)
	c.CodeActionKinds, c.CodeActionResolve = co.CodeActionKinds, co.ResolveProvider
	if p, ok := field[struct {
		Commands []string `json:"commands"`
	}](m, "executeCommandProvider"); ok {
		c.ExecuteCommands = p.Commands
	}
	if p, ok := field[struct {
		Legend json.RawMessage `json:"legend"`
		Range  provider        `json:"range"`
		Full   provider        `json:"full"`
	}](m, "semanticTokensProvider"); ok {
		var l map[string]json.RawMessage
		json.Unmarshal(p.Legend, &l) // no legend: no token has a name
		c.SemanticTokenTypes = legendNames(l, "tokenTypes", maxLegendTypes)
		c.SemanticTokenModifiers = legendNames(l, "tokenModifiers", maxLegendModifiers)
		var fo struct {
			Delta bool `json:"delta"`
		}
		p.Full.decode(&fo)
		c.SemanticTokens, c.SemanticTokensDelta, c.SemanticTokensRange = p.Full.on, fo.Delta, p.Range.on
	}
	var resolve struct {
		ResolveProvider bool `json:"resolveProvider"`
	}
	resolves := func(p provider) bool {
		resolve.ResolveProvider = false
		p.decode(&resolve)
		return p.on && resolve.ResolveProvider
	}
	diag := on("diagnosticProvider")
	var do struct {
		Identifier string `json:"identifier"`
	}
	diag.decode(&do)
	c.PullDiagnostics, c.diagnosticID = diag.on, do.Identifier
	hint := on("inlayHintProvider")
	c.InlayHint, c.InlayHintResolve = hint.on, resolves(hint)
	lens := on("codeLensProvider")
	c.CodeLens, c.CodeLensResolve = lens.on, resolves(lens)
	c.FoldingRange = on("foldingRangeProvider").on
	c.DocumentSymbol = on("documentSymbolProvider").on
	sym := on("workspaceSymbolProvider")
	c.WorkspaceSymbol, c.WorkspaceSymbolResolve = sym.on, resolves(sym)
	if ws, ok := field[struct {
		WorkspaceFolders struct {
			Supported bool `json:"supported"`
		} `json:"workspaceFolders"`
	}](m, "workspace"); ok {
		c.WorkspaceFoldersSupported = ws.WorkspaceFolders.Supported
	}
	return c
}

// Limits of a semantic tokens legend. Every token names its type and
// modifiers, so a long legend would cost much more than its own size. A
// token has 32 bits for its modifiers.
const (
	maxLegendTypes     = 1000
	maxLegendModifiers = 32
	maxLegendName      = 100
)

// legendNames returns a legend's names under key: the first most of them,
// with "" for a name that is too long.
func legendNames(legend map[string]json.RawMessage, key string, most int) []string {
	names, _ := field[[]string](legend, key)
	names = slices.Clone(names[:min(len(names), most)])
	for i, n := range names {
		if len(n) > maxLegendName {
			names[i] = ""
		}
	}
	return names
}

// capabilitiesFor returns what the client tells the server it supports.
// Pull diagnostics are told only when asked for: a server may then stop
// sending diagnostics on its own.
func capabilitiesFor(o *Options) json.RawMessage {
	if !o.PullDiagnostics {
		return json.RawMessage(clientCapabilities)
	}
	var m map[string]map[string]any
	json.Unmarshal([]byte(clientCapabilities), &m) // a constant: a test decodes it
	m["textDocument"]["diagnostic"] = map[string]any{"relatedDocumentSupport": false}
	m["workspace"]["diagnostics"] = map[string]any{"refreshSupport": true}
	b, _ := json.Marshal(m)
	return b
}

// clientCapabilities is what the client tells the server it supports
// (LSP 3.17). Positions are UTF-16 only; completion has no snippets;
// workspace edits have no resource operations; nothing is dynamically
// registered.
const clientCapabilities = `{
 "general": {"positionEncodings": ["utf-16"]},
 "workspace": {
  "applyEdit": true,
  "workspaceEdit": {"documentChanges": true, "resourceOperations": [], "failureHandling": "abort"},
  "didChangeConfiguration": {},
  "executeCommand": {},
  "workspaceFolders": true,
  "configuration": true,
  "semanticTokens": {"refreshSupport": true},
  "symbol": {
   "symbolKind": {"valueSet": [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26]},
   "tagSupport": {"valueSet": [1]},
   "resolveSupport": {"properties": ["location.range"]}
  },
  "inlayHint": {"refreshSupport": true},
  "codeLens": {"refreshSupport": true},
  "foldingRange": {"refreshSupport": true}
 },
 "textDocument": {
  "synchronization": {"didSave": true},
  "completion": {
   "completionItem": {
    "snippetSupport": false,
    "documentationFormat": ["markdown", "plaintext"],
    "deprecatedSupport": true,
    "labelDetailsSupport": true,
    "resolveSupport": {"properties": ["additionalTextEdits", "documentation", "detail"]}
   },
   "contextSupport": true
  },
  "hover": {"contentFormat": ["markdown", "plaintext"]},
  "signatureHelp": {
   "signatureInformation": {
    "documentationFormat": ["markdown", "plaintext"],
    "parameterInformation": {"labelOffsetSupport": true},
    "activeParameterSupport": true
   },
   "contextSupport": true
  },
  "declaration": {"linkSupport": true},
  "definition": {"linkSupport": true},
  "typeDefinition": {"linkSupport": true},
  "implementation": {"linkSupport": true},
  "references": {},
  "codeAction": {
   "codeActionLiteralSupport": {"codeActionKind": {"valueSet": ["", "quickfix", "refactor", "refactor.extract", "refactor.inline", "refactor.rewrite", "source", "source.organizeImports", "source.fixAll"]}},
   "isPreferredSupport": true,
   "disabledSupport": true,
   "dataSupport": true,
   "resolveSupport": {"properties": ["edit"]}
  },
  "formatting": {},
  "rangeFormatting": {},
  "rename": {"prepareSupport": true},
  "documentSymbol": {
   "symbolKind": {"valueSet": [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26]},
   "hierarchicalDocumentSymbolSupport": true,
   "tagSupport": {"valueSet": [1]}
  },
  "inlayHint": {"resolveSupport": {"properties": ["tooltip", "textEdits", "label.tooltip", "label.location", "label.command"]}},
  "foldingRange": {"foldingRangeKind": {"valueSet": ["comment", "imports", "region"]}, "foldingRange": {"collapsedText": true}},
  "codeLens": {},
  "publishDiagnostics": {"versionSupport": true, "tagSupport": {"valueSet": [1, 2]}},
  "semanticTokens": {
   "requests": {"range": true, "full": {"delta": true}},
   "tokenTypes": ["namespace", "type", "class", "enum", "interface", "struct", "typeParameter", "parameter", "variable", "property", "enumMember", "event", "function", "method", "macro", "keyword", "modifier", "comment", "string", "number", "regexp", "operator", "decorator", "label"],
   "tokenModifiers": ["declaration", "definition", "readonly", "static", "deprecated", "abstract", "async", "modification", "documentation", "defaultLibrary"],
   "formats": ["relative"],
   "overlappingTokenSupport": false,
   "multilineTokenSupport": false,
   "augmentsSyntaxTokens": true
  }
 },
 "window": {"workDoneProgress": true, "showDocument": {"support": false}}
}`
