package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// FscryptPolicyInheritance owns directories, their immutable encryption
// policies and the key ring used to resolve file opens.
type FscryptPolicyInheritance struct {
	cfg CryptoConfig
	mu  sync.Mutex
}

// NewFscryptPolicyInheritance builds an empty namespace with the given limits.
func NewFscryptPolicyInheritance(cfg CryptoConfig) *FscryptPolicyInheritance {
	return &FscryptPolicyInheritance{cfg: cfg}
}

// Config returns the limits the namespace was built with.
func (f *FscryptPolicyInheritance) Config() CryptoConfig {
	return f.cfg
}

// CreateDir creates one directory and inherits its parent policy.
func (f *FscryptPolicyInheritance) CreateDir(path string) error {
	return errNotImplemented
}

// AddKey adds or re-activates one key ring entry.
func (f *FscryptPolicyInheritance) AddKey(keyID string) error {
	return errNotImplemented
}

// RemoveKey marks one key ring entry unavailable.
func (f *FscryptPolicyInheritance) RemoveKey(keyID string) error {
	return errNotImplemented
}

// SetPolicy sets or changes the policy of one empty, unsealed directory.
func (f *FscryptPolicyInheritance) SetPolicy(path string, policy Policy) error {
	return errNotImplemented
}

// CreateFile creates one regular file inheriting the parent directory policy.
func (f *FscryptPolicyInheritance) CreateFile(path string) error {
	return errNotImplemented
}

// RemoveFile removes one regular file.
func (f *FscryptPolicyInheritance) RemoveFile(path string) error {
	return errNotImplemented
}

// Rename moves one regular file while requiring matching policies.
func (f *FscryptPolicyInheritance) Rename(oldPath, newPath string) error {
	return errNotImplemented
}

// OpenFile resolves the file policy and checks the key ring.
func (f *FscryptPolicyInheritance) OpenFile(path string) (OpenResult, error) {
	return OpenResult{}, errNotImplemented
}

// DirStatus returns a copy of one directory state.
func (f *FscryptPolicyInheritance) DirStatus(path string) (DirStatus, bool) {
	return DirStatus{}, false
}

// FileStatus returns a copy of one regular file state.
func (f *FscryptPolicyInheritance) FileStatus(path string) (FileStatus, bool) {
	return FileStatus{}, false
}

// KeyStatus returns a copy of one key ring entry.
func (f *FscryptPolicyInheritance) KeyStatus(keyID string) (KeyStatus, bool) {
	return KeyStatus{}, false
}

// Stats reports directory, file and key occupancy.
func (f *FscryptPolicyInheritance) Stats() CryptoStats {
	return CryptoStats{}
}

// Snapshot exports the complete namespace state.
func (f *FscryptPolicyInheritance) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole namespace state from a snapshot.
func (f *FscryptPolicyInheritance) Restore(data []byte) error {
	return errNotImplemented
}
