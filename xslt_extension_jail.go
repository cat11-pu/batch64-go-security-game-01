package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

	// templates is the de-duplicated template set reachable from the compiled
	// root. It is carried by value with the result so Transform needs no
	// further lookup into the mutable registry.
	templates map[string]Template
}

// JailStats reports the registered and compiled counts kept by the jail.
type JailStats struct {
	Stylesheets int
	Namespaces  int
	Functions   int
	Compiled    int
	Rejected    int
}

const (
	snapshotFormat  = "gsb/batch64-go-safety-vuln-09/xslt-extension-jail"
	snapshotVersion = 1
)

type snapshotFunction struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Arity     int    `json:"arity"`
}

type snapshotCompiled struct {
	Name      string              `json:"name"`
	Result    CompiledStylesheet  `json:"result"`
	Templates map[string]Template `json:"templates"`
}

type snapshotState struct {
	Format      string             `json:"format"`
	Version     int                `json:"version"`
	Config      JailConfig         `json:"config"`
	Namespaces  []string           `json:"namespaces"`
	Functions   []snapshotFunction `json:"functions"`
	Stylesheets []Stylesheet       `json:"stylesheets"`
	Stats       JailStats          `json:"stats"`
	Compiled    []snapshotCompiled `json:"compiled"`
}

type graphEdge struct {
	ref        string
	viaInclude bool
}

// XsltExtensionJail owns registered extension namespaces, registered
// functions, the stylesheet store and the static compilation budgets.
type XsltExtensionJail struct {
	cfg        JailConfig
	namespaces map[string]struct{}
	functions  map[string]map[string]int
	sheets     map[string]Stylesheet
	compiled   map[string]CompiledStylesheet
	stats      JailStats
	mu         sync.Mutex
}

// NewXsltExtensionJail builds an empty jail with the given configuration.
func NewXsltExtensionJail(cfg JailConfig) *XsltExtensionJail {
	return &XsltExtensionJail{
		cfg:        cloneConfig(cfg),
		namespaces: make(map[string]struct{}),
		functions:  make(map[string]map[string]int),
		sheets:     make(map[string]Stylesheet),
		compiled:   make(map[string]CompiledStylesheet),
	}
}

// Config returns the configuration the jail was built with.
func (j *XsltExtensionJail) Config() JailConfig {
	j.mu.Lock()
	defer j.mu.Unlock()
	return cloneConfig(j.cfg)
}

// RegisterNamespace adds one extension namespace to the allow list.
func (j *XsltExtensionJail) RegisterNamespace(uri string) error {
	if strings.TrimSpace(uri) == "" {
		return fmt.Errorf("%w: namespace uri must be non-empty", ErrInvalidRequest)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ensureMapsLocked()
	if _, exists := j.namespaces[uri]; exists {
		return nil
	}
	j.namespaces[uri] = struct{}{}
	j.stats.Namespaces++
	return nil
}

// RegisterExtensionFunction registers one function name and arity inside an
// already registered namespace.
func (j *XsltExtensionJail) RegisterExtensionFunction(namespaceURI, localName string, argCount int) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ensureMapsLocked()
	if _, ok := j.namespaces[namespaceURI]; !ok {
		return fmt.Errorf("%w: namespace %q is not registered", ErrInvalidRequest, namespaceURI)
	}
	if strings.TrimSpace(localName) == "" {
		return fmt.Errorf("%w: function local name must be non-empty", ErrInvalidRequest)
	}
	if argCount < 0 {
		return fmt.Errorf("%w: function arity must not be negative", ErrInvalidRequest)
	}
	byName := j.functions[namespaceURI]
	if byName == nil {
		byName = make(map[string]int)
		j.functions[namespaceURI] = byName
	}
	if existing, ok := byName[localName]; ok {
		if existing != argCount {
			return fmt.Errorf("%w: function %s/%s arity %d conflicts with already registered arity %d",
				ErrExtensionDenied, namespaceURI, localName, argCount, existing)
		}
		return nil
	}
	byName[localName] = argCount
	j.stats.Functions++
	return nil
}

// NamespaceRegistered reports whether one namespace is registered.
func (j *XsltExtensionJail) NamespaceRegistered(uri string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, ok := j.namespaces[uri]
	return ok
}

// RegisterStylesheet stores one stylesheet source.
func (j *XsltExtensionJail) RegisterStylesheet(ss Stylesheet) error {
	if strings.TrimSpace(ss.Name) == "" || strings.TrimSpace(ss.Identity) == "" {
		return fmt.Errorf("%w: stylesheet name and file identity must be non-empty", ErrInvalidRequest)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ensureMapsLocked()
	if _, exists := j.sheets[ss.Name]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateStylesheet, ss.Name)
	}
	j.sheets[ss.Name] = cloneStylesheet(ss)
	j.stats.Stylesheets++
	return nil
}

// LookupStylesheet returns one registered stylesheet.
func (j *XsltExtensionJail) LookupStylesheet(name string) (Stylesheet, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	ss, ok := j.sheets[name]
	if !ok {
		return Stylesheet{}, false
	}
	return cloneStylesheet(ss), true
}

// Stats reports registered stylesheets, namespaces, functions and compile
// outcomes.
func (j *XsltExtensionJail) Stats() JailStats {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stats
}

// Compile resolves the include/import graph with identity de-duplication and
// budgets first, then atomically checks every extension call and document
// load in the de-duplicated graph before publishing the result.
func (j *XsltExtensionJail) Compile(name string) (CompiledStylesheet, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ensureMapsLocked()

	root, ok := j.sheets[name]
	if !ok {
		j.stats.Rejected++
		return CompiledStylesheet{}, fmt.Errorf("%w: %q", ErrStylesheetNotFound, name)
	}

	result, err := j.buildCompiledLocked(name, root)
	if err != nil {
		j.stats.Rejected++
		return CompiledStylesheet{}, err
	}

	// Commit only after the whole admission step succeeded. Re-compiling the
	// same name upserts the plan without inflating the distinct compiled count.
	if _, existed := j.compiled[name]; !existed {
		j.stats.Compiled++
	}
	j.compiled[name] = result
	return result, nil
}

// Transform evaluates the main template of one compiled stylesheet against the
// provided input while enforcing the template depth and output budgets.
func (j *XsltExtensionJail) Transform(compiled CompiledStylesheet, input []byte) ([]byte, error) {
	j.mu.Lock()
	maxTemplateDepth := j.cfg.MaxTemplateDepth
	maxOutputBytes := j.cfg.MaxOutputBytes
	templates := compiled.templates
	if templates == nil && compiled.Name != "" {
		if cached, ok := j.compiled[compiled.Name]; ok {
			templates = cached.templates
		}
	}
	j.mu.Unlock()

	if templates == nil {
		return nil, fmt.Errorf("%w: no template set for compiled stylesheet %q", ErrStylesheetNotFound, compiled.Name)
	}
	renderer := templateRenderer{
		templates:        templates,
		input:            input,
		maxTemplateDepth: maxTemplateDepth,
		maxOutputBytes:   maxOutputBytes,
	}
	if err := renderer.renderTemplate("main", 1); err != nil {
		return nil, err
	}
	return renderer.output, nil
}

// Snapshot exports the configuration, allow lists, stylesheets and counters.
func (j *XsltExtensionJail) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	state := snapshotState{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      cloneConfig(j.cfg),
		Namespaces:  make([]string, 0, len(j.namespaces)),
		Functions:   make([]snapshotFunction, 0, functionCount(j.functions)),
		Stylesheets: make([]Stylesheet, 0, len(j.sheets)),
		Stats:       j.stats,
		Compiled:    make([]snapshotCompiled, 0, len(j.compiled)),
	}
	for uri := range j.namespaces {
		state.Namespaces = append(state.Namespaces, uri)
	}
	sort.Strings(state.Namespaces)
	for namespaceURI, byName := range j.functions {
		for localName, arity := range byName {
			state.Functions = append(state.Functions, snapshotFunction{
				Namespace: namespaceURI,
				Name:      localName,
				Arity:     arity,
			})
		}
	}
	sort.Slice(state.Functions, func(i, k int) bool {
		a, b := state.Functions[i], state.Functions[k]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	for name, ss := range j.sheets {
		_ = name
		state.Stylesheets = append(state.Stylesheets, cloneStylesheet(ss))
	}
	sort.Slice(state.Stylesheets, func(i, k int) bool {
		return state.Stylesheets[i].Name < state.Stylesheets[k].Name
	})
	for name, result := range j.compiled {
		state.Compiled = append(state.Compiled, snapshotCompiled{
			Name:      name,
			Result:    result,
			Templates: cloneTemplateMap(result.templates),
		})
	}
	sort.Slice(state.Compiled, func(i, k int) bool {
		return state.Compiled[i].Name < state.Compiled[k].Name
	})

	data, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("marshal jail snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole jail state from a snapshot. A missing, corrupt or
// inconsistent payload is rejected with ErrBadSnapshot and leaves the current
// state untouched.
func (j *XsltExtensionJail) Restore(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot payload", ErrBadSnapshot)
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("%w: snapshot is not valid JSON: %v", ErrBadSnapshot, err)
	}
	if state.Format != snapshotFormat || state.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot format or version", ErrBadSnapshot)
	}

	namespaces := make(map[string]struct{}, len(state.Namespaces))
	for _, uri := range state.Namespaces {
		if strings.TrimSpace(uri) == "" {
			return fmt.Errorf("%w: blank namespace in snapshot", ErrBadSnapshot)
		}
		if _, duplicate := namespaces[uri]; duplicate {
			return fmt.Errorf("%w: duplicate namespace %q in snapshot", ErrBadSnapshot, uri)
		}
		namespaces[uri] = struct{}{}
	}

	functions := make(map[string]map[string]int)
	for _, fn := range state.Functions {
		if _, ok := namespaces[fn.Namespace]; !ok {
			return fmt.Errorf("%w: function %s/%s references unregistered namespace", ErrBadSnapshot, fn.Namespace, fn.Name)
		}
		if strings.TrimSpace(fn.Name) == "" || fn.Arity < 0 {
			return fmt.Errorf("%w: invalid function entry in snapshot", ErrBadSnapshot)
		}
		byName := functions[fn.Namespace]
		if byName == nil {
			byName = make(map[string]int)
			functions[fn.Namespace] = byName
		}
		if existing, duplicate := byName[fn.Name]; duplicate && existing != fn.Arity {
			return fmt.Errorf("%w: conflicting function arity in snapshot", ErrBadSnapshot)
		}
		byName[fn.Name] = fn.Arity
	}

	sheets := make(map[string]Stylesheet, len(state.Stylesheets))
	for _, ss := range state.Stylesheets {
		if strings.TrimSpace(ss.Name) == "" || strings.TrimSpace(ss.Identity) == "" {
			return fmt.Errorf("%w: stylesheet with empty name or identity in snapshot", ErrBadSnapshot)
		}
		if _, duplicate := sheets[ss.Name]; duplicate {
			return fmt.Errorf("%w: duplicate stylesheet %q in snapshot", ErrBadSnapshot, ss.Name)
		}
		sheets[ss.Name] = cloneStylesheet(ss)
	}

	compiled := make(map[string]CompiledStylesheet, len(state.Compiled))
	for _, entry := range state.Compiled {
		if strings.TrimSpace(entry.Name) == "" {
			return fmt.Errorf("%w: compiled entry with empty name in snapshot", ErrBadSnapshot)
		}
		if _, ok := sheets[entry.Name]; !ok {
			return fmt.Errorf("%w: compiled entry %q has no stylesheet", ErrBadSnapshot, entry.Name)
		}
		if _, duplicate := compiled[entry.Name]; duplicate {
			return fmt.Errorf("%w: duplicate compiled entry %q in snapshot", ErrBadSnapshot, entry.Name)
		}
		result := entry.Result
		result.Name = entry.Name
		result.templates = cloneTemplateMap(entry.Templates)
		compiled[entry.Name] = result
	}

	stats := state.Stats
	if stats.Stylesheets != len(sheets) ||
		stats.Namespaces != len(namespaces) ||
		stats.Functions != functionCount(functions) ||
		stats.Compiled != len(compiled) ||
		stats.Rejected < 0 {
		return fmt.Errorf("%w: snapshot counters are inconsistent", ErrBadSnapshot)
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	j.cfg = cloneConfig(state.Config)
	j.namespaces = namespaces
	j.functions = functions
	j.sheets = sheets
	j.compiled = compiled
	j.stats = stats
	return nil
}

// buildCompiledLocked expands the graph, enforces the structural budgets, and
// only then runs the admission checks. The returned result is fully built;
// callers publish it only after a nil error.
func (j *XsltExtensionJail) buildCompiledLocked(rootName string, root Stylesheet) (CompiledStylesheet, error) {
	nodes := []Stylesheet{root}
	seenIdentity := map[string]struct{}{root.Identity: {}}
	activePath := []string{rootName}
	includeCount := 0

	var walk func(Stylesheet, int) error
	walk = func(sheet Stylesheet, includeDepth int) error {
		edges := make([]graphEdge, 0, len(sheet.Includes)+len(sheet.Imports))
		for _, ref := range sheet.Includes {
			edges = append(edges, graphEdge{ref: ref, viaInclude: true})
		}
		for _, ref := range sheet.Imports {
			edges = append(edges, graphEdge{ref: ref, viaInclude: false})
		}

		for _, edge := range edges {
			target, ok := j.sheets[edge.ref]
			if !ok {
				return fmt.Errorf("%w: target %q is not registered", ErrIncludeNotFound, edge.ref)
			}
			if nameOnActivePath(activePath, edge.ref) {
				return fmt.Errorf("%w: edge back to active name %q", ErrIncludeCycle, edge.ref)
			}
			if _, duplicateIdentity := seenIdentity[target.Identity]; duplicateIdentity {
				// Same file identity already expanded: count and traverse it once.
				continue
			}

			nextDepth := includeDepth
			if edge.viaInclude {
				nextDepth = includeDepth + 1
				if nextDepth > j.cfg.MaxDepth {
					return fmt.Errorf("%w: include depth %d exceeds MaxDepth %d", ErrIncludeDepth, nextDepth, j.cfg.MaxDepth)
				}
				includeCount++
				if includeCount > j.cfg.MaxIncludes {
					return fmt.Errorf("%w: include count %d exceeds MaxIncludes %d", ErrIncludeBudget, includeCount, j.cfg.MaxIncludes)
				}
			}

			seenIdentity[target.Identity] = struct{}{}
			nodes = append(nodes, target)
			activePath = append(activePath, edge.ref)
			if err := walk(target, nextDepth); err != nil {
				activePath = activePath[:len(activePath)-1]
				return err
			}
			activePath = activePath[:len(activePath)-1]
		}
		return nil
	}

	if err := walk(root, 0); err != nil {
		return CompiledStylesheet{}, err
	}

	// Graph de-duplication is complete. Every check below runs against the
	// de-duplicated node set, and the compile is released only if all pass.
	templates := make(map[string]Template)
	extensionCount := 0
	documentCount := 0
	for _, sheet := range nodes {
		for _, tpl := range sheet.Templates {
			if _, exists := templates[tpl.Name]; !exists {
				templates[tpl.Name] = cloneTemplate(tpl)
			}
		}
		for _, call := range sheet.Extensions {
			if err := j.checkExtensionLocked(sheet, call); err != nil {
				return CompiledStylesheet{}, err
			}
			extensionCount++
		}
		for _, doc := range sheet.DocumentLoads {
			if err := j.checkDocumentLocked(doc); err != nil {
				return CompiledStylesheet{}, err
			}
			documentCount++
		}
	}

	return CompiledStylesheet{
		Name:           rootName,
		IncludeCount:   includeCount,
		ExtensionCount: extensionCount,
		DocumentCount:  documentCount,
		templates:      templates,
	}, nil
}

func (j *XsltExtensionJail) checkExtensionLocked(owner Stylesheet, call ExtensionCall) error {
	// Script blocks and reflective external calls are never admissible, even
	// when the referenced function name and arity are whitelisted.
	switch call.Kind {
	case ExtensionScript, ExtensionReflect:
		return fmt.Errorf("%w: %s call %s/%s is blocked unconditionally",
			ErrExtensionDenied, call.Kind, call.Prefix, call.LocalName)
	case ExtensionFunction:
	default:
		return fmt.Errorf("%w: unknown extension kind %q", ErrExtensionDenied, call.Kind)
	}

	namespaceURI, mapped := owner.Prefixes[call.Prefix]
	if !mapped || strings.TrimSpace(namespaceURI) == "" {
		return fmt.Errorf("%w: prefix %q is not mapped to a namespace in %q",
			ErrExtensionDenied, call.Prefix, owner.Name)
	}
	if _, registered := j.namespaces[namespaceURI]; !registered {
		return fmt.Errorf("%w: prefix %q aliases unregistered namespace %q",
			ErrExtensionDenied, call.Prefix, namespaceURI)
	}
	registeredArity, known := j.functions[namespaceURI][call.LocalName]
	if !known || registeredArity != call.ArgCount {
		return fmt.Errorf("%w: function %s/%d is not whitelisted in namespace %s",
			ErrExtensionDenied, call.LocalName, call.ArgCount, namespaceURI)
	}
	return nil
}

func (j *XsltExtensionJail) checkDocumentLocked(doc DocumentCall) error {
	if !doc.IsLiteral {
		return fmt.Errorf("%w: address %q is not a literal (variable or concatenation)",
			ErrDocumentLoadDenied, doc.URI)
	}
	expanded, entitiesOK := expandURIEntities(doc.URI)
	if !entitiesOK {
		return fmt.Errorf("%w: address %q contains an undeclared entity reference",
			ErrDocumentLoadDenied, doc.URI)
	}
	if err := validateDocumentURI(expanded, j.cfg); err != nil {
		return err
	}
	return nil
}

type templateRenderer struct {
	templates        map[string]Template
	input            []byte
	maxTemplateDepth int
	maxOutputBytes   int
	output           []byte
}

func (r *templateRenderer) renderTemplate(name string, depth int) error {
	if depth > r.maxTemplateDepth {
		return fmt.Errorf("%w: template call depth %d exceeds MaxTemplateDepth %d",
			ErrTemplateDepth, depth, r.maxTemplateDepth)
	}
	tpl, ok := r.templates[name]
	if !ok {
		return fmt.Errorf("%w: template %q is not defined in the compiled graph",
			ErrInvalidRequest, name)
	}
	text := strings.ReplaceAll(tpl.Text, "{{input}}", string(r.input))
	if err := r.writeOutput([]byte(text)); err != nil {
		return err
	}
	for _, next := range tpl.Apply {
		if err := r.renderTemplate(next, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (r *templateRenderer) writeOutput(chunk []byte) error {
	if len(r.output)+len(chunk) > r.maxOutputBytes {
		return fmt.Errorf("%w: output would be %d bytes, limit is %d",
			ErrOutputBudget, len(r.output)+len(chunk), r.maxOutputBytes)
	}
	r.output = append(r.output, chunk...)
	return nil
}

func validateDocumentURI(rawURI string, cfg JailConfig) error {
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return fmt.Errorf("%w: unparseable address %q", ErrDocumentLoadDenied, rawURI)
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if scheme == "" || host == "" {
		return fmt.Errorf("%w: address %q has no scheme or host", ErrDocumentLoadDenied, rawURI)
	}
	if !containsFold(cfg.AllowedProtocols, scheme) {
		return fmt.Errorf("%w: protocol %q is not in the allowed set (address %q)",
			ErrDocumentLoadDenied, scheme, rawURI)
	}
	if !containsFold(cfg.AllowedHosts, host) {
		return fmt.Errorf("%w: host %q is not in the allowed set (address %q)",
			ErrDocumentLoadDenied, host, rawURI)
	}
	return nil
}

func containsFold(allowed []string, wanted string) bool {
	for _, candidate := range allowed {
		if strings.EqualFold(strings.TrimSpace(candidate), wanted) {
			return true
		}
	}
	return false
}

// expandURIEntities decodes XML character references and the five predefined
// XML entities so that protocol/host checks run against the expanded address.
// An unknown named entity cannot be expanded from the jail state and causes
// the address to be rejected by the caller.
func expandURIEntities(uri string) (string, bool) {
	if !strings.ContainsRune(uri, '&') {
		return uri, true
	}
	var expanded strings.Builder
	expanded.Grow(len(uri))
	for index := 0; index < len(uri); {
		if uri[index] != '&' {
			expanded.WriteByte(uri[index])
			index++
			continue
		}
		semicolon := strings.IndexByte(uri[index:], ';')
		if semicolon < 0 {
			expanded.WriteByte(uri[index])
			index++
			continue
		}
		reference := uri[index+1 : index+semicolon]
		if reference == "" {
			expanded.WriteString(uri[index : index+semicolon+1])
			index += semicolon + 1
			continue
		}
		if reference[0] == '#' {
			var value uint64
			var parseErr error
			if len(reference) > 1 && (reference[1] == 'x' || reference[1] == 'X') {
				value, parseErr = strconv.ParseUint(reference[2:], 16, 32)
			} else {
				value, parseErr = strconv.ParseUint(reference[1:], 10, 32)
			}
			if parseErr != nil || value == 0 || value > 0x10FFFF {
				return "", false
			}
			expanded.WriteRune(rune(value))
			index += semicolon + 1
			continue
		}
		switch reference {
		case "amp":
			expanded.WriteByte('&')
		case "lt":
			expanded.WriteByte('<')
		case "gt":
			expanded.WriteByte('>')
		case "quot":
			expanded.WriteByte('"')
		case "apos":
			expanded.WriteByte('\'')
		default:
			return "", false
		}
		index += semicolon + 1
	}
	return expanded.String(), true
}

func nameOnActivePath(path []string, name string) bool {
	for _, active := range path {
		if active == name {
			return true
		}
	}
	return false
}

func functionCount(functions map[string]map[string]int) int {
	total := 0
	for _, byName := range functions {
		total += len(byName)
	}
	return total
}

func (j *XsltExtensionJail) ensureMapsLocked() {
	if j.namespaces == nil {
		j.namespaces = make(map[string]struct{})
	}
	if j.functions == nil {
		j.functions = make(map[string]map[string]int)
	}
	if j.sheets == nil {
		j.sheets = make(map[string]Stylesheet)
	}
	if j.compiled == nil {
		j.compiled = make(map[string]CompiledStylesheet)
	}
}

func cloneConfig(cfg JailConfig) JailConfig {
	return JailConfig{
		AllowedProtocols: append([]string(nil), cfg.AllowedProtocols...),
		AllowedHosts:     append([]string(nil), cfg.AllowedHosts...),
		MaxIncludes:      cfg.MaxIncludes,
		MaxDepth:         cfg.MaxDepth,
		MaxTemplateDepth: cfg.MaxTemplateDepth,
		MaxOutputBytes:   cfg.MaxOutputBytes,
	}
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneTemplate(tpl Template) Template {
	cloned := tpl
	cloned.Apply = append([]string(nil), tpl.Apply...)
	return cloned
}

func cloneTemplateMap(source map[string]Template) map[string]Template {
	if source == nil {
		return nil
	}
	cloned := make(map[string]Template, len(source))
	for name, tpl := range source {
		cloned[name] = cloneTemplate(tpl)
	}
	return cloned
}

func cloneStylesheet(ss Stylesheet) Stylesheet {
	cloned := ss
	cloned.Prefixes = cloneStringMap(ss.Prefixes)
	cloned.Includes = append([]string(nil), ss.Includes...)
	cloned.Imports = append([]string(nil), ss.Imports...)
	cloned.Extensions = append([]ExtensionCall(nil), ss.Extensions...)
	cloned.DocumentLoads = append([]DocumentCall(nil), ss.DocumentLoads...)
	cloned.Templates = make([]Template, len(ss.Templates))
	for index, tpl := range ss.Templates {
		cloned.Templates[index] = cloneTemplate(tpl)
	}
	return cloned
}
