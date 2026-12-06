package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while expanding patterns and assembling arguments.
var (
	ErrInvalidConfig   = errors.New("invalid glob configuration")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidPath     = errors.New("path leaves the restricted root")
	ErrInvalidEntry    = errors.New("invalid directory entry")
	ErrInvalidPattern  = errors.New("invalid pattern")
	ErrPatternEscape   = errors.New("pattern leaves the restricted root")
	ErrPatternBudget   = errors.New("pattern too long")
	ErrEntryBudget     = errors.New("expansion entry budget exhausted")
	ErrArgBudget       = errors.New("argument byte budget exhausted")
	ErrSnapshotChanged = errors.New("directory snapshot changed")
	ErrAssemblySealed  = errors.New("assembly is sealed")
	ErrInvalidAssembly = errors.New("invalid assembly")
	ErrBadSnapshot     = errors.New("malformed glob snapshot")
)

// GlobConfig carries the restricted root and every bound used while
// expanding patterns.
type GlobConfig struct {
	Root                string
	MaxEntries          int
	MaxArgBytes         int
	MaxPatternBytes     int
	MaxDirectoryEntries int
	AllowHidden         bool
}

// DirEntry is one name inside a directory snapshot.
type DirEntry struct {
	Name string
	Dir  bool
}

// Assembly is one sealed argument list bound to a directory generation.
type Assembly struct {
	Binary     string
	Args       []string
	Generation uint64
	Options    int
	Terminated bool
	Sealed     bool
}

// GlobStats reports the snapshot and assembly counters.
type GlobStats struct {
	Directories int
	Entries     int
	Generations uint64
	Expansions  int
	Assemblies  int
	Sealed      int
}

const (
	snapshotFormat  = "gsb/batch64-go-safety-vuln-03/glob-expansion-snapshot"
	snapshotVersion = 1
)

type snapshotPayload struct {
	Format      string                `json:"format"`
	Version     int                   `json:"version"`
	Root        string                `json:"root"`
	Generation  uint64                `json:"generation"`
	Stats       GlobStats             `json:"stats"`
	Directories map[string][]DirEntry `json:"directories"`
}

// GlobExpansionOptionGuard owns the in-memory directory snapshot, the pattern
// expansion and the option terminator placement.
type GlobExpansionOptionGuard struct {
	cfg         GlobConfig
	mu          sync.Mutex
	directories map[string]map[string]DirEntry
	generation  uint64
	expansions  int
	assemblies  int
	sealed      int
}

// NewGlobExpansionOptionGuard builds an empty guard with the given bounds.
func NewGlobExpansionOptionGuard(cfg GlobConfig) *GlobExpansionOptionGuard {
	return &GlobExpansionOptionGuard{
		cfg:         cfg,
		directories: make(map[string]map[string]DirEntry),
	}
}

// Config returns the bounds the guard was built with.
func (g *GlobExpansionOptionGuard) Config() GlobConfig {
	return g.cfg
}

// AddDirectory records or replaces one directory inside the restricted root.
func (g *GlobExpansionOptionGuard) AddDirectory(path string, entries []DirEntry) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validGlobConfig(g.cfg) {
		return ErrInvalidConfig
	}
	relativePath, err := resolveDirectoryPath(g.cfg.Root, path)
	if err != nil {
		return err
	}
	if len(entries) > g.cfg.MaxDirectoryEntries {
		return ErrInvalidEntry
	}

	registered := make(map[string]DirEntry, len(entries))
	for _, entry := range entries {
		if !validEntryName(entry.Name) {
			return ErrInvalidEntry
		}
		if _, exists := registered[entry.Name]; exists {
			return ErrInvalidEntry
		}
		registered[entry.Name] = entry
	}

	g.directories[relativePath] = registered
	g.generation++
	return nil
}

// Generation returns the current directory generation.
func (g *GlobExpansionOptionGuard) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

// Freeze returns the generation a caller wants to bind an assembly to.
func (g *GlobExpansionOptionGuard) Freeze() uint64 {
	return g.Generation()
}

// Expand expands one pattern against the current directory snapshot.
func (g *GlobExpansionOptionGuard) Expand(pattern string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validGlobConfig(g.cfg) {
		return nil, ErrInvalidConfig
	}
	matches, err := g.expandLocked(pattern)
	if err != nil {
		return nil, err
	}
	g.expansions++
	return matches, nil
}

// Assemble expands every pattern, places the option terminator and seals the
// resulting argument list.
func (g *GlobExpansionOptionGuard) Assemble(binary string, options, patterns []string, generation uint64) (Assembly, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validGlobConfig(g.cfg) {
		return Assembly{}, ErrInvalidConfig
	}
	if generation != g.generation {
		return Assembly{}, ErrSnapshotChanged
	}

	expanded := make([]string, 0)
	for _, pattern := range patterns {
		matches, err := g.expandLocked(pattern)
		if err != nil {
			return Assembly{}, err
		}
		expanded = append(expanded, matches...)
	}

	firstHyphenName := -1
	for index, name := range expanded {
		if isOptionLikeExpandedName(name) {
			firstHyphenName = index
			break
		}
	}
	terminated := firstHyphenName >= 0

	args := make([]string, 0, len(options)+len(expanded)+1)
	args = append(args, options...)
	if terminated {
		args = append(args, expanded[:firstHyphenName]...)
		args = append(args, "--")
		args = append(args, expanded[firstHyphenName:]...)
	} else {
		args = append(args, expanded...)
	}

	assembly := Assembly{
		Binary:     binary,
		Args:       args,
		Generation: generation,
		Options:    len(options),
		Terminated: terminated,
		Sealed:     true,
	}
	g.assemblies++
	g.sealed++
	return assembly, nil
}

// Check reports whether an assembly still matches the current generation.
func (g *GlobExpansionOptionGuard) Check(assembly Assembly) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !assembly.Sealed {
		return ErrInvalidAssembly
	}
	if assembly.Generation != g.generation {
		return ErrSnapshotChanged
	}
	return nil
}

// Args returns a copy of the sealed argument list.
func (g *GlobExpansionOptionGuard) Args(assembly Assembly) []string {
	args := make([]string, len(assembly.Args))
	copy(args, assembly.Args)
	return args
}

// Stats reports directories, entries, generations and counters.
func (g *GlobExpansionOptionGuard) Stats() GlobStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

// Snapshot exports the directory snapshot, its generation and the counters.
func (g *GlobExpansionOptionGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	directories := make(map[string][]DirEntry, len(g.directories))
	for relativePath, entries := range g.directories {
		listed := make([]DirEntry, 0, len(entries))
		for _, entry := range entries {
			listed = append(listed, entry)
		}
		sort.Slice(listed, func(i, j int) bool {
			return listed[i].Name < listed[j].Name
		})
		directories[relativePath] = listed
	}

	payload := snapshotPayload{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Root:        g.cfg.Root,
		Generation:  g.generation,
		Stats:       g.statsLocked(),
		Directories: directories,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole snapshot from serialized state.
func (g *GlobExpansionOptionGuard) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion || payload.Root != g.cfg.Root {
		return ErrBadSnapshot
	}
	if payload.Generation != payload.Stats.Generations {
		return ErrBadSnapshot
	}

	directories := make(map[string]map[string]DirEntry, len(payload.Directories))
	totalEntries := 0
	for relativePath, entries := range payload.Directories {
		if relativePath != "" && !validRelativeSegments(relativePath) {
			return ErrBadSnapshot
		}
		if len(entries) > g.cfg.MaxDirectoryEntries {
			return ErrBadSnapshot
		}

		restoredEntries := make(map[string]DirEntry, len(entries))
		for _, entry := range entries {
			if !validEntryName(entry.Name) {
				return ErrBadSnapshot
			}
			if _, exists := restoredEntries[entry.Name]; exists {
				return ErrBadSnapshot
			}
			restoredEntries[entry.Name] = entry
		}
		directories[relativePath] = restoredEntries
		totalEntries += len(restoredEntries)
	}
	if payload.Stats.Directories != len(directories) || payload.Stats.Entries != totalEntries {
		return ErrBadSnapshot
	}
	if payload.Stats.Expansions < 0 || payload.Stats.Assemblies < 0 || payload.Stats.Sealed < 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.directories = directories
	g.generation = payload.Generation
	g.expansions = payload.Stats.Expansions
	g.assemblies = payload.Stats.Assemblies
	g.sealed = payload.Stats.Sealed
	return nil
}

func (g *GlobExpansionOptionGuard) statsLocked() GlobStats {
	totalEntries := 0
	for _, entries := range g.directories {
		totalEntries += len(entries)
	}
	return GlobStats{
		Directories: len(g.directories),
		Entries:     totalEntries,
		Generations: g.generation,
		Expansions:  g.expansions,
		Assemblies:  g.assemblies,
		Sealed:      g.sealed,
	}
}

func (g *GlobExpansionOptionGuard) expandLocked(pattern string) ([]string, error) {
	if err := validatePattern(pattern, g.cfg.MaxPatternBytes); err != nil {
		return nil, err
	}

	segments := strings.Split(pattern, "/")
	currentDirectories := []string{""}
	for segmentIndex, segment := range segments {
		isLastSegment := segmentIndex == len(segments)-1
		nextDirectories := make([]string, 0)
		seenDirectories := make(map[string]struct{})
		matches := make([]string, 0)

		for _, directoryRel := range currentDirectories {
			entries := g.directories[directoryRel]
			for _, name := range sortedEntryNames(entries) {
				entry := entries[name]
				if !hiddenNameAllowed(segment, name, g.cfg.AllowHidden) {
					continue
				}
				if !matchGlobSegment(segment, name) {
					continue
				}

				if isLastSegment {
					matches = append(matches, g.resultPath(directoryRel, name))
					continue
				}
				if !entry.Dir {
					continue
				}

				childRel := joinRelativePath(directoryRel, name)
				if _, exists := seenDirectories[childRel]; !exists {
					seenDirectories[childRel] = struct{}{}
					nextDirectories = append(nextDirectories, childRel)
				}
			}
		}

		if isLastSegment {
			sort.Strings(matches)
			matches = deduplicateSorted(matches)
			if len(matches) > g.cfg.MaxEntries {
				return nil, ErrEntryBudget
			}
			totalBytes := 0
			for _, match := range matches {
				totalBytes += len(match)
			}
			if totalBytes > g.cfg.MaxArgBytes {
				return nil, ErrArgBudget
			}
			return matches, nil
		}
		currentDirectories = nextDirectories
	}
	return []string{}, nil
}

func validGlobConfig(cfg GlobConfig) bool {
	if cfg.Root == "" || strings.HasPrefix(cfg.Root, "/") || strings.HasSuffix(cfg.Root, "/") {
		return false
	}
	for _, segment := range strings.Split(cfg.Root, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return cfg.MaxEntries > 0 &&
		cfg.MaxArgBytes > 0 &&
		cfg.MaxPatternBytes > 0 &&
		cfg.MaxDirectoryEntries > 0
}

func resolveDirectoryPath(root, path string) (string, error) {
	if path == root {
		return "", nil
	}
	prefix := root + "/"
	if !strings.HasPrefix(path, prefix) {
		return "", ErrInvalidPath
	}
	relativePath := strings.TrimPrefix(path, prefix)
	if !validRelativeSegments(relativePath) {
		return "", ErrInvalidPath
	}
	return relativePath, nil
}

func validRelativeSegments(path string) bool {
	if path == "" {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func validEntryName(name string) bool {
	return name != "" &&
		!strings.Contains(name, "/") &&
		name != "." &&
		name != ".."
}

func validatePattern(pattern string, maxPatternBytes int) error {
	if pattern == "" {
		return ErrInvalidPattern
	}
	if len(pattern) > maxPatternBytes {
		return ErrPatternBudget
	}
	if strings.Contains(pattern, "\\") {
		return ErrPatternEscape
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return ErrPatternEscape
		}
	}
	return nil
}

func hiddenNameAllowed(patternSegment, name string, allowHidden bool) bool {
	if allowHidden || !strings.HasPrefix(name, ".") {
		return true
	}
	return strings.HasPrefix(patternSegment, ".")
}

func matchGlobSegment(pattern, name string) bool {
	patternRunes := []rune(pattern)
	nameRunes := []rune(name)
	matched := make([][]bool, len(patternRunes)+1)
	for index := range matched {
		matched[index] = make([]bool, len(nameRunes)+1)
	}
	matched[0][0] = true

	for patternIndex := 1; patternIndex <= len(patternRunes); patternIndex++ {
		if patternRunes[patternIndex-1] == '*' {
			matched[patternIndex][0] = matched[patternIndex-1][0]
		}
	}

	for patternIndex := 1; patternIndex <= len(patternRunes); patternIndex++ {
		for nameIndex := 1; nameIndex <= len(nameRunes); nameIndex++ {
			switch patternRunes[patternIndex-1] {
			case '*':
				matched[patternIndex][nameIndex] =
					matched[patternIndex-1][nameIndex] || matched[patternIndex][nameIndex-1]
			case '?':
				matched[patternIndex][nameIndex] = matched[patternIndex-1][nameIndex-1]
			default:
				matched[patternIndex][nameIndex] =
					patternRunes[patternIndex-1] == nameRunes[nameIndex-1] &&
						matched[patternIndex-1][nameIndex-1]
			}
		}
	}
	return matched[len(patternRunes)][len(nameRunes)]
}

func sortedEntryNames(entries map[string]DirEntry) []string {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func deduplicateSorted(values []string) []string {
	if len(values) == 0 {
		return values
	}
	deduplicated := values[:1]
	for _, value := range values[1:] {
		if value != deduplicated[len(deduplicated)-1] {
			deduplicated = append(deduplicated, value)
		}
	}
	return deduplicated
}

func joinRelativePath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

func (g *GlobExpansionOptionGuard) resultPath(directoryRel, name string) string {
	return g.cfg.Root + "/" + joinRelativePath(directoryRel, name)
}

func isOptionLikeExpandedName(argument string) bool {
	if strings.HasPrefix(argument, "-") {
		return true
	}
	lastSlash := strings.LastIndexByte(argument, '/')
	if lastSlash >= 0 && lastSlash+1 < len(argument) {
		return strings.HasPrefix(argument[lastSlash+1:], "-")
	}
	return false
}
