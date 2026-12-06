package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

// Errors reported while computing cache keys, writing entries and auditing
// manifest coverage.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInputBudget        = errors.New("cache input budget exhausted")
	ErrManifestInvalid    = errors.New("manifest does not match the key inputs")
	ErrManifestBudget     = errors.New("manifest length budget exhausted")
	ErrEntryBudget        = errors.New("cache entry size budget exhausted")
	ErrManifestIncomplete = errors.New("manifest does not cover every declared input")
	ErrArtifactMismatch   = errors.New("artifact digest differs from the stored entry")
	ErrEntryNotFound      = errors.New("cache entry not found")
	ErrBadSnapshot        = errors.New("malformed cache auditor snapshot")
)

// Lookup result codes.
const (
	CodeHit         = "hit"
	CodeMissing     = "missing"
	CodeIncomplete  = "manifest-incomplete"
	CodeQuarantined = "quarantined"
)

// CacheConfig carries the bounds on the input count, the manifest length and
// one entry's stored bytes. Non-positive values mean no bound.
type CacheConfig struct {
	MaxInputs      int
	MaxManifestLen int
	MaxEntryBytes  int
}

// BuildInputs is the declared input set of one build.
type BuildInputs struct {
	SourceDigest string
	CommandLine  []string
	Env          map[string]string
	AllowEnv     []string
	Toolchain    string
	LockDigest   string
	Target       string
}

// CacheInput is one named input that entered the key.
type CacheInput struct {
	Name  string
	Value string
}

// CacheKey is the digest plus the ordered input list it was computed from.
type CacheKey struct {
	Digest string
	Inputs []CacheInput
}

// CacheEntry is one stored key with its manifest, artifact digest and write
// sequence number.
type CacheEntry struct {
	Digest      string
	Manifest    []string
	Artifact    string
	Written     int
	Quarantined bool
}

// LookupResult reports whether a stored entry could be used.
type LookupResult struct {
	Digest   string
	Hit      bool
	Code     string
	Manifest []string
	Artifact string
}

// CacheStats reports key, write, hit and quarantine counters.
type CacheStats struct {
	Computed    uint64
	Writes      uint64
	Hits        uint64
	Misses      uint64
	Rejected    uint64
	Quarantined uint64
}

// BuildCacheKeyAuditor owns the entry table and the manifest coverage audit.
type BuildCacheKeyAuditor struct {
	cfg      CacheConfig
	mu       sync.Mutex
	entries  map[string]CacheEntry
	stats    CacheStats
	writeSeq int
}

// NewBuildCacheKeyAuditor builds an empty auditor with the given bounds.
func NewBuildCacheKeyAuditor(cfg CacheConfig) *BuildCacheKeyAuditor {
	return &BuildCacheKeyAuditor{cfg: cfg, entries: make(map[string]CacheEntry)}
}

// Config returns the bounds the auditor was built with.
func (a *BuildCacheKeyAuditor) Config() CacheConfig {
	return a.cfg
}

// ComputeKey builds the deterministic key and its ordered input list.
func (a *BuildCacheKeyAuditor) ComputeKey(in BuildInputs) (CacheKey, error) {
	inputs, err := buildOrderedInputs(in)
	if err != nil {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return CacheKey{}, err
	}
	if a.cfg.MaxInputs > 0 && len(inputs) > a.cfg.MaxInputs {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return CacheKey{}, ErrInputBudget
	}
	hasher := sha256.New()
	var length [8]byte
	for _, input := range inputs {
		binary.BigEndian.PutUint64(length[:], uint64(len(input.Name)))
		hasher.Write(length[:])
		hasher.Write([]byte(input.Name))
		binary.BigEndian.PutUint64(length[:], uint64(len(input.Value)))
		hasher.Write(length[:])
		hasher.Write([]byte(input.Value))
	}
	key := CacheKey{
		Digest: hex.EncodeToString(hasher.Sum(nil)),
		Inputs: inputs,
	}
	a.mu.Lock()
	a.stats.Computed++
	a.mu.Unlock()
	return key, nil
}

// buildOrderedInputs validates the request and projects it onto the fixed
// input order: source, positional arguments, environment entries sorted by
// name, toolchain, lock digest and target architecture.
func buildOrderedInputs(in BuildInputs) ([]CacheInput, error) {
	if in.SourceDigest == "" || in.Toolchain == "" || in.LockDigest == "" || in.Target == "" {
		return nil, ErrInvalidRequest
	}
	seen := make(map[string]bool, len(in.AllowEnv))
	for _, name := range in.AllowEnv {
		if seen[name] {
			return nil, ErrInvalidRequest
		}
		seen[name] = true
	}
	envNames := make([]string, 0, len(in.AllowEnv))
	for name := range seen {
		if _, declared := in.Env[name]; declared {
			envNames = append(envNames, name)
		}
	}
	sort.Strings(envNames)
	inputs := make([]CacheInput, 0, 1+len(in.CommandLine)+len(envNames)+3)
	inputs = append(inputs, CacheInput{Name: "src", Value: in.SourceDigest})
	for index, argument := range in.CommandLine {
		inputs = append(inputs, CacheInput{Name: "arg:" + strconv.Itoa(index), Value: argument})
	}
	for _, name := range envNames {
		inputs = append(inputs, CacheInput{Name: "env:" + name, Value: in.Env[name]})
	}
	inputs = append(inputs,
		CacheInput{Name: "tool", Value: in.Toolchain},
		CacheInput{Name: "lock", Value: in.LockDigest},
		CacheInput{Name: "target", Value: in.Target},
	)
	return inputs, nil
}

// manifestCovers reports whether the entry manifest names every input that
// entered the key. It runs against the manifest before any artifact digest is
// inspected.
func manifestCovers(inputs []CacheInput, manifest []string) bool {
	declared := make(map[string]bool, len(manifest))
	for _, name := range manifest {
		declared[name] = true
	}
	for _, input := range inputs {
		if !declared[input.Name] {
			return false
		}
	}
	return true
}

// Put stores one entry with its manifest and artifact digest in one step.
func (a *BuildCacheKeyAuditor) Put(key CacheKey, manifest []string, artifact string) (CacheEntry, error) {
	validNames := make(map[string]bool, len(key.Inputs))
	for _, input := range key.Inputs {
		validNames[input.Name] = true
	}
	manifest = append([]string(nil), manifest...)
	listed := make(map[string]bool, len(manifest))
	for _, name := range manifest {
		if !validNames[name] || listed[name] {
			a.mu.Lock()
			a.stats.Rejected++
			a.mu.Unlock()
			return CacheEntry{}, ErrManifestInvalid
		}
		listed[name] = true
	}
	if a.cfg.MaxManifestLen > 0 && len(manifest) > a.cfg.MaxManifestLen {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return CacheEntry{}, ErrManifestBudget
	}
	entrySize := len(artifact)
	for _, name := range manifest {
		entrySize += len(name)
	}
	if a.cfg.MaxEntryBytes > 0 && entrySize > a.cfg.MaxEntryBytes {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return CacheEntry{}, ErrEntryBudget
	}

	// All validation is finished before the table is touched, so a rejected
	// write can never leave a half-written entry behind.
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.entries[key.Digest]; ok {
		if existing.Artifact == artifact {
			return existing, nil
		}
		if !existing.Quarantined {
			existing.Quarantined = true
			a.entries[key.Digest] = existing
			a.stats.Quarantined++
		}
		a.stats.Rejected++
		return existing, ErrArtifactMismatch
	}
	a.writeSeq++
	entry := CacheEntry{
		Digest:      key.Digest,
		Manifest:    manifest,
		Artifact:    artifact,
		Written:     a.writeSeq,
		Quarantined: false,
	}
	a.entries[key.Digest] = entry
	a.stats.Writes++
	return entry, nil
}

// Lookup computes the key for the given inputs and audits the stored entry.
func (a *BuildCacheKeyAuditor) Lookup(in BuildInputs) (LookupResult, error) {
	key, err := a.ComputeKey(in)
	if err != nil {
		return LookupResult{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[key.Digest]
	if !ok {
		a.stats.Misses++
		return LookupResult{Digest: key.Digest, Hit: false, Code: CodeMissing}, nil
	}
	if entry.Quarantined {
		return LookupResult{Digest: key.Digest, Hit: false, Code: CodeQuarantined}, nil
	}
	// Coverage is audited from the manifest before the artifact digest is read.
	if !manifestCovers(key.Inputs, entry.Manifest) {
		a.stats.Misses++
		return LookupResult{
			Digest:   key.Digest,
			Hit:      false,
			Code:     CodeIncomplete,
			Manifest: append([]string(nil), entry.Manifest...),
		}, nil
	}
	if entry.Artifact == "" {
		a.stats.Misses++
		return LookupResult{Digest: key.Digest, Hit: false, Code: CodeMissing}, nil
	}
	a.stats.Hits++
	return LookupResult{
		Digest:   key.Digest,
		Hit:      true,
		Code:     CodeHit,
		Manifest: append([]string(nil), entry.Manifest...),
		Artifact: entry.Artifact,
	}, nil
}

// Verify checks manifest coverage and the artifact digest of one build.
func (a *BuildCacheKeyAuditor) Verify(in BuildInputs, artifact string) (bool, error) {
	key, err := a.ComputeKey(in)
	if err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[key.Digest]
	if !ok {
		return false, nil
	}
	// The coverage decision is made strictly before the digest comparison.
	if !manifestCovers(key.Inputs, entry.Manifest) {
		return false, ErrManifestIncomplete
	}
	return !entry.Quarantined && entry.Artifact != "" && entry.Artifact == artifact, nil
}

// Entry returns one stored entry by key digest.
func (a *BuildCacheKeyAuditor) Entry(digest string) (CacheEntry, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[digest]
	if !ok {
		return CacheEntry{}, false
	}
	entry.Manifest = append([]string(nil), entry.Manifest...)
	return entry, true
}

// Quarantine moves one stored entry to the quarantine area.
func (a *BuildCacheKeyAuditor) Quarantine(digest string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[digest]
	if !ok {
		return ErrEntryNotFound
	}
	if !entry.Quarantined {
		entry.Quarantined = true
		a.entries[digest] = entry
		a.stats.Quarantined++
	}
	return nil
}

// Stats reports key, write, hit and quarantine counters.
func (a *BuildCacheKeyAuditor) Stats() CacheStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// ResetStats clears all counters without touching the entry table.
func (a *BuildCacheKeyAuditor) ResetStats() {
	a.mu.Lock()
	a.stats = CacheStats{}
	a.mu.Unlock()
}

// auditorSnapshot is the serialized representation of one auditor state.
type auditorSnapshot struct {
	Config   CacheConfig           `json:"config"`
	Entries  map[string]CacheEntry `json:"entries"`
	Stats    CacheStats            `json:"stats"`
	WriteSeq int                   `json:"write_seq"`
}

// Snapshot exports the bounds, the entry table and the counters.
func (a *BuildCacheKeyAuditor) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entries := make(map[string]CacheEntry, len(a.entries))
	for digest, entry := range a.entries {
		entry.Manifest = append([]string(nil), entry.Manifest...)
		entries[digest] = entry
	}
	payload, err := json.Marshal(auditorSnapshot{
		Config:   a.cfg,
		Entries:  entries,
		Stats:    a.stats,
		WriteSeq: a.writeSeq,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// Restore replaces the whole auditor state from a snapshot.
func (a *BuildCacheKeyAuditor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot auditorSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Entries == nil {
		return ErrBadSnapshot
	}
	entries := make(map[string]CacheEntry, len(snapshot.Entries))
	for digest, entry := range snapshot.Entries {
		entry.Manifest = append([]string(nil), entry.Manifest...)
		entries[digest] = entry
	}
	a.mu.Lock()
	a.cfg = snapshot.Config
	a.entries = entries
	a.stats = snapshot.Stats
	a.writeSeq = snapshot.WriteSeq
	a.mu.Unlock()
	return nil
}
