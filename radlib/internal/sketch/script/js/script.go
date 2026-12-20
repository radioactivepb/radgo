package js

// CompileOptions configure CompileScript and CompileModule. The zero value
// is valid.
type CompileOptions struct {
	// Name identifies the source in stack traces and errors (a URL in a
	// browser).
	Name string
	// Line and Column are the 1-based position of the first source
	// character in its document (an inline <script>); 0 means 1. Column
	// counts UTF-16 code units, as browsers report it.
	Line, Column int
	// MaxSourceBytes (bytes of src) and MaxDepth (nesting levels) are
	// passed to the parser; 0 means the
	// parser's defaults (parser.DefaultMaxSourceBytes,
	// parser.DefaultMaxDepth).
	MaxSourceBytes int
	MaxDepth       int
}

// Script is a compiled classic script: realm-independent bytecode. It is
// immutable and safe for concurrent use, so one Script can run in many
// realms and agents (a browser's script cache). The zero Script is not
// usable.
type Script struct {
	_ [0]func()
}

// CompileScript parses and compiles src (WTF-8) as a Script. It does not
// need an agent and may be called from any goroutine. Errors are a
// *parser.SyntaxError or a *parser.LimitError.
func CompileScript(src string, opts CompileOptions) (*Script, error) { panic("unimplemented") }

// Name returns CompileOptions.Name.
func (s *Script) Name() string { panic("unimplemented") }

// ModuleSource is a compiled module (the realm-independent part of a
// Source Text Module Record: code, import and export entries). Immutable
// and safe for concurrent use.
type ModuleSource struct {
	_ [0]func()
}

// CompileModule parses and compiles src as module code. As CompileScript.
func CompileModule(src string, opts CompileOptions) (*ModuleSource, error) {
	panic("unimplemented")
}

// Requests returns the module's static requests ([[RequestedModules]])
// in source order, so a host can prefetch before linking.
func (m *ModuleSource) Requests() []ModuleSpecifier { panic("unimplemented") }

// ModuleSpecifier is a ModuleRequest Record: a specifier and its import
// attributes, sorted by key.
type ModuleSpecifier struct {
	Specifier  string
	Attributes []ImportAttribute
}

// ImportAttribute is one with { key: "value" } entry.
type ImportAttribute struct {
	Key, Value string
}

// ModuleStatus is a module record's [[Status]].
type ModuleStatus uint8

// Module statuses. Synthetic modules go straight from New to Linked to
// Evaluated.
const (
	ModuleNew ModuleStatus = iota
	ModuleUnlinked
	ModuleLinking
	ModuleLinked
	ModuleEvaluating
	ModuleEvaluatingAsync
	ModuleEvaluated
)

// Module is a Module Record in a realm: a Source Text Module Record, a
// synthetic module, or a JSON module. It belongs to the realm's agent and
// follows the agent rule. A module lives while its realm's module graph or
// the host's module map references it; the engine keeps every module it
// loaded for a referrer ([[LoadedModules]]), so a host map is needed only
// to share one module between referrers (HTML's module map). The zero
// Module is not usable.
type Module struct {
	_ [0]func()
}

// NewModule returns a Source Text Module Record for src in r
// (ParseModule without the parse). hostDefined becomes [[HostDefined]].
func (r *Realm) NewModule(src *ModuleSource, hostDefined any) *Module { panic("unimplemented") }

// NewSyntheticModule returns a Synthetic Module Record with the given
// export names. evaluate runs once, at Evaluate, and sets the exports with
// SetSyntheticExport. Duplicate names are an error.
func (r *Realm) NewSyntheticModule(exportNames []string, evaluate func(m *Module) error, hostDefined any) (*Module, error) {
	panic("unimplemented")
}

// NewJSONModule parses text as JSON (ParseJSONModule) and returns a
// synthetic module whose default export is the value. Parse errors are
// SyntaxError exceptions from r.
func (r *Realm) NewJSONModule(text string, hostDefined any) (*Module, error) { panic("unimplemented") }

// Realm returns the module's realm.
func (m *Module) Realm() *Realm { panic("unimplemented") }

// HostDefined returns the module's [[HostDefined]].
func (m *Module) HostDefined() any { panic("unimplemented") }

// Status returns [[Status]].
func (m *Module) Status() ModuleStatus { panic("unimplemented") }

// LoadRequestedModules starts loading m's graph through
// HostHooks.LoadImportedModule and returns a promise that settles when the
// graph is loaded or fails. hostDefined is passed to each ModuleRequest.
// Host loads finish later on the agent goroutine; the promise settles
// during those Finish calls, so the host should run RunJobs after them.
func (m *Module) LoadRequestedModules(hostDefined any) (*Object, error) { panic("unimplemented") }

// Link is the spec's Link(). Resolution failures are SyntaxError
// exceptions. It returns ErrNotReady if loading has not finished.
func (m *Module) Link() error { panic("unimplemented") }

// Evaluate is the spec's Evaluate(): it returns a promise that settles
// when evaluation (including top-level await) completes. The error result
// is only for termination and ErrNotReady; script errors reject the
// promise.
func (m *Module) Evaluate() (*Object, error) { panic("unimplemented") }

// Namespace returns the module namespace object (GetModuleNamespace).
func (m *Module) Namespace() (*Object, error) { panic("unimplemented") }

// SetSyntheticExport is SetSyntheticModuleExport. It fails for a name the
// module did not declare and for modules that are not synthetic.
func (m *Module) SetSyntheticExport(name string, v Value) error { panic("unimplemented") }

// ModuleRequest is one call of HostLoadImportedModule. The host may keep
// it until it calls Finish (across tasks); after Finish it is inert. A
// request dropped without Finish leaves its load pending forever: the
// promise of LoadRequestedModules or import() never settles, which is
// safe but leaks the waiting graph. Agent goroutine only.
type ModuleRequest struct {
	_ [0]func()
}

// Specifier returns the import specifier and its attributes.
func (q *ModuleRequest) Specifier() ModuleSpecifier { panic("unimplemented") }

// Realm returns the realm the request is made in.
func (q *ModuleRequest) Realm() *Realm { panic("unimplemented") }

// ReferrerModule returns the importing module, or nil when the referrer
// is a script or a realm.
func (q *ModuleRequest) ReferrerModule() *Module { panic("unimplemented") }

// ReferrerHostDefined returns the referrer's [[HostDefined]]: the
// module's, the script's (EvalScript's hostDefined) or the realm's.
func (q *ModuleRequest) ReferrerHostDefined() any { panic("unimplemented") }

// Dynamic reports whether the request comes from import().
func (q *ModuleRequest) Dynamic() bool { panic("unimplemented") }

// HostDefined returns the hostDefined given to LoadRequestedModules (nil
// for import()).
func (q *ModuleRequest) HostDefined() any { panic("unimplemented") }

// Finish is FinishLoadingImportedModule. Call it exactly once, on the
// agent goroutine, with the module (of the same realm) or an error. err
// should be an *Exception; any other non-nil error becomes a TypeError
// "module load failed" without its text. A second call returns an error
// and changes nothing.
func (q *ModuleRequest) Finish(m *Module, err error) error { panic("unimplemented") }
