package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
)

// Errors returned by the directory encryption policy module.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrPathExists     = errors.New("path already exists")
	ErrPathNotFound   = errors.New("path not found")
	ErrDepthExceeded  = errors.New("directory depth exceeded")
	ErrKeyExists      = errors.New("key already available")
	ErrKeyNotFound    = errors.New("key not found")
	ErrKeyBudget      = errors.New("key budget exhausted")
	ErrKeyUnavailable = errors.New("key unavailable")
	ErrDirNotEmpty    = errors.New("directory policy is sealed")
	ErrPolicyMismatch = errors.New("policy mismatch")
	ErrBadSnapshot    = errors.New("malformed fscrypt snapshot")
)

// CryptoConfig carries the limits used by one policy namespace.
type CryptoConfig struct {
	MaxPolicyDepth int
	MaxKeys        int
	MaxFlags       uint32
}

// Policy is the encryption policy stored on a directory or inherited file.
type Policy struct {
	KeyID string
	Mode  uint32
	Flags uint32
}

// DirStatus is the observable state of one directory.
type DirStatus struct {
	Path      string
	HasPolicy bool
	Policy    Policy
	Sealed    bool
	Entries   int
	Depth     int
}

// FileStatus is the observable state of one regular file.
type FileStatus struct {
	Path      string
	HasPolicy bool
	Policy    Policy
}

// KeyStatus is the observable state of one key ring entry.
type KeyStatus struct {
	KeyID      string
	Available  bool
	Generation int
}

// OpenResult reports the policy resolution for one file open.
type OpenResult struct {
	Path          string
	Policy        Policy
	Encrypted     bool
	Allowed       bool
	KeyGeneration int
}

// CryptoStats summarises one policy namespace.
type CryptoStats struct {
	Dirs          int
	EncryptedDirs int
	Files         int
	Keys          int
	AvailableKeys int
	DeniedOpens   int
}

const snapshotMagic = "fscrypt-policy-inheritance-v1"

// dirNode is one directory in the policy namespace.
type dirNode struct {
	path      string
	depth     int
	entries   int
	sealed    bool
	hasPolicy bool
	policy    Policy
}

// fileNode is one regular file carrying the policy inherited at creation.
type fileNode struct {
	path      string
	hasPolicy bool
	policy    Policy
}

// keyRecord is one key ring entry. Records survive removal so the key
// identifier and its generation stay auditable.
type keyRecord struct {
	keyID      string
	available  bool
	generation int
}

// snapshotPayload is the serialised complete namespace.
type snapshotPayload struct {
	Magic       string         `json:"magic"`
	DeniedOpens int            `json:"denied_opens"`
	Dirs        []snapshotDir  `json:"dirs"`
	Files       []snapshotFile `json:"files"`
	Keys        []snapshotKey  `json:"keys"`
}

type snapshotDir struct {
	Path      string `json:"path"`
	Depth     int    `json:"depth"`
	Entries   int    `json:"entries"`
	Sealed    bool   `json:"sealed"`
	HasPolicy bool   `json:"has_policy"`
	Policy    Policy `json:"policy"`
}

type snapshotFile struct {
	Path      string `json:"path"`
	HasPolicy bool   `json:"has_policy"`
	Policy    Policy `json:"policy"`
}

type snapshotKey struct {
	KeyID      string `json:"key_id"`
	Available  bool   `json:"available"`
	Generation int    `json:"generation"`
}

// FscryptPolicyInheritance owns directories, their immutable encryption
// policies and the key ring used to resolve file opens.
type FscryptPolicyInheritance struct {
	cfg CryptoConfig
	mu  sync.Mutex

	dirs        map[string]*dirNode
	files       map[string]*fileNode
	keys        map[string]*keyRecord
	deniedOpens int
}

// NewFscryptPolicyInheritance builds an empty namespace with the given limits.
func NewFscryptPolicyInheritance(cfg CryptoConfig) *FscryptPolicyInheritance {
	return &FscryptPolicyInheritance{
		cfg:   cfg,
		dirs:  make(map[string]*dirNode),
		files: make(map[string]*fileNode),
		keys:  make(map[string]*keyRecord),
	}
}

// Config returns the limits the namespace was built with.
func (f *FscryptPolicyInheritance) Config() CryptoConfig {
	return f.cfg
}

// validatePath enforces the path grammar: non-empty, slash segmented, with no
// empty, "." or ".." segments and no leading or trailing slash.
func validatePath(path string) ([]string, error) {
	if path == "" {
		return nil, ErrInvalidRequest
	}
	segments := strings.Split(path, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, ErrInvalidRequest
		}
	}
	return segments, nil
}

// parentPath returns the parent directory path, or "" for a root-level path.
func parentPath(segments []string) string {
	if len(segments) <= 1 {
		return ""
	}
	return strings.Join(segments[:len(segments)-1], "/")
}

// ensureMapsLocked lazily allocates the maps for a zero-value instance.
func (f *FscryptPolicyInheritance) ensureMapsLocked() {
	if f.dirs == nil {
		f.dirs = make(map[string]*dirNode)
	}
	if f.files == nil {
		f.files = make(map[string]*fileNode)
	}
	if f.keys == nil {
		f.keys = make(map[string]*keyRecord)
	}
}

// CreateDir creates one directory and inherits its parent policy.
func (f *FscryptPolicyInheritance) CreateDir(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	segments, err := validatePath(path)
	if err != nil {
		return err
	}
	depth := len(segments)
	if f.cfg.MaxPolicyDepth > 0 && depth > f.cfg.MaxPolicyDepth {
		return ErrDepthExceeded
	}
	if _, exists := f.dirs[path]; exists {
		return ErrPathExists
	}
	if _, exists := f.files[path]; exists {
		return ErrPathExists
	}

	var parent *dirNode
	if pp := parentPath(segments); pp != "" {
		directory, ok := f.dirs[pp]
		if !ok {
			return ErrPathNotFound
		}
		parent = directory
	}

	directory := &dirNode{path: path, depth: depth}
	if parent != nil && parent.hasPolicy {
		directory.hasPolicy = true
		directory.policy = parent.policy
	}
	f.dirs[path] = directory

	if parent != nil {
		parent.entries++
		parent.sealed = true
	}
	return nil
}

// AddKey adds or re-activates one key ring entry.
func (f *FscryptPolicyInheritance) AddKey(keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	if strings.TrimSpace(keyID) == "" {
		return ErrInvalidRequest
	}
	if record, exists := f.keys[keyID]; exists {
		if record.available {
			return ErrKeyExists
		}
		record.available = true
		record.generation++
		return nil
	}
	if f.cfg.MaxKeys > 0 && len(f.keys) >= f.cfg.MaxKeys {
		return ErrKeyBudget
	}
	f.keys[keyID] = &keyRecord{keyID: keyID, available: true, generation: 1}
	return nil
}

// RemoveKey marks one key ring entry unavailable.
func (f *FscryptPolicyInheritance) RemoveKey(keyID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	record, ok := f.keys[keyID]
	if !ok || !record.available {
		return ErrKeyNotFound
	}
	record.available = false
	return nil
}

// SetPolicy sets or changes the policy of one empty, unsealed directory.
func (f *FscryptPolicyInheritance) SetPolicy(path string, policy Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	if _, err := validatePath(path); err != nil {
		return err
	}
	directory, ok := f.dirs[path]
	if !ok {
		return ErrPathNotFound
	}
	if strings.TrimSpace(policy.KeyID) == "" {
		return ErrInvalidRequest
	}
	if policy.Mode > 3 {
		return ErrInvalidRequest
	}
	if policy.Flags > f.cfg.MaxFlags {
		return ErrInvalidRequest
	}
	if directory.sealed || directory.entries != 0 {
		return ErrDirNotEmpty
	}
	record, ok := f.keys[policy.KeyID]
	if !ok || !record.available {
		return ErrKeyUnavailable
	}

	directory.hasPolicy = true
	directory.policy = policy
	return nil
}

// CreateFile creates one regular file inheriting the parent directory policy.
func (f *FscryptPolicyInheritance) CreateFile(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	segments, err := validatePath(path)
	if err != nil {
		return err
	}
	if _, exists := f.files[path]; exists {
		return ErrPathExists
	}
	if _, exists := f.dirs[path]; exists {
		return ErrPathExists
	}

	var parent *dirNode
	if pp := parentPath(segments); pp != "" {
		directory, ok := f.dirs[pp]
		if !ok {
			return ErrPathNotFound
		}
		parent = directory
	}

	file := &fileNode{path: path}
	if parent != nil && parent.hasPolicy {
		file.hasPolicy = true
		file.policy = parent.policy
	}
	f.files[path] = file

	if parent != nil {
		parent.entries++
		parent.sealed = true
	}
	return nil
}

// RemoveFile removes one regular file.
func (f *FscryptPolicyInheritance) RemoveFile(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	segments, err := validatePath(path)
	if err != nil {
		return err
	}
	if _, ok := f.files[path]; !ok {
		return ErrPathNotFound
	}
	delete(f.files, path)

	if pp := parentPath(segments); pp != "" {
		if parent, ok := f.dirs[pp]; ok {
			parent.entries--
		}
	}
	return nil
}

// Rename moves one regular file while requiring matching policies.
func (f *FscryptPolicyInheritance) Rename(oldPath, newPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	sourceSegments, err := validatePath(oldPath)
	if err != nil {
		return err
	}
	targetSegments, err := validatePath(newPath)
	if err != nil {
		return err
	}

	source, ok := f.files[oldPath]
	if !ok {
		return ErrPathNotFound
	}
	if _, exists := f.files[newPath]; exists {
		return ErrPathExists
	}
	if _, exists := f.dirs[newPath]; exists {
		return ErrPathExists
	}

	var sourceParent *dirNode
	if sourceParentPath := parentPath(sourceSegments); sourceParentPath != "" {
		sourceParent = f.dirs[sourceParentPath]
	}

	var targetParent *dirNode
	if targetParentPath := parentPath(targetSegments); targetParentPath != "" {
		directory, ok := f.dirs[targetParentPath]
		if !ok {
			return ErrPathNotFound
		}
		targetParent = directory
	}

	targetHasPolicy := targetParent != nil && targetParent.hasPolicy
	targetPolicy := Policy{}
	if targetParent != nil {
		targetPolicy = targetParent.policy
	}
	if source.hasPolicy != targetHasPolicy ||
		(source.hasPolicy && source.policy != targetPolicy) {
		return ErrPolicyMismatch
	}

	delete(f.files, oldPath)
	source.path = newPath
	f.files[newPath] = source

	if sourceParent != nil {
		sourceParent.entries--
	}
	if targetParent != nil {
		targetParent.entries++
		targetParent.sealed = true
	}
	return nil
}

// OpenFile resolves the file policy and checks the key ring.
func (f *FscryptPolicyInheritance) OpenFile(path string) (OpenResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	if _, err := validatePath(path); err != nil {
		return OpenResult{}, err
	}
	file, ok := f.files[path]
	if !ok {
		return OpenResult{}, ErrPathNotFound
	}
	if !file.hasPolicy {
		return OpenResult{Path: path, Allowed: true}, nil
	}

	record, keyExists := f.keys[file.policy.KeyID]
	generation := 0
	if keyExists {
		generation = record.generation
	}
	if !keyExists || !record.available {
		f.deniedOpens++
		return OpenResult{
			Path:          path,
			Policy:        file.policy,
			Encrypted:     true,
			Allowed:       false,
			KeyGeneration: generation,
		}, ErrKeyUnavailable
	}

	return OpenResult{
		Path:          path,
		Policy:        file.policy,
		Encrypted:     true,
		Allowed:       true,
		KeyGeneration: record.generation,
	}, nil
}

// DirStatus returns a copy of one directory state.
func (f *FscryptPolicyInheritance) DirStatus(path string) (DirStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	directory, ok := f.dirs[path]
	if !ok {
		return DirStatus{}, false
	}
	return DirStatus{
		Path:      directory.path,
		HasPolicy: directory.hasPolicy,
		Policy:    directory.policy,
		Sealed:    directory.sealed,
		Entries:   directory.entries,
		Depth:     directory.depth,
	}, true
}

// FileStatus returns a copy of one regular file state.
func (f *FscryptPolicyInheritance) FileStatus(path string) (FileStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	file, ok := f.files[path]
	if !ok {
		return FileStatus{}, false
	}
	return FileStatus{
		Path:      file.path,
		HasPolicy: file.hasPolicy,
		Policy:    file.policy,
	}, true
}

// KeyStatus returns a copy of one key ring entry.
func (f *FscryptPolicyInheritance) KeyStatus(keyID string) (KeyStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	record, ok := f.keys[keyID]
	if !ok {
		return KeyStatus{}, false
	}
	return KeyStatus{
		KeyID:      record.keyID,
		Available:  record.available,
		Generation: record.generation,
	}, true
}

// Stats reports directory, file and key occupancy.
func (f *FscryptPolicyInheritance) Stats() CryptoStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	stats := CryptoStats{
		Dirs:        len(f.dirs),
		Files:       len(f.files),
		Keys:        len(f.keys),
		DeniedOpens: f.deniedOpens,
	}
	for _, directory := range f.dirs {
		if directory.hasPolicy {
			stats.EncryptedDirs++
		}
	}
	for _, record := range f.keys {
		if record.available {
			stats.AvailableKeys++
		}
	}
	return stats
}

// Snapshot exports the complete namespace state.
func (f *FscryptPolicyInheritance) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()

	payload := snapshotPayload{
		Magic:       snapshotMagic,
		DeniedOpens: f.deniedOpens,
		Dirs:        make([]snapshotDir, 0, len(f.dirs)),
		Files:       make([]snapshotFile, 0, len(f.files)),
		Keys:        make([]snapshotKey, 0, len(f.keys)),
	}
	for _, directory := range f.dirs {
		payload.Dirs = append(payload.Dirs, snapshotDir{
			Path:      directory.path,
			Depth:     directory.depth,
			Entries:   directory.entries,
			Sealed:    directory.sealed,
			HasPolicy: directory.hasPolicy,
			Policy:    directory.policy,
		})
	}
	for _, file := range f.files {
		payload.Files = append(payload.Files, snapshotFile{
			Path:      file.path,
			HasPolicy: file.hasPolicy,
			Policy:    file.policy,
		})
	}
	for _, record := range f.keys {
		payload.Keys = append(payload.Keys, snapshotKey{
			KeyID:      record.keyID,
			Available:  record.available,
			Generation: record.generation,
		})
	}
	return json.Marshal(&payload)
}

// Restore replaces the whole namespace state from a snapshot.
func (f *FscryptPolicyInheritance) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.DeniedOpens < 0 {
		return ErrBadSnapshot
	}

	keyRecords := make(map[string]*keyRecord, len(payload.Keys))
	for _, record := range payload.Keys {
		if strings.TrimSpace(record.KeyID) == "" || record.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, exists := keyRecords[record.KeyID]; exists {
			return ErrBadSnapshot
		}
		keyRecords[record.KeyID] = &keyRecord{
			keyID:      record.KeyID,
			available:  record.Available,
			generation: record.Generation,
		}
	}

	dirRecords := make(map[string]*dirNode, len(payload.Dirs))
	dirSegments := make(map[string][]string, len(payload.Dirs))
	for _, record := range payload.Dirs {
		segments, err := validatePath(record.Path)
		if err != nil {
			return ErrBadSnapshot
		}
		if record.Depth != len(segments) || record.Entries < 0 {
			return ErrBadSnapshot
		}
		if _, exists := dirRecords[record.Path]; exists {
			return ErrBadSnapshot
		}
		if record.HasPolicy && (strings.TrimSpace(record.Policy.KeyID) == "" || record.Policy.Mode > 3) {
			return ErrBadSnapshot
		}
		dirRecords[record.Path] = &dirNode{
			path:      record.Path,
			depth:     record.Depth,
			entries:   record.Entries,
			sealed:    record.Sealed,
			hasPolicy: record.HasPolicy,
			policy:    record.Policy,
		}
		dirSegments[record.Path] = segments
	}
	for _, segments := range dirSegments {
		if parent := parentPath(segments); parent != "" {
			if _, ok := dirRecords[parent]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	fileRecords := make(map[string]*fileNode, len(payload.Files))
	for _, record := range payload.Files {
		segments, err := validatePath(record.Path)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := fileRecords[record.Path]; exists {
			return ErrBadSnapshot
		}
		if _, isDirectory := dirRecords[record.Path]; isDirectory {
			return ErrBadSnapshot
		}
		if record.HasPolicy && (strings.TrimSpace(record.Policy.KeyID) == "" || record.Policy.Mode > 3) {
			return ErrBadSnapshot
		}
		parent := parentPath(segments)
		if parent == "" {
			if record.HasPolicy {
				return ErrBadSnapshot
			}
		} else {
			parentDirectory, ok := dirRecords[parent]
			if !ok {
				return ErrBadSnapshot
			}
			if record.HasPolicy != parentDirectory.hasPolicy {
				return ErrBadSnapshot
			}
			if record.HasPolicy && record.Policy != parentDirectory.policy {
				return ErrBadSnapshot
			}
		}
		fileRecords[record.Path] = &fileNode{
			path:      record.Path,
			hasPolicy: record.HasPolicy,
			policy:    record.Policy,
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = dirRecords
	f.files = fileRecords
	f.keys = keyRecords
	f.deniedOpens = payload.DeniedOpens
	return nil
}
