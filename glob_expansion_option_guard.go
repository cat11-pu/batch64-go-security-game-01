package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// GlobExpansionOptionGuard owns the in-memory directory snapshot, the pattern
// expansion and the option terminator placement.
type GlobExpansionOptionGuard struct {
	cfg GlobConfig
	mu  sync.Mutex
}

// NewGlobExpansionOptionGuard builds an empty guard with the given bounds.
func NewGlobExpansionOptionGuard(cfg GlobConfig) *GlobExpansionOptionGuard {
	return &GlobExpansionOptionGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *GlobExpansionOptionGuard) Config() GlobConfig {
	return g.cfg
}

// AddDirectory records or replaces one directory inside the restricted root.
func (g *GlobExpansionOptionGuard) AddDirectory(path string, entries []DirEntry) error {
	return errNotImplemented
}

// Generation returns the current directory generation.
func (g *GlobExpansionOptionGuard) Generation() uint64 {
	return 0
}

// Freeze returns the generation a caller wants to bind an assembly to.
func (g *GlobExpansionOptionGuard) Freeze() uint64 {
	return 0
}

// Expand expands one pattern against the current directory snapshot.
func (g *GlobExpansionOptionGuard) Expand(pattern string) ([]string, error) {
	return nil, errNotImplemented
}

// Assemble expands every pattern, places the option terminator and seals the
// resulting argument list.
func (g *GlobExpansionOptionGuard) Assemble(binary string, options, patterns []string, generation uint64) (Assembly, error) {
	return Assembly{}, errNotImplemented
}

// Check reports whether an assembly still matches the current generation.
func (g *GlobExpansionOptionGuard) Check(a Assembly) error {
	return errNotImplemented
}

// Args returns a copy of the sealed argument list.
func (g *GlobExpansionOptionGuard) Args(a Assembly) []string {
	return nil
}

// Stats reports directories, entries, generations and counters.
func (g *GlobExpansionOptionGuard) Stats() GlobStats {
	return GlobStats{}
}

// Snapshot exports the directory snapshot, its generation and the counters.
func (g *GlobExpansionOptionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole snapshot from serialized state.
func (g *GlobExpansionOptionGuard) Restore(data []byte) error {
	return errNotImplemented
}
