package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering stylesheets, checking extension calls and
// resolving document loads.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrDuplicateStylesheet = errors.New("stylesheet already registered")
	ErrStylesheetNotFound  = errors.New("stylesheet not found")
	ErrIncludeNotFound     = errors.New("include target not found")
	ErrIncludeCycle        = errors.New("include cycle")
	ErrIncludeBudget       = errors.New("include budget exhausted")
	ErrIncludeDepth        = errors.New("include depth exceeded")
	ErrExtensionDenied     = errors.New("extension denied")
	ErrDocumentLoadDenied  = errors.New("document load denied")
	ErrTemplateDepth       = errors.New("template depth exceeded")
	ErrOutputBudget        = errors.New("output budget exhausted")
	ErrBadSnapshot         = errors.New("malformed jail snapshot")
)

// JailConfig carries the protocol and host allow lists plus the static
// budgets applied during compilation and transformation.
type JailConfig struct {
	AllowedProtocols []string
	AllowedHosts     []string
	MaxIncludes      int
	MaxDepth         int
	MaxTemplateDepth int
	MaxOutputBytes   int
}

// ExtensionKind classifies one extension call found in a stylesheet.
type ExtensionKind string

const (
	ExtensionFunction ExtensionKind = "function"
	ExtensionScript   ExtensionKind = "script"
	ExtensionReflect  ExtensionKind = "reflect"
)

// ExtensionCall is one extension invocation written in a stylesheet. Prefix is
// resolved through the owning stylesheet prefix map.
type ExtensionCall struct {
	Prefix    string
	LocalName string
	ArgCount  int
	Kind      ExtensionKind
}

// DocumentCall is one document() invocation. Literal calls carry an address;
// non-literal calls are rejected during compilation.
type DocumentCall struct {
	URI       string
	IsLiteral bool
}

// Template is one named template. Text is emitted when the template is
// evaluated and {{input}} inside Text is replaced with the transform input.
type Template struct {
	Name  string
	Text  string
	Apply []string
}

// Stylesheet is one registered stylesheet source. Identity is the file
// identity used for include de-duplication.
type Stylesheet struct {
	Name          string
	Identity      string
	Prefixes      map[string]string
	Includes      []string
	Imports       []string
	Extensions    []ExtensionCall
	DocumentLoads []DocumentCall
	Templates     []Template
}

// CompiledStylesheet is the successful compilation result.
type CompiledStylesheet struct {
	Name           string
	IncludeCount   int
	ExtensionCount int
	DocumentCount  int
}

// JailStats reports the registered and compiled counts kept by the jail.
type JailStats struct {
	Stylesheets int
	Namespaces  int
	Functions   int
	Compiled    int
	Rejected    int
}

// XsltExtensionJail owns registered extension namespaces, registered
// functions, the stylesheet store and the static compilation budgets.
type XsltExtensionJail struct {
	cfg        JailConfig
	namespaces map[string]bool
	functions  map[string]map[string]int
	sheets     map[string]Stylesheet
	stats      JailStats
	mu         sync.Mutex
}

// NewXsltExtensionJail builds an empty jail with the given configuration.
func NewXsltExtensionJail(cfg JailConfig) *XsltExtensionJail {
	return &XsltExtensionJail{cfg: cfg}
}

// Config returns the configuration the jail was built with.
func (j *XsltExtensionJail) Config() JailConfig {
	return j.cfg
}

// RegisterNamespace adds one extension namespace to the allow list.
func (j *XsltExtensionJail) RegisterNamespace(uri string) error {
	return errNotImplemented
}

// RegisterExtensionFunction registers one function name and arity inside an
// already registered namespace.
func (j *XsltExtensionJail) RegisterExtensionFunction(namespaceURI, localName string, argCount int) error {
	return errNotImplemented
}

// NamespaceRegistered reports whether one namespace is registered.
func (j *XsltExtensionJail) NamespaceRegistered(uri string) bool {
	return false
}

// RegisterStylesheet stores one stylesheet source.
func (j *XsltExtensionJail) RegisterStylesheet(ss Stylesheet) error {
	return errNotImplemented
}

// LookupStylesheet returns one registered stylesheet.
func (j *XsltExtensionJail) LookupStylesheet(name string) (Stylesheet, bool) {
	return Stylesheet{}, false
}

// Compile resolves the include graph, checks every extension namespace and
// document load and returns the compiled result.
func (j *XsltExtensionJail) Compile(name string) (CompiledStylesheet, error) {
	return CompiledStylesheet{}, errNotImplemented
}

// Transform evaluates the main template of one compiled stylesheet against the
// provided input while enforcing the template depth and output budgets.
func (j *XsltExtensionJail) Transform(compiled CompiledStylesheet, input []byte) ([]byte, error) {
	return nil, errNotImplemented
}

// Stats reports registered stylesheets, namespaces, functions and compile
// outcomes.
func (j *XsltExtensionJail) Stats() JailStats {
	return JailStats{}
}

// Snapshot exports the configuration, allow lists, stylesheets and counters.
func (j *XsltExtensionJail) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole jail state from a snapshot.
func (j *XsltExtensionJail) Restore(data []byte) error {
	return errNotImplemented
}
